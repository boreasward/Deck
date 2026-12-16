package view

import (
	"testing"

	"deck/internal/outline"
	"github.com/egoist/mygo/ui"
)

// TestFoldGroup 验证 AC-7：单击箭头或分组名折叠/展开子树，同日重开保留，
// 折叠不改日记。
func TestFoldGroup(t *testing.T) {
	sh, sess := newShellWithToday(t)
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	sh.Page.Set(PageToday)
	tt.Frame()

	// 建分组与子任务。
	base, err := sess.OpenToday()
	if err != nil {
		t.Fatal(err)
	}
	if !sh.submitToday(outline.Op{Type: outline.OpAdd, Kind: outline.KindGroup, Title: "工程"}, base) {
		t.Fatal("新增分组失败")
	}
	base, _ = sess.RefreshToday()
	doc := mustDoc(t, base)
	var groupID int
	for _, r := range doc.Roots {
		if r.Title == "工程" && r.Kind == outline.KindGroup {
			groupID = r.ID
		}
	}
	if !sh.submitToday(outline.Op{Type: outline.OpAdd, ID: groupID, Kind: outline.KindTask, Title: "子任务"}, base) {
		t.Fatal("新增子任务失败")
	}
	sh.refreshToday()
	tt.Frame()

	// 子任务可见。
	if !tt.HasText("完成 子任务") {
		t.Fatalf("子任务不可见 %q", tt.Texts())
	}

	// 单击箭头折叠：子任务消失，日记不变（箭头标签变为“展开”）。
	if err := tt.Click("折叠 工程"); err != nil {
		t.Fatalf("点击折叠: %v", err)
	}
	tt.Frame()
	if tt.HasText("完成 子任务") {
		t.Errorf("折叠后子任务仍可见 %q", tt.Texts())
	}
	state, _ := sess.RefreshToday()
	if want := "## Herdr Todos\n- 工程\n  - [ ] 子任务\n"; string(state.Today.Raw) != want {
		t.Errorf("折叠改了日记 %q", state.Today.Raw)
	}

	// 再点箭头展开。
	if err := tt.Click("展开 工程"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("完成 子任务") {
		t.Errorf("展开后子任务不可见 %q", tt.Texts())
	}

	// 单击分组名折叠，再单击展开。
	if err := tt.Click("分组 工程"); err != nil {
		t.Fatalf("点击分组名: %v", err)
	}
	tt.Frame()
	if tt.HasText("完成 子任务") {
		t.Errorf("单击分组名未折叠 %q", tt.Texts())
	}
	if err := tt.Click("分组 工程"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("完成 子任务") {
		t.Errorf("再击分组名未展开 %q", tt.Texts())
	}

	// 折叠后重开外壳：偏好里已持久化，重开仍折叠。
	if err := tt.Click("分组 工程"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(sh.todayPrefsFolded()) == 0 {
		t.Error("折叠键未写入偏好")
	}
	sh2 := NewShell(sh.Config())
	if err := sh2.AttachSessionVault(sess); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sh2.Close)
	tt2 := ui.NewTester(sh2.Body, 960, 640)
	defer tt2.Close()
	sh2.Page.Set(PageToday)
	tt2.Frame()
	if tt2.HasText("完成 子任务") {
		t.Errorf("重开后折叠丢失 %q", tt2.Texts())
	}
}

var _ = outline.KindGroup
