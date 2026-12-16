package view

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"deck/internal/outline"
)

// TestClearCompletedIncludesNested 验证 AC-10 的清除口径与 AC-9 一致：
// 已完成区计数与清除范围都含分组内已完成的子树，未完成任务保留。
func TestClearCompletedIncludesNested(t *testing.T) {
	sh, s := newShellWithToday(t)
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	tt.Frame()
	if _, err := s.OpenToday(); err != nil {
		t.Fatal(err)
	}
	shotGroup(t, sh, s, "组")
	shotAdd(t, sh, s, "写作初稿", true, "组") // 组内完成叶子
	shotAdd(t, sh, s, "核对资料", false, "组")
	shotAdd(t, sh, s, "回复邮件", true, "") // 根级完成树
	shotAdd(t, sh, s, "整理周报", false, "")
	sh.refreshToday()
	tt.Frame()

	if !tt.HasText("已完成 2") {
		t.Fatalf("完成区应计组内叶子与根级树共 2 项 %q", tt.Texts())
	}
	if err := tt.Click("清除已完成"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// 清除后：两处完成项都从日记消失，未完成任务与分组保留。
	state, err := s.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	text := string(state.Today.Raw)
	if strings.Contains(text, "写作初稿") || strings.Contains(text, "回复邮件") {
		t.Errorf("清除漏删完成项: %q", text)
	}
	for _, keep := range []string{"组", "核对资料", "整理周报"} {
		if !strings.Contains(text, keep) {
			t.Errorf("清除误删未完成项 %q: %q", keep, text)
		}
	}
}

// TestTodayAlignment 验证 Today 页与交互稿对齐的信息增强：
//   - 「今日任务 N」待办计数与两种空状态文案；
//   - 分组与父任务的行内完成进度 m/n（含已移入已完成区的后代，AC-9）；
//   - 撤销横幅显示删除的子树数；
//   - 批量删除确认显示待删子树数，父子同选只算一棵。
func TestTodayAlignment(t *testing.T) {
	sh, s := newShellWithToday(t)
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	tt.Frame()

	// 空日记：空状态文案与计数。
	if !tt.HasText("今天还没有任务") {
		t.Fatalf("空日记缺空状态 %q", tt.Texts())
	}
	if !tt.HasText("今日任务 0") {
		t.Fatalf("空日记缺计数 %q", tt.Texts())
	}

	// 建数据：组（写作初稿✓、核对资料）+ 回复邮件 + 整理周报。
	if _, err := s.OpenToday(); err != nil {
		t.Fatal(err)
	}
	shotGroup(t, sh, s, "组")
	shotAdd(t, sh, s, "写作初稿", false, "组")
	shotAdd(t, sh, s, "核对资料", false, "组")
	shotAdd(t, sh, s, "回复邮件", false, "")
	sh.refreshToday()
	tt.Frame()

	if !tt.HasText("今日任务 3") {
		t.Errorf("缺待办计数 3 %q", tt.Texts())
	}

	// 完成「写作初稿」（叶子）：移入已完成区，组留主列表并显示 1/2
	// （父项进度包含已移入该区的后代，AC-9）。
	base, err := s.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	done := true
	if !sh.submitToday(outline.Op{Type: outline.OpSetDone, ID: findTitle(mustDoc(t, base), "写作初稿"), Done: &done}, base) {
		t.Fatal("完成写作初稿失败")
	}
	sh.refreshToday()
	tt.Frame()
	if !tt.HasText("1/2") {
		t.Errorf("缺行内进度 1/2 %q", tt.Texts())
	}
	if !tt.HasText("今日任务 2") {
		t.Errorf("完成一项后计数应为 2 %q", tt.Texts())
	}
	// AC-9：已完成的写作初稿连同子树移入已完成区——主列表不再渲染它，
	// 完成区显示「已完成 1」（默认折叠只计总数）。
	if tt.HasText("写作初稿") {
		t.Errorf("已完成子树仍渲染在主列表 %q", tt.Texts())
	}
	if !tt.HasText("已完成 1") {
		t.Errorf("组内完成叶子未计入已完成区 %q", tt.Texts())
	}

	// 撤销横幅显示子树数：删除带子树的「组」→ 1 棵。
	if err := tt.Click("删除 组"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("已删除 1 棵子树") {
		t.Errorf("撤销横幅缺子树数 %q", tt.Texts())
	}
	if err := tt.Click("撤销删除"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// 批量删除确认子树数：选「组」与其子任务（父子同选）→ 1 棵。
	groupID := findTitle(mustDoc(t, mustState(t, s)), "组")
	kidID := findTitle(mustDoc(t, mustState(t, s)), "核对资料")
	sh.ToggleSelect(groupID, false)
	sh.ToggleSelect(kidID, false)
	tt.Frame()
	if err := tt.Click("删除所选"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("确认删除 1 棵子树") {
		t.Errorf("删除确认缺子树数 %q", tt.Texts())
	}
	if err := tt.Click("取消选择"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// 两棵独立树同选 → 确认删除 2 棵子树。
	sh.ClearSelection()
	sh.ToggleSelect(findTitle(mustDoc(t, mustState(t, s)), "回复邮件"), false)
	sh.ToggleSelect(findTitle(mustDoc(t, mustState(t, s)), "核对资料"), false)
	tt.Frame()
	if err := tt.Click("删除所选"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("确认删除 2 棵子树") {
		t.Errorf("删除确认应为 2 棵 %q", tt.Texts())
	}
	if err := tt.Click("取消选择"); err != nil {
		t.Fatal(err)
	}

	// 真删除「组」（连同其已完成子树）后完成剩余任务：主列表变空，
	// 空状态指向已完成区，计数归零（分组不会被判定为已完成根，
	// 始终留在主列表，故先移除）。
	if err := tt.Click("删除 组"); err != nil {
		t.Fatal(err)
	}
	base, err = s.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	doc := mustDoc(t, base)
	var walk func(*outline.Node) []int
	walk = func(n *outline.Node) []int {
		ids := []int{}
		if n.Kind == outline.KindTask {
			ids = append(ids, n.ID)
		}
		for _, c := range n.Children {
			ids = append(ids, walk(c)...)
		}
		return ids
	}
	var ids []int
	for _, r := range doc.Roots {
		ids = append(ids, walk(r)...)
	}
	if err := s.Complete(ids, base); err != nil {
		t.Fatal(err)
	}
	sh.refreshToday()
	tt.Frame()
	if !tt.HasText("今天的任务已全部完成") {
		t.Errorf("全部完成缺空状态 %q", tt.Texts())
	}
	if !tt.HasText("今日任务 0") {
		t.Errorf("全部完成计数应为 0 %q", tt.Texts())
	}
}
