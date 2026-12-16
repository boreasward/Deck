// Package view 组织 Deck 的窗口界面：外壳在 Today、设置与 Agents 三个页面
// 之间切换，各页面的只读数据由外部状态注入，动作通过回调交还调用方。
package view

import (
	"context"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/style"

	"deck/internal/settings"
)

// Signal 直接使用 ui.Signal。
type Signal[T comparable] = ui.Signal[T]

// NewSignal 建立信号。
func NewSignal[T comparable](v T) *Signal[T] { return ui.NewSignal(v) }

// Pad 与 Gap 返回常用的内边距与间距属性。
func Pad(v int) style.Attr  { return style.Padding(v) }
func Gap(v int) style.Attr  { return style.Gap(v) }
func Fill() style.Attr      { return style.Grow(1) }

// Page 标识外壳的三个入口。
type Page int

const (
	PageToday Page = iota
	PageSettings
	PageAgents
)

// String 返回页面的可读名称。
func (p Page) String() string {
	switch p {
	case PageToday:
		return "Today"
	case PageSettings:
		return "设置"
	case PageAgents:
		return "Agents"
	}
	return "未知"
}

// Shell 是 Deck 窗口的外壳：顶部的页签切换三个入口，内容区显示当前页面。
// 它持有应用的取消上下文，退出时只取消 Deck 自己的后台工作。
type Shell struct {
	// Page 是当前显示的页面。
	Page *Signal[Page]
	// cfg 是最近一次注入的设置快照。
	cfg settings.Config
	// ctx 在 Close 时取消，供后台轮询和定时器监听。
	ctx    context.Context
	cancel context.CancelFunc
	// cancelCalls 统计取消被触发的次数，测试用。
	cancelCalls atomic.Int32
	// closed 标记外壳已关闭。
	closed atomic.Bool
}

// NewShell 建立外壳，初始停留在 Today 页。
func NewShell(cfg settings.Config) *Shell {
	ctx, cancel := context.WithCancel(context.Background())
	return &Shell{
		Page:   NewSignal(PageToday),
		cfg:    cfg,
		ctx:    ctx,
		cancel: cancel,
	}
}

// Config 返回当前设置快照。
func (s *Shell) Config() settings.Config { return s.cfg }

// ApplyConfig 注入新的设置快照。
func (s *Shell) ApplyConfig(cfg settings.Config) { s.cfg = cfg }

// Context 返回外壳的后台上下文。
func (s *Shell) Context() context.Context { return s.ctx }

// Close 取消 Deck 自己的后台工作。重复调用只取消一次。
func (s *Shell) Close() {
	if s.closed.CompareAndSwap(false, true) {
		s.cancelCalls.Add(1)
		s.cancel()
	}
}

// Body 渲染外壳的全部内容，供窗口和测试共用。
func (s *Shell) Body() {
	// 页签索引与页面一一对应：PageToday=0, PageSettings=1, PageAgents=2。
	tab := ui.NewSignal(int(s.Page.Get()))
	// 页签点击与外部页面驱动双向同步，均在主线程的响应式系统内。
	ui.Watch[int](func() int { return tab.Get() }, func(v, _ int) {
		if Page(v) != s.Page.Get() {
			s.Page.Set(Page(v))
		}
	})
	ui.Watch[int](func() int { return int(s.Page.Get()) }, func(v, _ int) {
		if v != tab.Get() {
			tab.Set(v)
		}
	})

	// 顶部页签：三个入口。
	ui.Tabs(tab, "Today", "设置", "Agents")

	// 内容区按当前页切换。
	ui.TabPanels(tab, s.todayPanel, s.settingsPanel, s.agentsPanel)
}

// todayPanel 渲染 Today 页占位；T16 起接通真实内容。
func (s *Shell) todayPanel() {
	ui.Column().Style(Pad(16), Gap(8)).Children(func() {
		ui.Text("Today")
	})
}

// settingsPanel 渲染设置页占位；T2/T3/T4/T10 起逐步接通。
func (s *Shell) settingsPanel() {
	ui.Column().Style(Pad(16), Gap(8)).Children(func() {
		ui.Text("设置")
	})
}

// agentsPanel 渲染 Agents 页；未配置 hc 或未连接时明确显示。
func (s *Shell) agentsPanel() {
	ui.Column().Style(Pad(16), Gap(8)).Children(func() {
		if s.cfg.HCPath == "" {
			ui.Text("未连接：尚未配置 hc 路径")
			return
		}
		ui.Text("未连接")
	})
}
