package workspace

import (
	"errors"
	"fmt"
	"strings"

	"deck/internal/journal"
	"deck/internal/outline"
)

// MigrationCard 是昨日迁移提示卡的状态。
type MigrationCard struct {
	HasTasks bool
	Tasks    []string // 按原序的未完成任务标题（含分组路径）
}

// migrationPreview 读昨日日记并生成未完成任务清单；昨天不存在、无小节或
// 已全部完成时无提示。
func (s *Session) migrationPreview() (MigrationCard, error) {
	var card MigrationCard
	if s.root == nil {
		return card, errors.New("尚未选择笔记库")
	}
	yday := s.Now().AddDate(0, 0, -1).Format("2006-01-02")
	snap, err := s.root.Read(yday)
	if err != nil {
		return card, err
	}
	if !snap.Exists {
		return card, nil
	}
	doc, err := outline.Parse(snap.Raw)
	if err != nil {
		return card, nil // 解析失败的昨天按无提示处理，迁移时再报
	}
	if !doc.HasSection {
		return card, nil
	}
	var walk func(*outline.Node, []string)
	walk = func(n *outline.Node, path []string) {
		if n.State == outline.CheckUnchecked {
			full := append(append([]string{}, path...), n.Title)
			card.Tasks = append(card.Tasks, strings.Join(full, " / "))
		}
		next := append(append([]string{}, path...), n.Title)
		for _, c := range n.Children {
			walk(c, next)
		}
	}
	for _, n := range doc.Roots {
		walk(n, nil)
	}
	card.HasTasks = len(card.Tasks) > 0
	return card, nil
}

// MigrationPreview 返回迁移提示卡状态。
func (s *Session) MigrationPreview() (MigrationCard, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	card, err := s.migrationPreview()
	if err != nil {
		return card, err
	}
	// 当日忽略过则不再提示。
	if card.HasTasks && s.prefs != nil && s.prefs.Ignored(s.Today()) {
		card.HasTasks = false
		card.Tasks = nil
	}
	return card, nil
}

// IgnoreMigration 忽略今天的迁移提示：两篇原文不变，当日不再提示。
func (s *Session) IgnoreMigration() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.prefs == nil {
		prefs, err := LoadPreferences(s.rootPath(), s.Today())
		if err != nil {
			return err
		}
		s.prefs = prefs
	}
	s.prefs.IgnoreDay(s.Today())
	return nil
}

// ConfirmMigration 确认迁移：备份两篇、按序条件写今天再昨天、结案。
// 重复确认在结案后报告没有待迁移项。
func (s *Session) ConfirmMigration() error { return s.confirm(nil, nil) }

// ConfirmPreview binds the user's confirmation to both journal snapshots.
func (s *Session) ConfirmPreview(base TodayState, progress func(string, string)) error {
	return s.confirm(&base, progress)
}
func (s *Session) confirm(base *TodayState, progress func(string, string)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root == nil {
		return errors.New("尚未选择笔记库")
	}
	if !s.Authorized {
		return errors.New("尚未授权写入当前库")
	}
	today := s.Today()
	yday := s.Now().AddDate(0, 0, -1).Format("2006-01-02")
	a, err := s.root.Read(today)
	if err != nil {
		return err
	}
	b, err := s.root.Read(yday)
	if err != nil {
		return err
	}
	if base != nil && (base.Scope != s.currentScope() || !a.Same(base.Today) || !b.Same(base.Yesterday)) {
		return ErrConflict
	}
	if !b.Exists {
		return errors.New("昨天没有日记，没有可迁移项")
	}
	ydoc, err := outline.Parse(b.Raw)
	if err != nil {
		return fmt.Errorf("昨天：%w", err)
	}
	if issue := firstIssue(ydoc); issue != nil {
		return fmt.Errorf("昨天：第 %d 行：%s，迁移整批停止", issue.Line, issue.Reason)
	}
	card, err := s.migrationPreview()
	if err != nil {
		return err
	}
	if !card.HasTasks {
		return errors.New("昨天没有未完成任务")
	}
	if !a.Exists {
		// 今天还没建档：先按模板建，再迁移。
		config, err := s.root.Validate()
		if err != nil {
			return err
		}
		body, err := initDaily(config, today)
		if err != nil {
			return err
		}
		g := s.root.Guard("01-journal/daily/"+today+".md", today)
		g.Authorized = true
		g.Expected = nil
		if err := s.root.Commit(g, body); err != nil {
			return err
		}
		a, err = s.root.Read(today)
		if err != nil {
			return err
		}
	}
	tdoc, err := outline.Parse(a.Raw)
	if err != nil {
		return fmt.Errorf("今天：%w", err)
	}
	if issue := firstIssue(tdoc); issue != nil {
		return fmt.Errorf("今天：第 %d 行：%s，迁移整批停止", issue.Line, issue.Reason)
	}
	pair, err := outline.Split(ydoc, tdoc)
	if err != nil {
		return err
	}
	guard := journal.Guard{Authorized: true, VaultID: s.root.VaultID, Day: today, Now: s.Now}
	if err := s.root.MoveWithProgress(a, b, pair, guard, progress); err != nil {
		return err
	}
	// 迁移成功后按新实况重建偏好与快照。
	s.epoch++
	s.undo = nil
	return nil
}

// firstIssue 返回文档首个歧义问题；没有则返回 nil。
func firstIssue(doc *outline.Document) *outline.Issue {
	if doc == nil || len(doc.Issues) == 0 {
		return nil
	}
	return &doc.Issues[0]
}

// PendingBatches 返回当前库的未决迁移批次。
func (s *Session) PendingBatches() ([]journal.Recovery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root == nil {
		return nil, errors.New("尚未选择笔记库")
	}
	return s.root.Inspect()
}

// ResumeBatch 在用户确认后恢复一个未决批次。
func (s *Session) ResumeBatch(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root == nil {
		return errors.New("尚未选择笔记库")
	}
	guard := journal.Guard{Authorized: s.Authorized, VaultID: s.root.VaultID, BatchID: id, Now: s.Now}
	if err := s.root.Resume(id, guard); err != nil {
		return err
	}
	s.epoch++
	s.undo = nil
	return nil
}

// BatchBackupPath 返回批次的备份目录路径（界面显示用）。
func (s *Session) BatchBackupPath(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root == nil {
		return ""
	}
	return s.root.BackupPath(id)
}

// poisonTransfer 注入：让下一次迁移在写完今天后中断（测试用）。
// 只拦截 after-today 检查点，备份阶段的检查点放行，保证未决批次已落盘。
func (s *Session) poisonTransfer() {
	if s.root != nil {
		s.root.SetTransferHook(func(step string) error {
			if step == "after-today" {
				return errors.New("模拟中断")
			}
			return nil
		})
	}
}

// VaultPath 返回当前库路径；未选库返回空串。
func (s *Session) VaultPath() string { return s.rootPath() }

// PoisonTransfer 注入迁移中断（测试用）。
func (s *Session) PoisonTransfer() { s.poisonTransfer() }

// ClearTransferHook 清除迁移注入钩子（测试用）。
func (s *Session) ClearTransferHook() {
	if s.root != nil {
		s.root.SetTransferHook(nil)
	}
}

func (s *Session) rootPath() string {
	if s.root == nil {
		return ""
	}
	return s.root.Path
}
