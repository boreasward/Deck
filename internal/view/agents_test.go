package view

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"deck/internal/agents"
	"deck/internal/settings"
)

// hcListingScript 生成一个输出指定 JSON 的假 hc 脚本。
func hcListingScript(t *testing.T, dir, json string) string {
	t.Helper()
	path := filepath.Join(dir, "hc.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf '%s' '"+json+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestAgentsPanel 验证 AC-36/38/39 的视图层：连接后按清单渲染，状态独立
// 展示，断线标记过期，恢复后覆盖。
func TestAgentsPanel(t *testing.T) {
	dir := t.TempDir()
	store, _ := settings.Open(dir)
	sh := NewShell(store.Get())
	sh.AttachStore(store)
	t.Cleanup(sh.Close)

	// 未配置 hc：明确显示未连接。
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	sh.Page.Set(PageAgents)
	tt.Frame()
	if !tt.HasText("未连接") {
		t.Fatalf("未配置时 %q", tt.Texts())
	}

	// 配置有效 hc：面板拉取清单并渲染。
	hc := hcListingScript(t, dir, `{"terminals":[{"address":"t1","name":"主代理","agent":"pi","cwd":"/w/a","status":"working","state":"live"},{"address":"t2","name":"审核代理","agent":"","cwd":"/w/b","status":"blocked","state":"finished"},{"address":"t3","name":"空闲代理","agent":"claude","cwd":"/w/c","status":"","state":"live"}],"machines":[]}`)
	sh.ApplyConfig(settings.Config{Version: 1, HCPath: hc})
	tt.Frame()
	waitText(t, tt, "工作中", sh.DrainPosts)
	if !tt.HasText("主代理") || !tt.HasText("pi") || !tt.HasText("/w/a") {
		t.Errorf("缺 Agent 信息 %q", tt.Texts())
	}
	if !tt.HasText("等待处理") {
		t.Errorf("缺等待处理状态 %q", tt.Texts())
	}
	// 交互稿：等待处理的 Agent 附回 Herdr 处理的提示。
	if !tt.HasText("请回 Herdr 处理对话或授权") {
		t.Errorf("等待处理缺提示 %q", tt.Texts())
	}
	if !tt.HasText("已退出") {
		t.Errorf("缺终端存活 %q", tt.Texts())
	}
	if !tt.HasText("状态未知") {
		t.Errorf("缺状态未知 %q", tt.Texts())
	}

	// 断线：hc 换成失败脚本，5 秒内出现断线提示且旧清单标记过期。
	bad := filepath.Join(dir, "bad.sh")
	if err := os.WriteFile(bad, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	sh.ApplyConfig(settings.Config{Version: 1, HCPath: bad})
	waitText(t, tt, "断线", sh.DrainPosts)
	if !tt.HasText("过期") {
		t.Errorf("旧清单未标记过期 %q", tt.Texts())
	}

	// 恢复：换回有效脚本，新名单覆盖。
	sh.ApplyConfig(settings.Config{Version: 1, HCPath: hc})
	waitText(t, tt, "已连接", sh.DrainPosts)
	if tt.HasText("过期") {
		t.Errorf("恢复后仍显示过期 %q", tt.Texts())
	}
}

// TestAgentsRefresh 验证 AC-37：状态变化在轮询周期内可见（手动触发刷新）。
func TestAgentsRefresh(t *testing.T) {
	dir := t.TempDir()
	store, _ := settings.Open(dir)
	sh := NewShell(store.Get())
	sh.AttachStore(store)
	t.Cleanup(sh.Close)

	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	sh.Page.Set(PageAgents)

	hc := hcListingScript(t, dir, `{"terminals":[{"address":"t1","name":"代理","agent":"pi","cwd":"/w","status":"idle","state":"live"}],"machines":[]}`)
	sh.ApplyConfig(settings.Config{Version: 1, HCPath: hc})
	waitText(t, tt, "空闲", sh.DrainPosts)

	// 状态变化后手动刷新立即生效；轮询器每 5 秒自动执行。
	if err := os.MkdirAll(dir+"2", 0o700); err != nil {
		t.Fatal(err)
	}
	hc2 := hcListingScript(t, dir+"2", `{"terminals":[{"address":"t1","name":"代理","agent":"pi","cwd":"/w","status":"working","state":"live"}],"machines":[]}`)
	_ = hc2
	sh.ApplyConfig(settings.Config{Version: 1, HCPath: hc2})
	sh.RefreshAgents()
	waitText(t, tt, "工作中", sh.DrainPosts)
}

// TestAgentsMonitorCancel 验证退出时只取消 Deck 自己的轮询。
func TestAgentsMonitorCancel(t *testing.T) {
	dir := t.TempDir()
	store, _ := settings.Open(dir)
	sh := NewShell(store.Get())
	sh.AttachStore(store)
	hc := hcListingScript(t, dir, `{"terminals":[],"machines":[]}`)
	sh.ApplyConfig(settings.Config{Version: 1, HCPath: hc})
	tt := ui.NewTester(sh.Body, 960, 640)
	sh.Page.Set(PageAgents)
	tt.Frame()
	waitText(t, tt, "已连接，0 个 Agent", sh.DrainPosts)
	sh.Close()
	select {
	case <-sh.Context().Done():
	default:
		t.Error("Close 后上下文未取消")
	}
}

// 确保 monitor 的帧发布接口与视图匹配。
var _ = agents.NewMonitor
var _ = context.Background
var _ = time.Second
