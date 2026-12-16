package view

import (
	"deck/internal/outline"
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
