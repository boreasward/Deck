package view

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deck/internal/outline"
	"deck/internal/settings"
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

// TestShotRound4 生成第 4 轮截图证据：设置页三条路径的实况状态（含
// 保存失败的新文案）与 Today 视觉回归对照；无 DECK_SHOT_DIR 时跳过。
func TestShotRound4(t *testing.T) {
	dir := os.Getenv("DECK_SHOT_DIR")
	if dir == "" {
		t.Skip("DECK_SHOT_DIR 未设置")
	}

	// ---- 场景 A：设置页三条路径就绪状态（浅色 + 深色）----
	dirRoot := t.TempDir()
	store, err := settings.Open(dirRoot)
	if err != nil {
		t.Fatal(err)
	}
	sh := NewShell(store.Get())
	sh.AttachStore(store)
	sess := workspace.NewSession()
	sh.AttachSession(sess)
	t.Cleanup(sh.Close)
	tt := ui.NewTester(sh.Body, 1200, 800)
	defer tt.Close()
	sh.Page.Set(PageSettings)
	tt.Frame()

	hc := filepath.Join(t.TempDir(), "hc.sh")
	if err := os.WriteFile(hc, []byte("#!/bin/sh\nprintf '{\"terminals\":[],\"machines\":[]}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	vault := testVault(t)
	db := filepath.Join(t.TempDir(), "deck.db")
	sh.hcInput.Set(hc)
	sh.CheckAndSaveHC(hc)
	// 等待后台探针回填（无窗口上下文时回填排队，DrainPosts 执行）。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && strings.Contains(sh.HCStatus(), "连接中") {
		sh.DrainPosts()
		time.Sleep(10 * time.Millisecond)
	}
	sh.DrainPosts()
	sh.ApplyVault(vault)
	if err := sh.CheckAndSaveSQLite(db, true); err != nil {
		t.Fatal(err)
	}
	sh.authorized.Set(true)
	tt.Frame()
	shot(t, tt, "settings-r4-light.png")
	tt.SetDark(true)
	tt.Frame()
	shot(t, tt, "settings-r4-dark.png")
	tt.SetDark(false)

	// ---- 场景 B：保存失败时业务结果与保存原因并存（新文案）----
	shFail := NewShell(settings.Config{})
	sessFail := workspace.NewSession()
	shFail.AttachSession(sessFail)
	t.Cleanup(shFail.Close)
	tf := ui.NewTester(shFail.Body, 1200, 800)
	defer tf.Close()
	shFail.Page.Set(PageSettings)
	tf.Frame()
	shFail.ApplyVault(vault)
	tf.Frame()
	shot(t, tf, "settings-save-fail-light.png")

	// ---- 场景 C：Today 视觉回归对照（数据同第 3 轮场景 A）----
	shT, sessT := newShellWithToday(t)
	tc := ui.NewTester(shT.Body, 1200, 800)
	defer tc.Close()
	shT.Page.Set(PageToday)
	tc.Frame()
	if _, err := sessT.OpenToday(); err != nil {
		t.Fatal(err)
	}
	shotGroup(t, shT, sessT, "组")
	shotAdd(t, shT, sessT, "写作初稿", false, "组")
	shotAdd(t, shT, sessT, "核对资料", false, "组")
	shotAdd(t, shT, sessT, "回复邮件", false, "")
	shotAdd(t, shT, sessT, "整理周报", false, "")
	shT.refreshToday()
	tc.Frame()
	shT.ToggleSelect(findTitle(mustDoc(t, mustState(t, sessT)), "回复邮件"), false)
	shT.ToggleSelect(findTitle(mustDoc(t, mustState(t, sessT)), "整理周报"), false)
	tc.Frame()
	shot(t, tc, "today-r4-light.png")
	tc.SetDark(true)
	tc.Frame()
	shot(t, tc, "today-r4-dark.png")

	// ---- 场景 D：交互稿对齐状态（行内进度、今日任务计数、空态、
	//      Agents 等待处理提示）----
	shA, sessA := newShellWithToday(t)
	td := ui.NewTester(shA.Body, 1200, 800)
	defer td.Close()
	shA.Page.Set(PageToday)
	td.Frame()
	if _, err := sessA.OpenToday(); err != nil {
		t.Fatal(err)
	}
	shotAdd(t, shA, sessA, "回复邮件", false, "")
	shA.refreshToday()
	td.Frame()
	shot(t, td, "today-empty-light.png")
	shotGroup(t, shA, sessA, "组")
	shotAdd(t, shA, sessA, "写作初稿", true, "组")
	shotAdd(t, shA, sessA, "核对资料", false, "组")
	shA.refreshToday()
	td.Frame()
	shot(t, td, "today-progress-light.png")

	shB := NewShell(settings.Config{})
	tb := ui.NewTester(shB.Body, 1200, 800)
	defer tb.Close()
	hcB := hcListingScript(t, t.TempDir(), `{"terminals":[{"address":"t1","name":"主代理","agent":"pi","cwd":"/w/a","status":"blocked","state":"live"}],"machines":[]}`)
	shB.ApplyConfig(settings.Config{Version: 1, HCPath: hcB})
	shB.Page.Set(PageAgents)
	waitText(t, tb, "等待处理", shB.DrainPosts)
	shot(t, tb, "agents-blocked-light.png")
}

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
