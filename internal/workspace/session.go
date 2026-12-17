// Package workspace 串行处理 Today 的切库、写入、撤销与迁移。
package workspace

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"deck/internal/journal"
	"deck/internal/outline"
)

// Op 是一次用户提交的操作。
type Op struct {
	Type  string
	Title string
	Base  []byte // 提交时的基准原文；非 nil 时与磁盘逐字节比对
}

// Session 串行处理 Today 的命令，绑定当前库并保存授权状态。
type Session struct {
	mu         sync.Mutex
	clock      func() time.Time
	epoch      int
	day        string
	root       *journal.Root
	Authorized bool
	undo       *undoRecord
	prefs      *Preferences
}

// NewSession 建立空会话。
func NewSession() *Session { return &Session{} }

// Now 返回当前本地时间；clock 供测试注入。
func (s *Session) Now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

// Today 返回本地日期 YYYY-MM-DD。
func (s *Session) Today() string { return s.Now().Format("2006-01-02") }

// Switch 只读校验候选库后切换；失败保留原状态。
func (s *Session) Switch(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	root, err := journal.OpenRoot(path)
	if err != nil {
		return err
	}
	if _, err := root.Validate(); err != nil {
		root.Close()
		return fmt.Errorf("候选库校验失败: %w", err)
	}
	if s.root != nil {
		s.root.Close()
	}
	s.root = root
	s.prefs = nil
	s.Authorized = false // 换库须重新授权
	s.epoch++
	s.undo = nil
	return nil
}

// VaultIdentity distinguishes a replacement directory at the same path.
func (s *Session) VaultIdentity() (journal.VaultID, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root == nil {
		return journal.VaultID{}, false
	}
	return s.root.VaultID, true
}

func (s *Session) Candidate(path string) (*Session, error) {
	s.mu.Lock()
	clock := s.clock
	s.mu.Unlock()
	next := NewSession()
	next.SetClock(clock)
	if err := next.Switch(path); err != nil {
		return nil, err
	}
	return next, nil
}

// Authorize 授予当前库的 Deck 写入授权。
func (s *Session) Authorize() { s.mu.Lock(); defer s.mu.Unlock(); s.Authorized = s.root != nil }
func (s *Session) Revoke() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Authorized = false
	s.undo = nil
	s.epoch++
}
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root != nil {
		s.root.Close()
		s.root = nil
	}
	s.Authorized = false
	s.undo = nil
	s.epoch++
}
func (s *Session) Vault() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root == nil {
		return "", false
	}
	return s.root.Path, s.Authorized
}

// Submit 串行处理一条命令：无授权拒绝，编辑走单写队列。
func (s *Session) Submit(op Op) (string, error) {
	if s.root == nil {
		return "", errors.New("尚未选择笔记库")
	}
	if !s.Authorized {
		return "", errors.New("尚未授权写入当前库")
	}
	if op.Type != "add" {
		return "", errors.New("未知操作")
	}
	base, err := s.OpenToday()
	if err != nil {
		return "", err
	}
	if op.Base != nil && string(op.Base) != string(base.Today.Raw) {
		return "", ErrConflict
	}
	doc, err := outline.Parse(base.Today.Raw)
	if err != nil {
		return "", err
	}
	err = s.Apply(outline.Op{Type: outline.OpAdd, Title: op.Title, Kind: outline.KindTask, Version: doc.Version}, base)
	return base.Scope.Day, err
}

func endsWithNewline(b []byte) bool {
	return len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r')
}
