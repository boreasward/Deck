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
