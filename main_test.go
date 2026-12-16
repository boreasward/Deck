package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"deck/internal/settings"
	"deck/internal/view"
	"deck/internal/workspace"
)

// TestShellAssembly 测真实装配：设置存储、Today 会话与外壳三页切换，
// 已保存的库路径在装配后进入会话。
func TestShellAssembly(t *testing.T) {
	dir := t.TempDir()
	store, err := settings.Open(dir)
	if err != nil {
		t.Fatal(err)
	}

	// 造一个合法库并保存到设置，模拟上次会话的选择。
	vault, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"01-journal/daily", ".obsidian", "templates"} {
		if err := os.MkdirAll(filepath.Join(vault, p), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		".obsidian/daily-notes.json": `{"folder":"01-journal/daily","template":"templates/day"}`,
		"templates/day.md":           "## Herdr Todos\n",
	} {
		if err := os.WriteFile(filepath.Join(vault, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := store.Get()
	cfg.Vault = vault
	if err := store.Replace(cfg); err != nil {
		t.Fatal(err)
	}

	sh := view.NewShell(store.Get())
	// 装配顺序与 main.go 一致：AttachStore → Session → AttachSession。
	sh.AttachStore(store)
	session := workspace.NewSession()
	sh.AttachSession(session)

	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	for _, page := range []view.Page{view.PageSettings, view.PageAgents, view.PageToday} {
		sh.Page.Set(page)
		tt.Frame()
		if got := sh.Page.Get(); got != page {
			t.Fatalf("切换后页 = %v, want %v", got, page)
		}
	}

	// 会话已预切换到已保存的库：Vault 返回同一路径（未授权）。
	if path, _ := session.Vault(); filepath.Base(path) != filepath.Base(vault) {
		t.Errorf("会话库 = %q, want %q", path, vault)
	}
	// Today 页在未授权时显示只读原因而不是"请选择笔记库"。
	sh.Page.Set(view.PageToday)
	tt.Frame()
	if tt.HasText("请选择笔记库") {
		t.Errorf("已选库却显示请选择笔记库: %q", tt.Texts())
	}
	sh.Close()
}
