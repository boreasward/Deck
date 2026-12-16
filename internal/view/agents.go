package view

import (
	"context"
	"sync"
	"time"

	"deck/internal/agents"
	"deck/internal/settings"

	"github.com/egoist/mygo/ui"
)

// agentPollInterval 是 Agents 清单的轮询周期（AC-37/39 的 5 秒时限）。
const agentPollInterval = 5 * time.Second

// agentsModel 是 Agents 页的展示状态：最新清单或失败原因。
// 快照来自 agents.Monitor 的轮询帧；断线时旧清单标记过期。
type agentsModel struct {
	mu         sync.Mutex
	snap       *agents.Snapshot
	errReason  string
	generation *Signal[int]
	// started 标记轮询器已启动；换路径后由 RefreshAgents 重置。
	started bool
	path    string
	// cancel 取消当前轮询器；换路径时先取消旧的。
	cancel context.CancelFunc
	// gen 是轮询器代际：旧轮询器的迟到帧按代际丢弃。
	gen int
}

// startAgentsMonitor 在外壳上下文里启动清单轮询；帧回填走 post。
func (s *Shell) startAgentsMonitor() {
	m := s.agents
	m.mu.Lock()
	if m.started || s.cfg.HCPath == "" {
		m.mu.Unlock()
		return
	}
	m.started = true
	m.path = s.cfg.HCPath
	m.gen++
	gen := m.gen
	ctx, cancel := context.WithCancel(s.ctx)
	m.cancel = cancel
	hcPath := m.path
	m.mu.Unlock()
	// 在调用线程捕获窗口上下文；发布回调在后台 goroutine 里直接使用，
	// 不能再读 ui.Current()（与主线程 Frame 并发）。
	uictx := s.captureContext()
	go func(hcPath string, ctx context.Context, gen int) {
		monitor := agents.NewMonitor(agents.New(hcPath), agentPollInterval, func(f agents.Frame) {
			if ctx.Err() != nil || s.closed.Load() {
				return
			}
			s.post(uictx, func() { s.applyAgentsFrame(gen, f) })
		})
		go monitor.Run(ctx)
	}(hcPath, ctx, gen)
}

// applyAgentsFrame 回填一帧轮询结果：旧轮询器的迟到帧丢弃；成功更新
// 清单，失败保留旧清单并标记过期。
func (s *Shell) applyAgentsFrame(gen int, f agents.Frame) {
	m := s.agents
	m.mu.Lock()
	if gen != m.gen {
		m.mu.Unlock()
		return
	}
	switch {
	case f.ErrorReason != "":
		switch {
		case f.Snapshot != nil:
			stale := *f.Snapshot
			stale.Stale = true
			m.snap = &stale
		case m.snap != nil:
			stale := *m.snap
			stale.Stale = true
			m.snap = &stale
		default:
			m.snap = nil
		}
		m.errReason = f.ErrorReason
	case f.Snapshot != nil && f.Snapshot.Connected:
		m.snap = f.Snapshot
		m.errReason = ""
	}
	m.mu.Unlock()
	m.generation.Update(func(v int) int { return v + 1 })
}

// RefreshAgents 换路径或手动刷新：取消旧轮询器后立即重启。
func (s *Shell) RefreshAgents() {
	m := s.agents
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.started = false
	m.mu.Unlock()
	s.startAgentsMonitor()
}

// agentsPanel 渲染 Agents 页：未配置、连接中、断线与清单。
func (s *Shell) agentsPanel() {
	s.startAgentsMonitor()
	m := s.agents
	ui.Column().Style(Pad(16), Gap(8)).Children(func() {
		ui.Dynamic(func() {
			m.generation.Get()
			m.mu.Lock()
			snap, reason := m.snap, m.errReason
			m.mu.Unlock()
			if s.cfg.HCPath == "" {
				ui.Text("未连接：尚未配置 hc 路径")
				return
			}
			if snap == nil {
				if reason != "" {
					ui.Text("未连接：" + reason)
				} else {
					ui.Text("连接中…")
				}
				return
			}
			if snap.Stale {
				ui.Text("断线：" + reason + "（以下清单已过期）")
			} else {
				ui.Text("已连接")
			}
			if snap.Stale {
				// 旧清单加过期标记。
				for _, a := range snap.Agents {
					s.agentRow(a, true)
				}
				return
			}
			if len(snap.Agents) == 0 {
				ui.Text("已连接，0 个 Agent")
				return
			}
			for _, a := range snap.Agents {
				s.agentRow(a, false)
			}
		})
	})
}

// agentRow 渲染一个 Agent：名称、运行时、工作目录、地址、状态与存活。
// 等待处理时附回 Herdr 处理对话或授权的提示（交互稿）。
func (s *Shell) agentRow(a agents.Agent, stale bool) {
	title := a.Name
	if stale {
		title += "（过期）"
	}
	ui.Row().Style(Gap(8)).Children(func() {
		ui.Text(title)
		ui.Text(a.Runtime)
		ui.Text(a.Cwd)
		ui.Text(a.Address)
		ui.Text(a.StatusText)
		ui.Text(a.LifeText)
		if a.StatusText == "等待处理" {
			ui.Text("请回 Herdr 处理对话或授权")
		}
	})
}

// SyncAgentsConfig 在 hc 路径变化后重启轮询。
func (s *Shell) SyncAgentsConfig(cfg settings.Config) {
	s.ApplyConfig(cfg)
}
