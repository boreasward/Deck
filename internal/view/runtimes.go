package view

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"deck/internal/probe"
	"deck/internal/settings"
)

// 运行时探针失败分类，供测试断言使用。
var (
	ErrProbeMissing       = probe.ErrMissing
	ErrProbeNotExecutable = probe.ErrNotExecutable
)

// runtimeView 是设置页里一套运行时的展示状态。status 用信号承载，
// 使面板随检查结果自动重绘。
type runtimeView struct {
	rt settings.Runtime
	// status 是检查状态文案：未检查 / 检查中… / 版本 x / 检查失败：原因。
	status *Signal[string]
	// enabled 是启停开关的信号；翻转时调用 SetEnabled。
	enabled *Signal[bool]
	// syncing 防止回填信号时触发 SetEnabled。
	syncing bool
}

// runtimesEditor 管理设置页的运行时表格、启停、删除、默认选择与检查结果。
type runtimesEditor struct {
	// views 按运行时 ID 保存展示状态。
	views map[string]*runtimeView
	// order 保持展示顺序与配置一致。
	order []string
	// requestID 递增，回填时校验，防止旧请求覆盖新结果。
	requestID int
	// pending 记录有未完成检查的运行时：ID -> 发起时的请求编号。
	pending map[string]int
	mu      sync.Mutex
}

// RuntimeProbe 回填一次检查结果：只接受有未决请求的运行时，迟到或过期
// 结果丢弃。失败显示原因并清空旧版本，成功更新版本。
func (s *Shell) RuntimeProbe(id string, v probe.Version, err error) {
	e := s.runtimes
	e.mu.Lock()
	_, outstanding := e.pending[id]
	delete(e.pending, id)
	e.mu.Unlock()
	rv, ok := e.views[id]
	if !ok || !outstanding {
		return
	}
	if err != nil {
		rv.status.Set("检查失败：" + err.Error())
		return
	}
	rv.status.Set("版本 " + v.Version)
}

// SetDefault 把全局默认项设为 id；空串表示未设置。
func (s *Shell) SetDefault(id string) {
	_ = s.updateConfig(func(c *settings.Config) error {
		c.Default = id
		return nil
	})
}

// SetEnabled 启用或停用一套运行时。停用当前默认项后引用由 settings 清空，
// 界面显示“未设置”。
func (s *Shell) SetEnabled(id string, on bool) {
	_ = s.updateConfig(func(c *settings.Config) error {
		for i := range c.Runtimes {
			if c.Runtimes[i].ID == id {
				c.Runtimes[i].Enabled = on
			}
		}
		return nil
	})
}

// RenameRuntime 改名一套运行时（标识校验由 settings 承担）。
func (s *Shell) RenameRuntime(id, newID string) {
	_ = s.updateConfig(func(c *settings.Config) error {
		for i := range c.Runtimes {
			if c.Runtimes[i].ID == id {
				c.Runtimes[i].ID = newID
				if c.Default == id {
					c.Default = newID
				}
			}
		}
		return nil
	})
	e := s.runtimes
	e.mu.Lock()
	defer e.mu.Unlock()
	if rv, ok := e.views[id]; ok {
		delete(e.views, id)
		e.views[newID] = rv
	}
	for i, oid := range e.order {
		if oid == id {
			e.order[i] = newID
		}
	}
}

// RemoveRuntime 删除一套运行时；若它是默认项，引用由 settings 清空。
func (s *Shell) RemoveRuntime(id string) {
	_ = s.updateConfig(func(c *settings.Config) error {
		out := make([]settings.Runtime, 0, len(c.Runtimes))
		for _, r := range c.Runtimes {
			if r.ID != id {
				out = append(out, r)
			}
		}
		c.Runtimes = out
		return nil
	})
	e := s.runtimes
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.views, id)
	for i, oid := range e.order {
		if oid == id {
			e.order = append(e.order[:i], e.order[i+1:]...)
			break
		}
	}
}

// RenameRuntimeWith 改名一套运行时，失败（如标识冲突）返回错误。
func (s *Shell) RenameRuntimeWith(id, newID string) error {
	if newID == "" || newID == id {
		return errors.New("标识不能为空或与原标识相同")
	}
	err := s.updateConfig(func(c *settings.Config) error {
		for _, r := range c.Runtimes {
			if r.ID == newID {
				return fmt.Errorf("标识 %s 已存在", newID)
			}
		}
		for i := range c.Runtimes {
			if c.Runtimes[i].ID == id {
				c.Runtimes[i].ID = newID
				if c.Default == id {
					c.Default = newID
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	e := s.runtimes
	e.mu.Lock()
	defer e.mu.Unlock()
	if rv, ok := e.views[id]; ok {
		delete(e.views, id)
		e.views[newID] = rv
	}
	for i, oid := range e.order {
		if oid == id {
			e.order[i] = newID
		}
	}
	return nil
}

// redrawRuntimePanel 驱动设置页重绘。
func (s *Shell) redrawRuntimePanel() {
	s.runtimeGeneration.Update(func(v int) int { return v + 1 })
}

// updateConfig 把变更写回 Store 并刷新 Shell 的快照、运行时视图与默认项文案。
func (s *Shell) updateConfig(change func(*settings.Config) error) error {
	if s.store == nil {
		return errors.New("view: 设置存储未接入")
	}
	if err := s.store.Update(change); err != nil {
		return err
	}
	s.ApplyConfig(s.store.Get())
	s.SyncRuntimeViews()
	return nil
}

// SyncRuntimeViews 让运行时展示状态与配置快照一致：新增补建，删除移除，
// 默认项文案同步。视图状态（检查结果）在条目存在期间保留。
func (s *Shell) SyncRuntimeViews() {
	e := s.runtimes
	cfg := s.Config()
	e.mu.Lock()
	seen := map[string]bool{}
	var order []string
	for _, r := range cfg.Runtimes {
		order = append(order, r.ID)
		seen[r.ID] = true
		if rv, ok := e.views[r.ID]; ok {
			rv.rt = r
			rv.syncing = true
			rv.enabled.Set(r.Enabled)
			rv.syncing = false
		} else {
			sw := NewSignal(r.Enabled)
			id := r.ID
			ui.Watch(func() bool { return sw.Get() }, func(v, prev bool) {
				if rv := e.views[id]; rv != nil && !rv.syncing && prev != v {
					s.SetEnabled(id, v)
				}
			})
			e.views[r.ID] = &runtimeView{rt: r, status: NewSignal("未检查"), enabled: sw}
		}
	}
	for id := range e.views {
		if !seen[id] {
			delete(e.views, id)
		}
	}
	e.order = order
	e.mu.Unlock()

	// 默认项文案。
	def := "未设置"
	if cfg.Default != "" {
		def = "默认：" + cfg.Default
	}
	s.defaultText.Set(def)
}

// StartProbe 对一套运行时发起限时检查：先清空旧结果进入检查中状态，
// 后台执行 CheckProgram，完成后投递回主线程回填。旧请求的结果丢弃。
func (s *Shell) StartProbe(id string) {
	e := s.runtimes
	e.mu.Lock()
	rv, ok := e.views[id]
	if !ok {
		e.mu.Unlock()
		return
	}
	path := rv.rt.Executable
	e.requestID++
	reqID := e.requestID
	if e.pending == nil {
		e.pending = map[string]int{}
	}
	e.pending[id] = reqID
	e.mu.Unlock()
	if rv, ok := e.views[id]; ok {
		rv.status.Set("检查中…")
	}

	// 在窗口上下文内捕获（点击处理器内），窗口外为 nil，结果进队列。
	uictx := s.captureContext()
	go func() {
		v, err := probe.CheckProgram(s.ctx, path)
		e.mu.Lock()
		stale := e.pending[id] != reqID
		e.mu.Unlock()
		if stale || s.ctx.Err() != nil || s.closed.Load() {
			return
		}
		s.post(uictx, func() {
			s.RuntimeProbe(id, v, err)
		})
		if s.probeDone != nil {
			select {
			case s.probeDone <- id:
			default:
			}
		}
	}()
}

// captureContext 返回当前窗口上下文；窗口外（测试直接调用）ui.Current 会
// panic，恢复后返回 nil。
func (s *Shell) captureContext() (c *ui.Context) {
	defer func() { _ = recover() }()
	return ui.Current()
}

// pendingCount 返回排队的回调数（测试用）。
func (s *Shell) pendingCount() int {
	s.postMu.Lock()
	defer s.postMu.Unlock()
	return len(s.pendingPosts)
}

// DrainPosts 执行排队的回调（测试环境没有窗口上下文）。
func (s *Shell) DrainPosts() {
	s.postMu.Lock()
	fns := s.pendingPosts
	s.pendingPosts = nil
	s.postMu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// post 把回填函数投递回主线程；有窗口上下文时用 Context.Post，
// 没有时进队列等待 DrainPosts。
func (s *Shell) post(c *ui.Context, fn func()) {
	if c != nil {
		c.Post(fn)
		return
	}
	s.postMu.Lock()
	s.pendingPosts = append(s.pendingPosts, fn)
	s.postMu.Unlock()
}

// runtimeStatusText 返回一套运行时的检查状态文案。
func runtimeStatusText(rv *runtimeView) string {
	if rv == nil {
		return ""
	}
	return rv.status.Get()
}

// runtimeLines 把一套运行时的展示行拼成一段文本，供面板渲染。
func (s *Shell) runtimePanelRow(id string, rv *runtimeView, cfg settings.Config) {
	ui.Row().Style(Gap(8)).Children(func() {
		ui.Text(id)
		// 直接传信号，让面板随检查结果重绘（TabPanels 的内容不跟踪手工 Get）。
		ui.Text(rv.status)
		ui.Switch(rv.enabled, "启停 "+id)
		ui.Button("检查").OnClick(func() { s.StartProbe(id) }).Disabled(func() bool { return !rv.rt.Enabled })
		if cfg.Default != id {
			ui.Button("设为默认").OnClick(func() { s.SetDefault(id) }).Disabled(func() bool { return !rv.rt.Enabled })
		}
		if cfg.Default == id {
			ui.Text("默认")
		}
		ui.Button("改名").OnClick(func() {
			if err := s.RenameRuntimeWith(id, id+"-new"); err == nil {
				s.redrawRuntimePanel()
			}
		})
		ui.Button("编辑 " + id).OnClick(func() { s.openRuntimeEditor(id) })
		ui.Button("删除").OnClick(func() { s.RemoveRuntime(id) })
	})
}

// runtimeAddRow 渲染新增运行时表单：标识与路径输入，提交即保存。
func (s *Shell) runtimeAddRow() {
	ui.Row().Style(Gap(8)).Children(func() {
		ui.TextInput(s.runtimeNewID).Placeholder("标识").Label("新运行时标识").Style(style.Grow(1))
		ui.TextInput(s.runtimeNewPath).Placeholder("可执行文件绝对路径").Label("新运行时路径").Style(style.Grow(1))
		ui.Button("新增运行时").OnClick(func() {
			if err := s.AddRuntime(s.runtimeNewID.Get(), s.runtimeNewPath.Get()); err != nil {
				s.runtimeFormError.Set(err.Error())
				return
			}
			s.runtimeNewID.Set("")
			s.runtimeNewPath.Set("")
			s.runtimeFormError.Set("")
		})
		ui.Text(s.runtimeFormError)
	})
}

// unusedStrings 防止 strings 导入被误删；面板当前不使用。
var _ = strings.TrimSpace
var _ = fmt.Sprintf
