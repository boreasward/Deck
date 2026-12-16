package workspace

import (
	"errors"
	"fmt"
	"time"

	"deck/internal/journal"
	"deck/internal/outline"
)

var ErrConflict = errors.New("日记已更新，请核对最新内容后重试")

type undoRecord struct {
	scope    Scope
	before   []byte
	after    journal.Snapshot
	deadline time.Time
	trees    int // 本次删除移除的独立子树数（撤销横幅显示用）
}

func (s *Session) currentScope() Scope {
	path := ""
	if s.root != nil {
		path = s.root.Path
	}
	return Scope{VaultPath: path, Day: s.Today(), Epoch: s.epoch}
}

func (s *Session) guard(snap journal.Snapshot) journal.Guard {
	g := s.root.Guard(snap.Rel, snap.Day)
	g.Authorized = s.Authorized
	g.Now = s.Now
	g.Expected = snap.Raw
	g.Snapshot = &snap
	return g
}

func (s *Session) writable(scope Scope) error {
	if s.root == nil || !s.Authorized {
		return errors.New("尚未授权 Deck 写入当前库")
	}
	if scope != s.currentScope() {
		return ErrConflict
	}
	if _, err := s.root.Validate(); err != nil {
		return err
	}
	pending, err := s.root.Inspect()
	if err != nil {
		return err
	}
	for _, r := range pending {
		if r.Manifest.Today == scope.Day || r.Manifest.Yesterday == scope.Day {
			return fmt.Errorf("批次 %s 待恢复", r.Manifest.ID)
		}
	}
	return nil
}

func (s *Session) editBase(base TodayState) (*outline.Document, error) {
	if err := s.writable(base.Scope); err != nil {
		return nil, err
	}
	current, err := s.root.Read(base.Scope.Day)
	if err != nil {
		return nil, err
	}
	if !current.Exists || !current.Same(base.Today) {
		return nil, ErrConflict
	}
	return outline.Parse(current.Raw)
}

func (s *Session) Apply(op outline.Op, base TodayState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := s.editBase(base)
	if err != nil {
		return err
	}
	next, err := outline.Edit(doc, op)
	if err != nil {
		return err
	}
	return s.save(base.Today, next)
}

func (s *Session) save(before journal.Snapshot, next []byte) error {
	if err := s.root.Commit(s.guard(before), next); err != nil {
		return err
	}
	s.undo = nil
	return nil
}

// Complete persists each independent target, stopping at the first failed item.
func (s *Session) Complete(ids []int, base TodayState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := s.editBase(base)
	if err != nil {
		return err
	}
	before := base.Today
	done := true
	for _, id := range outline.Targets(doc, ids, true) {
		n := doc.Node(id)
		next, err := outline.Edit(doc, outline.Op{Type: outline.OpSetDone, ID: id, Done: &done, Version: doc.Version})
		if err == nil {
			err = s.save(before, next)
		}
		if err != nil {
			return fmt.Errorf("完成 %q: %w", n.Title, err)
		}
		before, err = s.root.Read(base.Scope.Day)
		if err != nil || string(before.Raw) != string(next) {
			return fmt.Errorf("核对 %q: %w", n.Title, ErrConflict)
		}
		doc, err = outline.Parse(before.Raw)
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Session) Delete(ids []int, clear bool, base TodayState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := s.editBase(base)
	if err != nil {
		return err
	}
	if clear {
		ids = outline.Project(doc).Completed
	}
	if len(ids) == 0 {
		return nil
	}
	trees := len(outline.Targets(doc, ids, false))
	next, err := outline.Delete(doc, ids)
	if err != nil {
		return err
	}
	if err := s.save(base.Today, next); err != nil {
		return err
	}
	after, err := s.root.Read(base.Scope.Day)
	if err != nil || string(after.Raw) != string(next) {
		return ErrConflict
	}
	s.undo = &undoRecord{base.Scope, base.Today.Raw, after, s.Now().Add(10 * time.Second), trees}
	return nil
}

func (s *Session) Undo() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.undo
	s.undo = nil
	if r == nil || !s.Now().Before(r.deadline) {
		return errors.New("撤销已失效")
	}
	if err := s.writable(r.scope); err != nil {
		return err
	}
	current, err := s.root.Read(r.scope.Day)
	if err != nil {
		return err
	}
	if !current.Same(r.after) {
		return ErrConflict
	}
	return s.save(current, r.before)
}

func (s *Session) UndoDeadline(base TodayState) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.undo != nil && s.undo.scope == base.Scope && base.Today.Same(s.undo.after) && s.Now().Before(s.undo.deadline) {
		return s.undo.deadline
	}
	return time.Time{}
}

// UndoTrees 返回当前可撤销删除移除的独立子树数；无可撤销删除时为 0。
func (s *Session) UndoTrees(base TodayState) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.undo != nil && s.undo.scope == base.Scope && base.Today.Same(s.undo.after) && s.Now().Before(s.undo.deadline) {
		return s.undo.trees
	}
	return 0
}
