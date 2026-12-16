package view

import (
	"fmt"
	"testing"

	"deck/internal/outline"
	"deck/internal/workspace"
	"github.com/egoist/mygo/ui"
)

func mustState(t *testing.T, s *workspace.Session) workspace.TodayState {
	t.Helper()
	state, err := s.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	return state
}
func mustDoc(t *testing.T, state workspace.TodayState) *outline.Document {
	t.Helper()
	doc, err := outline.Parse(state.Today.Raw)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}
func name(i int) string { return fmt.Sprintf("任务%d", i) }

func TestCompletedPage(t *testing.T) {
	sh, sess := newShellWithToday(t)
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	sh.Page.Set(PageToday)
	tt.Frame()
	if !tt.HasText("新增条目") {
		t.Fatalf("页面 %q", tt.Texts())
	}
	base, err := sess.OpenToday()
	doc := mustDoc(t, base)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 18; i++ {
		if i > 0 {
			base, err = sess.RefreshToday()
			if err != nil {
				t.Fatal(err)
			}
		}
		if !sh.submitToday(outline.Op{Type: outline.OpAdd, Kind: outline.KindTask, Title: name(i)}, base) {
			t.Fatalf("新增失败 %d", i)
		}
	}
	sh.refreshToday()
	for i := 0; i < 18; i++ {
		base, err = sess.RefreshToday()
		if err != nil {
			t.Fatal(err)
		}
		doc = mustDoc(t, base)
		var target *outline.Node
		for _, root := range doc.Roots {
			if root.Title == name(i) {
				target = root
			}
		}
		if target == nil {
			t.Fatalf("缺 %s", name(i))
		}
		done := true
		if !sh.submitToday(outline.Op{Type: outline.OpSetDone, ID: target.ID, Done: &done}, base) {
			t.Fatalf("完成 %d 失败", i)
		}
	}
	sh.refreshToday()
	tt.Frame()
	if !tt.HasText("已完成 18") {
		t.Fatalf("缺总数 %q", tt.Texts())
	}
	if tt.HasText("完成 0") {
		t.Errorf("折叠时不应展示条目 %q", tt.Texts())
	}
	if err := tt.Click("展开已完成"); err != nil {
		t.Fatal(err)
		return
	}
	if !tt.HasText("完成 任务4") || tt.HasText("完成 任务5") {
		t.Errorf("首次展开应 5 项 %q", tt.Texts())
	}
	if rect, ok := tt.Find("显示更多"); ok {
		tt.ClickAt(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
	}
	if !tt.HasText("完成 任务14") || tt.HasText("完成 任务15") {
		t.Errorf("第二次应 15 项 %q", tt.Texts())
	}
	for i := 0; i < 12; i++ {
		tt.Scroll(ui.Point{X: 480, Y: 300}, 0, 600)
	}
	tt.Frame()
	if rect, ok := tt.Find("显示更多"); ok {
		tt.ClickAt(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
	}
	if !tt.HasText("完成 任务17") {
		t.Errorf("第三次应 18 项 %q", tt.Texts())
	}
}

// TestCompletedExpandedPersisted 验证 AC-10 的“重开保留展开偏好”：
// 展开/收起已完成区写回按日偏好，同一日重开外壳后仍保留。
func TestCompletedExpandedPersisted(t *testing.T) {
	sh, sess := newShellWithToday(t)
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	sh.Page.Set(PageToday)
	tt.Frame()
	// 建三项并全部完成，进入已完成区。
	base, err := sess.OpenToday()
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"甲", "乙", "丙"} {
		if !sh.submitToday(outlineAdd(title), base) {
			t.Fatalf("新增 %s 失败", title)
		}
		base, err = sess.RefreshToday()
		if err != nil {
			t.Fatal(err)
		}
		doc := mustDoc(t, base)
		var id int
		for _, r := range doc.Roots {
			if r.Title == title {
				id = r.ID
			}
		}
		done := true
		if !sh.submitToday(outline.Op{Type: outline.OpSetDone, ID: id, Done: &done}, base) {
			t.Fatalf("完成 %s 失败", title)
		}
		base, err = sess.RefreshToday()
		if err != nil {
			t.Fatal(err)
		}
	}
	sh.refreshToday()
	tt.Frame()
	if !tt.HasText("已完成 3") {
		t.Fatalf("缺已完成区 %q", tt.Texts())
	}

	// 点击展开：条目出现且偏好写回 true。
	if err := tt.Click("展开已完成"); err != nil {
		t.Fatalf("点击展开: %v", err)
	}
	tt.Frame()
	if !tt.HasText("完成 甲") {
		t.Errorf("展开后条目不可见 %q", tt.Texts())
	}
	if sh.today.prefs == nil {
		t.Fatal("偏好未装载")
	}
	if !sh.today.prefs.CompletedExpanded() {
		t.Error("展开后偏好未写回 true")
	}

	// 重开外壳：展开状态保留。
	sh2 := NewShell(sh.Config())
	if err := sh2.AttachSessionVault(sess); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sh2.Close)
	tt2 := ui.NewTester(sh2.Body, 960, 640)
	defer tt2.Close()
	sh2.Page.Set(PageToday)
	tt2.Frame()
	if !tt2.HasText("完成 甲") {
		t.Errorf("重开后展开偏好丢失 %q", tt2.Texts())
	}
	if tt2.HasText("展开已完成") {
		t.Errorf("重开后不应再显示展开按钮 %q", tt2.Texts())
	}

	// 收起：回到折叠并写回 false，同日重开仍收起。
	if err := tt2.Click("收起已完成"); err != nil {
		t.Fatalf("点击收起: %v", err)
	}
	tt2.Frame()
	if tt2.HasText("完成 甲") {
		t.Errorf("收起后条目仍可见 %q", tt2.Texts())
	}
	if !tt2.HasText("已完成 3") {
		t.Errorf("收起后缺总数 %q", tt2.Texts())
	}
	if sh2.today.prefs.CompletedExpanded() {
		t.Error("收起后偏好未写回 false")
	}
	sh3 := NewShell(sh.Config())
	if err := sh3.AttachSessionVault(sess); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sh3.Close)
	tt3 := ui.NewTester(sh3.Body, 960, 640)
	defer tt3.Close()
	sh3.Page.Set(PageToday)
	tt3.Frame()
	if tt3.HasText("完成 甲") {
		t.Errorf("收起重开后不应展示条目 %q", tt3.Texts())
	}
}
