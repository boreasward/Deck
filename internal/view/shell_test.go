package view

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"deck/internal/settings"
)

// TestShellOffline 验证 AC-1：未配置 hc 时三个入口都可以进入，退出只取消
// Deck 自己的后台工作（不触碰外部进程）。视图在无窗口的 Tester 中运行。
func TestShellOffline(t *testing.T) {
	cfg := settings.Config{
		Version:  1,
		HCPath:   "",
		Vault:    "",
		SQLite:   "",
		Default:  "",
		Runtimes: []settings.Runtime{},
	}
	sh := NewShell(cfg)

	tt := ui.NewTester(sh.Body, 960, 640)

	// 默认进入 Today 页。
	if got := sh.Page.Get(); got != PageToday {
		t.Fatalf("初始页 = %v, want %v", got, PageToday)
	}

	// 三个入口都能进入。
	for _, p := range []Page{PageSettings, PageAgents, PageToday} {
		sh.Page.Set(p)
		tt.Frame()
		if got := sh.Page.Get(); got != p {
			t.Fatalf("切换后页 = %v, want %v", got, p)
		}
	}

	// 未配置 hc 时 Agents 页显示未连接。
	sh.Page.Set(PageAgents)
	tt.Frame()
	if !tt.HasText("未连接") {
		t.Errorf("Agents 页文本 %q 中没有“未连接”", tt.Texts())
	}

	// 关闭外壳只取消 Deck 自己的后台工作：上下文取消、不 panic。
	sh.Close()
	select {
	case <-sh.ctx.Done():
	default:
		t.Error("Close 后上下文未取消")
	}
	if sh.cancelCalls.Load() != 1 {
		t.Errorf("cancel 调用次数 = %d, want 1", sh.cancelCalls)
	}
}
