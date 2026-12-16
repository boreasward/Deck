package view

import (
	"os"
	"path/filepath"
	"testing"

	"deck/internal/workspace"
	"github.com/egoist/mygo/ui"
)

// yesterdayDate 返回会话时钟的昨日日期。
func yesterdayDate(s *workspace.Session) string {
	return s.Now().AddDate(0, 0, -1).Format("2006-01-02")
}

// TestMigrationUI 验证 AC-17/18/25/26 的界面接线：迁移卡片、忽略、迁移
// 确认按钮、未决批次横幅与恢复确认。
func TestMigrationUI(t *testing.T) {
	sh, sess := newShellWithToday(t)
	dir := sess.VaultPath()
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	sh.Page.Set(PageToday)
	tt.Frame()

	// 昨天有未完成任务 → 卡片显示路径与按钮。
	yday := yesterdayDate(sess)
	if err := os.WriteFile(filepath.Join(dir, "01-journal/daily", yday+".md"), []byte("## Herdr Todos\n- [ ] 昨日未完\n- [x] 昨日完\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sh.refreshToday()
	tt.Frame()
	if !tt.HasText("昨日迁移") {
		t.Fatalf("缺迁移卡片 %q", tt.Texts())
	}
	if !tt.HasText("昨日未完") {
		t.Errorf("卡片缺任务 %q", tt.Texts())
	}

	// 先直接迁移：确认后未完成项进今天，卡片消失。
	if err := tt.Click("迁移到今天"); err != nil {
		t.Fatalf("点击迁移: %v", err)
	}
	tt.Frame()
	if tt.HasText("迁移到今天") {
		t.Errorf("迁移后卡片未消失 %q", tt.Texts())
	}
	state, err := sess.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	doc := mustDoc(t, state)
	if len(doc.Roots) == 0 || doc.Roots[len(doc.Roots)-1].Title != "昨日未完" {
		t.Errorf("迁移项未进今天 %q", state.Today.Raw)
	}

	// 再写一个未完成任务，忽略：当日不再提示，两篇不变。
	if err := os.WriteFile(filepath.Join(dir, "01-journal/daily", yday+".md"), []byte("## Herdr Todos\n- [ ] 昨日未完2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sh.refreshToday()
	tt.Frame()
	if !tt.HasText("昨日迁移") {
		t.Fatalf("缺迁移卡片 %q", tt.Texts())
	}
	before, _ := sess.RefreshToday()
	if err := tt.Click("忽略迁移"); err != nil {
		t.Fatalf("点击忽略: %v", err)
	}
	tt.Frame()
	if tt.HasText("昨日迁移") {
		t.Errorf("忽略后仍显示卡片 %q", tt.Texts())
	}
	after, _ := sess.RefreshToday()
	if string(before.Today.Raw) != string(after.Today.Raw) {
		t.Errorf("忽略改了今天 %q → %q", before.Today.Raw, after.Today.Raw)
	}

	// 新会话外壳：忽略是当日记录，同一日仍不提示。
	sh2 := NewShell(sh.Config())
	sh2.AttachSession(sess)
	t.Cleanup(sh2.Close)
	tt2 := ui.NewTester(sh2.Body, 960, 640)
	defer tt2.Close()
	sh2.Page.Set(PageToday)
	tt2.Frame()
	if tt2.HasText("昨日迁移") {
		t.Errorf("忽略未持久化 %q", tt2.Texts())
	}
}

// TestMigrationResumeUI 验证 AC-25/26：未决批次时显示涉及日期与备份位置，
// 禁止编辑，确认恢复后只补缺失操作。
func TestMigrationResumeUI(t *testing.T) {
	sh, sess := newShellWithToday(t)
	vault := sess.VaultPath()
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	sh.Page.Set(PageToday)

	yday := yesterdayDate(sess)
	if err := os.WriteFile(filepath.Join(vault, "01-journal/daily", yday+".md"), []byte("## Herdr Todos\n- [ ] 昨日未完\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sh.refreshToday()
	tt.Frame()

	// 注入中断：迁移写完今天后中断。
	sess.PoisonTransfer()
	_ = sess.ConfirmMigration()
	sess.ClearTransferHook()
	sh.refreshToday()
	tt.Frame()

	// 未决横幅：涉及日期与备份位置。
	if !tt.HasText("未决迁移批次") {
		t.Fatalf("缺未决横幅 %q", tt.Texts())
	}
	if !tt.HasText(".tmp-backup") {
		t.Errorf("缺备份位置 %q", tt.Texts())
	}

	// 相关日期禁止写入：输入框只读。
	if !tt.HasText("禁止写入") {
		t.Errorf("缺禁写提示 %q", tt.Texts())
	}

	// 确认恢复。
	if err := tt.Click("恢复迁移"); err != nil {
		t.Fatalf("点击恢复: %v", err)
	}
	tt.Frame()
	if tt.HasText("未决迁移批次") {
		t.Errorf("恢复后仍有横幅 %q", tt.Texts())
	}
	state, err := sess.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	doc := mustDoc(t, state)
	if len(doc.Roots) == 0 || doc.Roots[len(doc.Roots)-1].Title != "昨日未完" {
		t.Errorf("恢复后今天缺迁移项 %q", state.Today.Raw)
	}
}

// TestPendingBlocksEdit 验证未决期间编辑被拒绝且能看到最新内容（AC-25）。
func TestPendingBlocksEdit(t *testing.T) {
	sh, sess := newShellWithToday(t)
	vault := sess.VaultPath()
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	sh.Page.Set(PageToday)

	yday := yesterdayDate(sess)
	if err := os.WriteFile(filepath.Join(vault, "01-journal/daily", yday+".md"), []byte("## Herdr Todos\n- [ ] 昨日未完\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sh.refreshToday()
	tt.Frame()
	sess.PoisonTransfer()
	_ = sess.ConfirmMigration()
	sess.ClearTransferHook()
	sh.refreshToday()
	tt.Frame()

	// 提交被拒绝。
	base, err := sess.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	if sh.submitToday(outlineAdd("新任务"), base) {
		t.Fatal("未决期间提交成功")
	}
	if !tt.HasText("未决迁移批次") {
		t.Errorf("缺禁写原因 %q", tt.Texts())
	}
}
