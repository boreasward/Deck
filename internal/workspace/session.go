// Package workspace 串行处理 Today 的切库、写入、撤销与迁移。
package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"deck/internal/journal"
)

// Op 是一次用户提交的操作。
type Op struct {
	Type  string
	Title string
}

// Session 串行处理 Today 的命令，绑定当前库并保存授权状态。
type Session struct {
	clock      func() time.Time
	epoch      int
	day        string
	root       *journal.Root
	Authorized bool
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
	s.Authorized = false // 换库须重新授权
	return nil
}

// Authorize 授予当前库的 Deck 写入授权。
func (s *Session) Authorize() { s.Authorized = s.root != nil }

// Submit 串行处理一条命令：无授权拒绝，Add 在 Today 建档并追加任务。
func (s *Session) Submit(op Op) (string, error) {
	if s.root == nil {
		return "", errors.New("尚未选择笔记库")
	}
	if !s.Authorized {
		return "", errors.New("尚未授权写入当前库")
	}
	day := s.Today()
	rel := "01-journal/daily/" + day + ".md"
	full := filepath.Join(s.root.Path, rel)
	var current []byte
	if data, err := os.ReadFile(full); err == nil {
		current = data
	}
	g := s.root.Guard(rel, day)
	g.Authorized = true
	g.Expected = current
	var next []byte
	if current == nil {
		next = []byte("## Herdr Todos\n- [ ] " + op.Title + "\n")
	} else {
		next = append([]byte(nil), current...)
		if !endsWithNewline(next) {
			next = append(next, '\n')
		}
		next = append(next, []byte("- [ ] "+op.Title+"\n")...)
	}
	if err := s.root.Commit(g, next); err != nil {
		return "", err
	}
	return day, nil
}

func endsWithNewline(b []byte) bool {
	return len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r')
}
