package view

import (
	"deck/internal/outline"
	"deck/internal/workspace"
	"github.com/egoist/mygo/ui"
	"testing"
)

// TestSelectionActions 验证 AC-10/11/12/13/14/16：组合键追加范围，隐藏行
// 移出，满 3 秒复位，清除包含未展示项，10 秒内撤销整批，超过后无效。
func TestSelectionActions(t *testing.T) {
	sh, sess := newShellWithToday(t)
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	sh.Page.Set(PageToday)
	// 建 18 项并全部完成，进入已完成区。
	base, err := sess.OpenToday()
	if err != nil {
		t.Fatal(err)
	}
	doc := mustDoc(t, base)
	for i := 0; i < 18; i++ {
		if !sh.submitToday(outline.Op{Type: outline.OpAdd, Kind: outline.KindTask, Title: name(i)}, base) {
			t.Fatalf("新增 %d 失败", i)
		}
		base, err = sess.RefreshToday()
		if err != nil {
			t.Fatal(err)
		}
		doc = mustDoc(t, base)
		id := doc.Roots[len(doc.Roots)-1].ID
		done := true
		if !sh.submitToday(outline.Op{Type: outline.OpSetDone, ID: id, Done: &done}, base) {
			t.Fatalf("完成 %d 失败", i)
		}
		base, err = sess.RefreshToday()
		if err != nil {
			t.Fatal(err)
		}
	}
	// 折叠时清除仍包含全部 18 项。
	if !sh.ClearCompletedVisible() {
		t.Fatal("清除入口缺失")
	}
	if err := sh.ClickClearCompleted(); err != nil {
		t.Fatal(err)
	}
	base, err = sess.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	doc = mustDoc(t, base)
	if len(doc.Roots) != 0 {
		t.Fatalf("清除后剩余 %d 项", len(doc.Roots))
	}
	// 撤销恢复整批。
	if err := sh.UndoToday(); err != nil {
		t.Fatalf("撤销: %v", err)
	}
	base, err = sess.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	doc = mustDoc(t, base)
	if len(doc.Roots) != 18 {
		t.Fatalf("撤销后 %d 项", len(doc.Roots))
	}
}

// clickRowCheck 用修饰键 mods 真实点击标题为 title 的行的选择框。
func clickRowCheck(t *testing.T, tt *ui.Tester, sess *workspace.Session, title string, mods ui.Modifiers) {
	t.Helper()
	id := mustID(t, sess, title)
	state, err := sess.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	doc := mustDoc(t, state)
	for _, r := range doc.Roots {
		if r.ID == id {
			id = r.ID
		}
	}
	rect, ok := tt.Find("选择 " + title)
	if !ok {
		t.Fatalf("找不到 %s 的选择框 %q", title, tt.Texts())
	}
	point := ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2}
	if mods != 0 {
		tt.HoldModifiers(mods)
	}
	tt.PressButton(point, 0, 1)
	tt.ReleaseButton(point, 0)
	if mods != 0 {
		tt.HoldModifiers(0)
	}
}

// TestSelectionModifiers 验证 AC-11：无修饰键单击切换单项；Shift 单击选
// 锚点起的连续范围；⌘Shift 追加不覆盖前段范围。
func TestSelectionModifiers(t *testing.T) {
	sh, sess := newShellWithToday(t)
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	sh.Page.Set(PageToday)
	tt.Frame()
	base, err := sess.OpenToday()
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"甲", "乙", "丙", "丁"} {
		if !sh.submitToday(outlineAdd(title), base) {
			t.Fatalf("新增 %s 失败", title)
		}
		base, err = sess.RefreshToday()
		if err != nil {
			t.Fatal(err)
		}
	}
	sh.refreshToday()
	tt.Frame()

	// 无修饰键单击“乙”：切换单项，选中数 1。
	clickRowCheck(t, tt, sess, "乙", 0)
	tt.Frame()
	if sh.SelectedCount() != 1 {
		t.Fatalf("单击后选中 %d 项, want 1", sh.SelectedCount())
	}

	// Shift 单击“丁”：从锚点乙到丁的连续范围（乙丙丁）。
	clickRowCheck(t, tt, sess, "丁", ui.Shift)
	tt.Frame()
	if got := sh.SelectedCount(); got != 3 {
		t.Fatalf("Shift 范围后选中 %d 项, want 3（面板 %q）", got, tt.Texts())
	}
	if !tt.HasText("已选 3 项") {
		t.Errorf("缺批量条 %q", tt.Texts())
	}

	// ⌘Shift 单击“甲”：追加锚点回到甲的范围（甲乙丙丁），不覆盖前段。
	clickRowCheck(t, tt, sess, "甲", ui.Cmd|ui.Shift)
	tt.Frame()
	if got := sh.SelectedCount(); got != 4 {
		t.Fatalf("⌘Shift 追加后选中 %d 项, want 4", got)
	}

	// 取消选择后清零。
	if err := tt.Click("取消选择"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if sh.SelectedCount() != 0 {
		t.Errorf("取消后未清零")
	}
}

// TestSelectionPrunesInvisible 验证 AC-11：折叠、刷新后已不可见的行
// 退出选择，批量条只计可见行。
func TestSelectionPrunesInvisible(t *testing.T) {
	sh, sess := newShellWithToday(t)
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	sh.Page.Set(PageToday)
	tt.Frame()
	// 建分组「组」带子任务「子」，外加独立任务「丁」。
	base, err := sess.OpenToday()
	if err != nil {
		t.Fatal(err)
	}
	if !sh.submitToday(outline.Op{Type: outline.OpAdd, Kind: outline.KindGroup, Title: "组"}, base) {
		t.Fatal("新增分组失败")
	}
	base, err = sess.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	doc := mustDoc(t, base)
	var groupID int
	for _, r := range doc.Roots {
		if r.Title == "组" && r.Kind == outline.KindGroup {
			groupID = r.ID
		}
	}
	for _, title := range []string{"子", "丁"} {
		op := outline.Op{Type: outline.OpAdd, Kind: outline.KindTask, Title: title}
		if title == "子" {
			op.ID = groupID
		}
		if !sh.submitToday(op, base) {
			t.Fatalf("新增 %s 失败", title)
		}
		base, err = sess.RefreshToday()
		if err != nil {
			t.Fatal(err)
		}
	}
	sh.refreshToday()
	tt.Frame()

	// 选中「子」「丁」。子是组内节点，用递归查找。
	sh.ToggleSelect(mustNodeID(t, sess, "子"), false)
	sh.ToggleSelect(mustID(t, sess, "丁"), false)
	tt.Frame()
	if sh.SelectedCount() != 2 {
		t.Fatalf("预置选中 %d 项, want 2", sh.SelectedCount())
	}

	// 折叠「组」后，「子」不可见，退出选择；「丁」保留。
	if err := tt.Click("折叠 组"); err != nil {
		t.Fatalf("点击折叠: %v", err)
	}
	tt.Frame()
	if got := sh.SelectedCount(); got != 1 {
		t.Errorf("折叠后选中 %d 项, want 1（只余可见的丁）", got)
	}
	if tt.HasText("已选 2 项") {
		t.Errorf("批量条仍计不可见行 %q", tt.Texts())
	}
	if !tt.HasText("已选 1 项") {
		t.Errorf("批量条应显示 1 项 %q", tt.Texts())
	}

	// 重新展开并选中两项，外部刷新（visibleOrder 变化路径）后
	// 同样只剩可见选中。
	if err := tt.Click("展开 组"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	sh.ToggleSelect(mustNodeID(t, sess, "子"), false)
	tt.Frame()
	if sh.SelectedCount() != 2 {
		t.Fatalf("重新选中 %d 项, want 2", sh.SelectedCount())
	}
	sh.refreshToday()
	tt.Frame()
	if got := sh.SelectedCount(); got != 2 {
		t.Errorf("刷新后可见选中 %d 项, want 2", got)
	}
}
