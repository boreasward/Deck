package view

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"deck/internal/outline"
	"deck/internal/workspace"
	"github.com/egoist/mygo/ui"
)

// 测试辅助：环境变量 DECK_SHOT_DIR 非空时把当前帧存为 PNG。
// 只在本地生成截图证据时使用，CI 下自动跳过。
func shot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("DECK_SHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
	t.Logf("saved %s", name)
}

// shotAdd 建一条任务（可指定分组父节点与完成态）。
func shotAdd(t *testing.T, sh *Shell, sess *workspace.Session, title string, done bool, group string) {
	t.Helper()
	base, err := sess.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	doc := mustDoc(t, base)
	op := outline.Op{Type: outline.OpAdd, Kind: outline.KindTask, Title: title}
	if group != "" {
		op.ID = findTitle(doc, group)
	}
	if !sh.submitToday(op, base) {
		t.Fatalf("新增 %s 失败", title)
	}
	if done {
		base, err = sess.RefreshToday()
		if err != nil {
			t.Fatal(err)
		}
		doc = mustDoc(t, base)
		done := true
		if !sh.submitToday(outline.Op{Type: outline.OpSetDone, ID: findTitle(doc, title), Done: &done}, base) {
			t.Fatalf("完成 %s 失败", title)
		}
	}
}

// shotGroup 建一个分组。
func shotGroup(t *testing.T, sh *Shell, sess *workspace.Session, title string) {
	t.Helper()
	base, err := sess.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	if !sh.submitToday(outline.Op{Type: outline.OpAdd, Kind: outline.KindGroup, Title: title}, base) {
		t.Fatalf("新增分组 %s 失败", title)
	}
}

func findTitle(doc *outline.Document, title string) int {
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
	return 0
}

// TestShotRound3 生成第 3 轮页面截图证据；无 DECK_SHOT_DIR 时立即返回。
func TestShotRound3(t *testing.T) {
	dir := os.Getenv("DECK_SHOT_DIR")
	if dir == "" {
		t.Skip("DECK_SHOT_DIR 未设置")
	}

	// ---- 场景 A：Today 多选 / 批量条 / 折叠 ----
	sh, sess := newShellWithToday(t)
	tt := ui.NewTester(sh.Body, 1200, 800)
	defer tt.Close()
	sh.Page.Set(PageToday)
	tt.Frame()
	if _, err := sess.OpenToday(); err != nil {
		t.Fatal(err)
	}
	shotGroup(t, sh, sess, "组")
	shotAdd(t, sh, sess, "写作初稿", false, "组")
	shotAdd(t, sh, sess, "核对资料", false, "组")
	shotAdd(t, sh, sess, "回复邮件", false, "")
	shotAdd(t, sh, sess, "整理周报", false, "")
	sh.refreshToday()
	tt.Frame()

	// 预置多选：回复邮件 + 整理周报（锚点+普通切换）。
	sh.ToggleSelect(findTitle(mustDoc(t, mustState(t, sess)), "回复邮件"), false)
	sh.ToggleSelect(findTitle(mustDoc(t, mustState(t, sess)), "整理周报"), false)
	tt.Frame()
	shot(t, tt, "today-light.png")

	tt.SetDark(true)
	tt.Frame()
	shot(t, tt, "today-dark.png")
	tt.SetDark(false)

	// Shift 范围选择后的批量条（导出的 extend 路径，带重绘）。
	sh.ClearSelection()
	sh.ToggleSelect(findTitle(mustDoc(t, mustState(t, sess)), "回复邮件"), false)
	sh.ToggleSelect(findTitle(mustDoc(t, mustState(t, sess)), "整理周报"), true)
	tt.Frame()
	shot(t, tt, "today-selection-light.png")

	// 折叠分组：子任务隐藏。
	if err := tt.Click("折叠 组"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	shot(t, tt, "today-folded-light.png")

	// 深色 + 最小尺寸 960×600（新 Tester 保持既有状态）。
	tm := ui.NewTester(sh.Body, 960, 600)
	defer tm.Close()
	tm.SetDark(true)
	tm.Frame()
	shot(t, tm, "today-min-dark.png")
	tm.SetDark(false)
	tm.Frame()
	shot(t, tm, "today-min-light.png")

	// ---- 场景 B：已完成区折叠/展开/收起 ----
	shB, sessB := newShellWithToday(t)
	ttB := ui.NewTester(shB.Body, 1200, 800)
	defer ttB.Close()
	shB.Page.Set(PageToday)
	ttB.Frame()
	if _, err := sessB.OpenToday(); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 8; i++ {
		shotAdd(t, shB, sessB, fmt.Sprintf("已完成任务%d", i), true, "")
	}
	shotAdd(t, shB, sessB, "剩余任务", false, "")
	shB.refreshToday()
	ttB.Frame()
	shot(t, ttB, "completed-folded-light.png")
	if err := ttB.Click("展开已完成"); err != nil {
		t.Fatal(err)
	}
	ttB.Frame()
	shot(t, ttB, "completed-expanded-light.png")
	ttB.SetDark(true)
	ttB.Frame()
	shot(t, ttB, "completed-expanded-dark.png")
	ttB.SetDark(false)
	if err := ttB.Click("收起已完成"); err != nil {
		t.Fatal(err)
	}
	ttB.Frame()
	shot(t, ttB, "completed-collapsed-light.png")
}
