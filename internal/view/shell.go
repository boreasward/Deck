// Package view 组织 Deck 的窗口界面：外壳在 Today、设置与 Agents 三个页面
// 之间切换，各页面的只读数据由外部状态注入，动作通过回调交还调用方。
package view

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"deck/internal/settings"
	"deck/internal/workspace"
)

// Signal 直接使用 ui.Signal。
type Signal[T comparable] = ui.Signal[T]

// NewSignal 建立信号。
func NewSignal[T comparable](v T) *Signal[T] { return ui.NewSignal(v) }

// Pad 与 Gap 返回常用的内边距与间距属性。
func Pad(v int) style.Attr { return style.Padding(v) }
func Gap(v int) style.Attr { return style.Gap(v) }
func Fill() style.Attr     { return style.Grow(1) }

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
	// defaultText 是设置页的默认项文案。
	defaultText *Signal[string]
	// sqliteStatus 是设置页的数据库状态文案。
	sqliteStatus *Signal[string]
	// hcInput / hcStatus 是设置页的 hc 路径输入与连接状态。
	hcInput, hcStatus *Signal[string]
	// 输入元素句柄，面板重建时重新赋值。
	hcInputEl, vaultInputEl, sqliteInputEl ui.Element
	// 新增运行时表单信号与编辑表单。
	runtimeNewID, runtimeNewPath, runtimeFormError *Signal[string]
	runtimeEditForm                                *runtimeForm
	// runtimeGeneration 驱动设置页重绘。
	runtimeGeneration *Signal[int]
	// agents 是 Agents 页的展示状态。
	agents *agentsModel
	// vaultInput / vaultStatus 是设置页的笔记库输入与校验状态。
	vaultInput, vaultStatus *Signal[string]
	// sqliteInput 是设置页的 SQLite 路径输入。
	sqliteInput *Signal[string]
	// authorized 是设置页的 Deck 写入授权开关。
	authorized *Signal[bool]
	// cfg 是最近一次注入的设置快照。
	cfg settings.Config
	// store 是设置存储；AttachStore 接入后，界面修改回写磁盘。
	store *settings.Store
	// runtimes 管理设置页的运行时展示状态。
	runtimes *runtimesEditor
	// session 与 today 接入 Today 页。
	session *workspace.Session
	today   *todayModel
	// probeDone 非空时，每次探针完成投递 ID（测试用）。
	probeDone chan string
	// postMu 保护 pendingPosts。
	postMu sync.Mutex
	// pendingPosts 是窗口外排队的回填函数（测试环境）。
	pendingPosts []func()
	// ctx 在 Close 时取消，供后台轮询和定时器监听。
	ctx    context.Context
	cancel context.CancelFunc
	// cancelCalls 统计取消被触发的次数，测试用。
	cancelCalls atomic.Int32
	// closed 标记外壳已关闭。
	closed atomic.Bool
	// todayKeyMods 是今天页最近一次指针点击携带的修饰键，供
	// 选择框分流 Shift 范围与 ⌘ 追加（AC-11）。测试可用
	// SetTodayKeyMods 注入。
	todayKeyMods ui.Modifiers
}

// NewShell 建立外壳，初始停留在 Today 页。
func NewShell(cfg settings.Config) *Shell {
	ctx, cancel := context.WithCancel(context.Background())
	return &Shell{
		Page:              NewSignal(PageToday),
		defaultText:       NewSignal("未设置"),
		sqliteStatus:      NewSignal("数据库：未设置"),
		hcInput:           NewSignal(cfg.HCPath),
		hcStatus:          NewSignal("未测试"),
		vaultInput:        NewSignal(cfg.Vault),
		vaultStatus:       NewSignal("未校验"),
		sqliteInput:       NewSignal(cfg.SQLite),
		authorized:        NewSignal(false),
		runtimeGeneration: NewSignal(0),
		agents:            &agentsModel{generation: NewSignal(0)},
		cfg:               cfg,
		ctx:               ctx,
		cancel:            cancel,
		runtimes:          &runtimesEditor{views: map[string]*runtimeView{}},
	}
}

// AttachStore 接入设置存储，此后界面修改通过 Store 回写。
func (s *Shell) AttachStore(store *settings.Store) {
	s.store = store
	s.SyncRuntimeViews()
}

// Config 返回当前设置快照。
func (s *Shell) Config() settings.Config { return s.cfg }

// ApplyConfig 注入新的设置快照。
// ApplyConfig 注入新的设置快照；hc 路径变化时重启 Agents 轮询并重绘。
func (s *Shell) ApplyConfig(cfg settings.Config) {
	s.cfg = cfg
	if s.agents != nil {
		s.agents.mu.Lock()
		changed := s.agents.path != cfg.HCPath
		s.agents.mu.Unlock()
		if changed {
			s.RefreshAgents()
		}
	}
}

// Context 返回外壳的后台上下文。
func (s *Shell) Context() context.Context { return s.ctx }

// Close 取消 Deck 自己的后台工作。重复调用只取消一次。
func (s *Shell) Close() {
	if s.closed.CompareAndSwap(false, true) {
		s.cancelCalls.Add(1)
		s.cancel()
		if s.session != nil {
			s.session.Close()
		}
	}
}

// Body 渲染外壳的全部内容，供窗口和测试共用。
func (s *Shell) Body() {
	// 页签索引与页面一一对应：PageToday=0, PageSettings=1, PageAgents=2。
	// Peek 有意只读一次初始化；后续由下方双向 Watch 同步。
	tab := ui.NewSignal(int(s.Page.Peek()))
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

// settingsPanel 渲染设置页：三条路径、授权开关、默认项与运行时列表。
func (s *Shell) settingsPanel() {
	ui.Column().Style(Pad(16), Gap(8)).Children(func() {
		ui.Text("设置")
		ui.Text(s.defaultText)
		// hc 路径。
		ui.Row().Style(Gap(8)).Children(func() {
			s.hcInputEl = ui.TextInput(s.hcInput).Placeholder("/path/to/hc").Label("hc 路径").Style(style.Grow(1))
			ui.Button("测试连接").OnClick(func() { s.CheckAndSaveHC(s.hcInput.Get()) })
		})
		ui.Text(s.hcStatus)
		// 笔记库与授权。
		ui.Row().Style(Gap(8)).Children(func() {
			ui.TextInput(s.vaultInput).Placeholder("/path/to/vault").Label("笔记库").Style(style.Grow(1))
			ui.Button("应用笔记库").OnClick(func() { s.ApplyVault(s.vaultInput.Get()) })
		})
		ui.Text(s.vaultStatus)
		ui.Row().Style(Gap(8)).Children(func() {
			ui.Switch(s.authorized, "授权开关")
			ui.Button("授权 Deck 写入").OnClick(func() { s.SetAuthorized(true) })
			ui.Button("撤销授权").OnClick(func() { s.SetAuthorized(false) })
		})
		// 开关与按钮共用一个入口：拨动开关同样接通或撤销会话授权。
		ui.Watch(func() bool { return s.authorized.Get() }, func(on, _ bool) {
			s.SetAuthorized(on)
		})
		// SQLite 路径。
		ui.Row().Style(Gap(8)).Children(func() {
			s.sqliteInputEl = ui.TextInput(s.sqliteInput).Placeholder("/path/to/deck.db").Label("SQLite 路径").Style(style.Grow(1))
			ui.Button("检查并保存").OnClick(func() {
				if err := s.CheckAndSaveSQLite(s.sqliteInput.Get(), false); err != nil {
					s.sqliteStatus.Set("检查失败：" + err.Error())
				}
			})
			ui.Button("新建数据库").OnClick(func() {
				if err := s.CheckAndSaveSQLite(s.sqliteInput.Get(), true); err != nil {
					s.sqliteStatus.Set("检查失败：" + err.Error())
				}
			})
		})
		ui.Text(s.sqliteStatus)
		e := s.runtimes
		e.mu.Lock()
		order := append([]string(nil), e.order...)
		views := make(map[string]*runtimeView, len(e.views))
		for id, rv := range e.views {
			views[id] = rv
		}
		e.mu.Unlock()
		cfg := s.Config()
		for _, id := range order {
			s.runtimePanelRow(id, views[id], cfg)
		}
		ui.Dynamic(func() {
			s.runtimeGeneration.Get()
			s.initRuntimeForms()
			s.runtimeAddRow()
			if f := s.runtimeEditForm; f != nil && f.open.Get() {
				s.runtimeEditorPanel(f)
			}
		})
	})
}

// runtimeEditorPanel 渲染编辑表单：标识、路径、模型列表、默认模型与启动参数。
func (s *Shell) runtimeEditorPanel(f *runtimeForm) {
	ui.Column().Style(Pad(8), Gap(6)).Children(func() {
		ui.Text("编辑运行时 " + f.editing)
		ui.TextInput(f.id).Label("标识")
		ui.TextInput(f.path).Label("可执行文件路径")
		ui.TextInput(f.models).Label("模型列表（每行一个）")
		ui.TextInput(f.defaultModel).Label("默认模型")
		ui.TextInput(f.args).Label("启动参数（空格分隔）")
		ui.Row().Style(Gap(8)).Children(func() {
			ui.Button("保存运行时").OnClick(func() { s.SaveRuntimeEditor() })
			ui.Button("取消编辑").OnClick(func() { s.CloseRuntimeEditor() })
		})
		ui.Text(s.runtimeFormError)
	})
}

// Body 渲染外壳的全部内容，供窗口和测试共用。
