package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"deck/internal/settings"
	"deck/internal/view"
)

// TestShellAssembly 测真实装配：Shell 接收默认设置并可切换三页。
func TestShellAssembly(t *testing.T) {
	cfg := settings.LoadOrDefault()
	sh := view.NewShell(cfg)
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	for _, page := range []view.Page{view.PageSettings, view.PageAgents, view.PageToday} {
		sh.Page.Set(page)
		tt.Frame()
		if got := sh.Page.Get(); got != page {
			t.Fatalf("切换后页 = %v, want %v", got, page)
		}
	}
	sh.Close()
}
