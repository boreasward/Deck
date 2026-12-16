package view

import (
	"testing"

	"deck/internal/outline"
	"deck/internal/workspace"
	"github.com/egoist/mygo/ui"
)

// TestTodayActionBars 验证 AC-11/12/13/14/25 的界面接线：行内删除按钮、
// 批量条（选中数/批量完成/二次确认删除）、清除入口、撤销横幅。
func TestTodayActionBars(t *testing.T) {
	sh, sess := newShellWithToday(t)
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	sh.Page.Set(PageToday)
	tt.Frame()

	// 三条任务。
	base, _ := sess.OpenToday()
	for _, name := range []string{"甲", "乙", "丙"} {
		if !sh.submitToday(outlineAdd(name), base) {
			t.Fatalf("新增 %s 失败", name)
		}
		base, _ = sess.RefreshToday()
	}
	sh.refreshToday()
	tt.Frame()

	// 行内删除：删除"乙"子树。
	if err := tt.Click("删除 乙"); err != nil {
		t.Fatalf("点击行内删除: %v", err)
	}
	tt.Frame()
	if tt.HasText("完成 乙") {
		t.Errorf("删除后乙仍在 %q", tt.Texts())
	}

	// 撤销横幅出现，点击恢复。
	if err := tt.Click("撤销删除"); err != nil {
		t.Fatalf("缺撤销横幅 %v", err)
	}
	tt.Frame()
	if !tt.HasText("完成 乙") {
		t.Errorf("撤销后乙未恢复 %q", tt.Texts())
	}

	// 多选：⌘ 单击两行的选择框 → 批量条显示选中数。
	rectA, okA := tt.Find("选择 甲")
	rectC, okC := tt.Find("选择 丙")
	if !okA || !okC {
		t.Fatalf("找不到行 %v %v", okA, okC)
	}
	ptA := ui.Point{X: rectA.X + rectA.W/2, Y: rectA.Y + rectA.H/2}
	ptC := ui.Point{X: rectC.X + rectC.W/2, Y: rectC.Y + rectC.H/2}
	tt.HoldModifiers(ui.Cmd)
	tt.PressButton(ptA, 0, 1)
	tt.ReleaseButton(ptA, 0)
	tt.PressButton(ptC, 0, 1)
	tt.ReleaseButton(ptC, 0)
	tt.HoldModifiers(0)
	tt.Frame()
	if sh.SelectedCount() != 2 {
		t.Fatalf("选中数 = %d, want 2（面板 %q）", sh.SelectedCount(), tt.Texts())
	}
	if !tt.HasText("已选 2 项") {
		t.Errorf("缺批量条 %q", tt.Texts())
	}

	// 批量完成。
	if err := tt.Click("完成所选"); err != nil {
		t.Fatalf("点击完成所选: %v", err)
	}
	tt.Frame()
	if sh.SelectedCount() != 0 {
		t.Errorf("完成后未清空选择")
	}

	// 批量删除二次确认：先选两条，第一次点击只提示。
	sh.ToggleSelect(mustID(t, sess, "乙"), false)
	sh.ToggleSelect(mustID(t, sess, "丙"), false)
	tt.Frame()
	if err := tt.Click("删除所选"); err != nil {
		t.Fatalf("点击删除所选: %v", err)
	}
	tt.Frame()
	if !sh.DeleteConfirmPending() {
		t.Fatal("首次点击未进入确认状态")
	}
	if !tt.HasText("确认删除 1 棵子树") {
		t.Errorf("缺确认提示 %q", tt.Texts())
	}
	if err := tt.Click("删除所选"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("完成 乙") || tt.HasText("完成 丙") {
		t.Errorf("确认后未删除 %q", tt.Texts())
	}

	// 清除入口出现，点击清除全部完成项。
	if !sh.ClearCompletedVisible() {
		t.Fatal("缺清除入口")
	}
	if err := tt.Click("清除已完成"); err != nil {
		t.Fatalf("点击清除: %v", err)
	}
	tt.Frame()
	if tt.HasText("完成 甲") {
		t.Errorf("清除后仍有完成项 %q", tt.Texts())
	}
}

// mustID 返回标题对应的根节点 ID。
func mustID(t *testing.T, sess *workspace.Session, title string) int {
	t.Helper()
	state, err := sess.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	doc := mustDoc(t, state)
	for _, r := range doc.Roots {
		if r.Title == title {
			return r.ID
		}
	}
	t.Fatalf("找不到 %s", title)
	return 0
}

// mustNodeID 递归查找标题对应的节点 ID（含子节点）。
func mustNodeID(t *testing.T, sess *workspace.Session, title string) int {
	t.Helper()
	state, err := sess.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	doc := mustDoc(t, state)
	var walk func(n *outline.Node) int
	walk = func(n *outline.Node) int {
		if n.Title == title {
			return n.ID
		}
		for _, c := range n.Children {
			if id := walk(c); id != 0 {
				return id
			}
		}
		return 0
	}
	for _, r := range doc.Roots {
		if id := walk(r); id != 0 {
			return id
		}
	}
	t.Fatalf("找不到 %s", title)
	return 0
}
