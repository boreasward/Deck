package view

import (
	"fmt"
	"strings"
	"time"

	"deck/internal/outline"
	"deck/internal/workspace"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type todayModel struct {
	input, message, reason *ui.Signal[string]
	group                  *ui.Signal[bool]
	generation             *ui.Signal[int]
	// loadEpoch 是装载触发器：从不变化，Today 面板每次建立时由 Watch
	// 首跑装载一次（组件体只读不写，写在 Watch 的 apply 中）。
	loadEpoch    *ui.Signal[int]
	state        workspace.TodayState
	doc          *outline.Document
	draft        *workspace.TodayState
	row          *rowDraft
	inputElement ui.Element
	// loading 防止 loadToday 重入；rendering 防止重绘期间再触发重绘。
	loading, rendering bool
	prefs              *workspace.Preferences
	completedExpanded  *ui.Signal[bool]
	completedShown     int
	selection          *selectionModel
}

func (s *Shell) AttachSession(session *workspace.Session) {
	s.session = session
	s.today = &todayModel{input: NewSignal(""), message: NewSignal(""), reason: NewSignal(""), group: NewSignal(false), generation: NewSignal(0), loadEpoch: NewSignal(0), completedExpanded: NewSignal(false)}
	if path := s.cfg.Vault; path != "" {
		s.vaultInput.Set(path)
		if err := session.Switch(path); err == nil {
			s.vaultStatus.Set("校验通过：" + path)
		}
	}
}

// todayPrefsFolded 返回 Today 页当前折叠键列表（测试用）。
func (s *Shell) todayPrefsFolded() []string {
	if s.today == nil || s.today.prefs == nil {
		return nil
	}
	return s.today.prefs.Folded()
}

// AttachSessionVault 接入会话并预切换到指定库（测试用）。
func (s *Shell) AttachSessionVault(session *workspace.Session) error {
	s.AttachSession(session)
	if path := s.cfg.Vault; path != "" {
		return session.Switch(path)
	}
	return nil
}

func (s *Shell) loadToday(initialize bool) {
	m := s.today
	if m == nil || s.closed.Load() {
		return
	}
	var state workspace.TodayState
	var err error
	if initialize {
		state, err = s.session.OpenToday()
	} else {
		state, err = s.session.RefreshToday()
	}
	if err != nil {
		if m.state.Scope != (workspace.Scope{}) {
			m.state = workspace.TodayState{}
			m.doc = nil
			m.reset()
			m.redraw()
		}
		m.reason.Set(err.Error())
		return
	}
	if m.state.Scope != state.Scope {
		m.reset()
		m.message.Set("")
		// 按库按日装载折叠偏好；跨日不继承已完成区展开状态。
		m.completedShown = 0
		if prefs, err := workspace.LoadPreferences(state.Scope.VaultPath, state.Scope.Day); err == nil {
			m.prefs = prefs
			m.completedExpanded.Set(prefs.CompletedExpanded())
		} else {
			m.prefs = nil
			m.completedExpanded.Set(false)
		}
	}
	changed := m.doc == nil || m.state.Scope != state.Scope || !m.state.Today.Same(state.Today) || !m.state.Yesterday.Same(state.Yesterday) || m.state.ReadOnly != state.ReadOnly
	m.state = state
	if !changed {
		return
	}
	m.doc, err = outline.Parse(state.Today.Raw)
	reason := state.ReadOnly
	if err != nil {
		reason = err.Error()
	} else if len(m.doc.Issues) != 0 {
		issue := m.doc.Issues[0]
		reason = fmt.Sprintf("第 %d 行，%s", issue.Line, issue.Reason)
	} else if reason == "" && !m.doc.HasSection {
		reason = "今天的日记缺少任务小节"
	}
	m.reason.Set(reason)
	m.loading = false
	if !m.rendering {
		m.redraw()
	}
}

func (m *todayModel) reset() {
	m.input.Set("")
	m.group.Set(false)
	m.draft = nil
	m.row = nil
}
func (m *todayModel) redraw() { m.generation.Update(func(v int) int { return v + 1 }) }

// rowSelected 报告一行当前是否被选中。
func (s *Shell) rowSelected(id int) bool {
	if s.today == nil || s.today.selection == nil {
		return false
	}
	return s.today.selection.selected[id]
}

// DeleteOne 删除单行及其子树（可撤销）。
func (s *Shell) DeleteOne(id int, base workspace.TodayState) error {
	err := s.session.Delete([]int{id}, false, base)
	s.loadToday(false)
	return err
}

// UndoDeadline 返回当前可撤销删除的截止时间（横幅显示用）。
func (s *Shell) UndoDeadline(base workspace.TodayState) time.Time {
	if s.session == nil {
		return time.Time{}
	}
	return s.session.UndoDeadline(base)
}

// UndoTrees 返回当前可撤销删除移除的独立子树数（横幅显示用）。
func (s *Shell) UndoTrees(base workspace.TodayState) int {
	if s.session == nil {
		return 0
	}
	return s.session.UndoTrees(base)
}

// refreshToday 显式重载 Today 快照（测试与外部保存通知使用）。
func (s *Shell) refreshToday() { s.loadToday(false) }

func (s *Shell) submitToday(op outline.Op, base workspace.TodayState) bool {
	op.Version = base.Today.Digest
	err := s.session.Apply(op, base)
	s.loadToday(false)
	if err != nil {
		s.today.message.Set(err.Error())
		return false
	}
	s.today.message.Set("")
	return true
}

func (s *Shell) todayPanel() {
	m := s.today
	if m == nil {
		ui.Text("请选择笔记库")
		return
	}
	// 装载 Today 放在 Watch 的 apply：组件体只读不写（MyGo 响应式规则）。
	// loadEpoch 从不变化，apply 只在面板建立（含每次切回 Today 重建）时
	// 跑一次；后续刷新由下方 tick 与各操作回调触发。
	ui.Watch(func() int { return m.loadEpoch.Get() }, func(_, _ int) {
		s.loadToday(true)
	})
	ctx := ui.Current()
	var stop func()
	var tick func()
	tick = func() {
		s.loadToday(m.state.Scope.Day != s.session.Today())
		stop = ctx.After(time.Second, tick)
	}
	stop = ctx.After(time.Second, tick)
	ui.OnCleanup(func() { stop() })
	ui.Column().Style(style.Grow(1), style.MinHeight(0), Pad(16), Gap(8)).Children(func() {
		ui.Text(func() string { m.generation.Get(); return m.state.Scope.Day })
		ui.Row().Style(Gap(8)).Children(func() {
			input := ui.TextInput(m.input).Placeholder("新增任务或分组").ReadOnly(func() bool { return m.reason.Get() != "" })
			m.inputElement = input.Label("新增条目").Style(style.Grow(1))
			input.OnTextKey(func(k ui.TextKey) bool {
				if k.Key != ui.KeyEscape {
					return false
				}
				m.input.Set("")
				m.draft = nil
				return true
			}).OnSubmit(func() {
				title := strings.TrimSpace(m.input.Get())
				if title == "" || m.reason.Get() != "" {
					return
				}
				base := m.state
				if m.draft != nil {
					base = *m.draft
				}
				kind := outline.KindTask
				if m.group.Get() {
					kind = outline.KindGroup
				}
				if s.submitToday(outline.Op{Type: outline.OpAdd, Kind: kind, Title: title}, base) {
					m.input.Set("")
					m.draft = nil
					m.group.Set(false)
				}
			})
			ui.Checkbox(m.group, "分组")
		})
		ui.Watch(func() string { return m.input.Get() }, func(value, prev string) {
			if value == "" {
				m.draft = nil
				return
			}
			if m.draft == nil && prev == "" {
				base := m.state
				m.draft = &base
			}
		})
		ui.Text(m.reason)
		ui.Text(m.message)
		// 迁移卡片与未决批次横幅。
		migrationUI(s)
		// 今日待办计数（交互稿「今日任务 N」）。
		ui.Dynamic(func() {
			m.generation.Get()
			if m.doc == nil {
				return
			}
			ui.Text("今日任务 " + itoa(countPendingTasks(m.doc)))
		})
		// 批量条：有选中时显示选中数与批量动作。
		ui.Dynamic(func() {
			m.generation.Get()
			if n := s.SelectedCount(); n > 0 {
				ui.Row().Style(Gap(8)).Children(func() {
					ui.Text(func() string {
						if s.DeleteConfirmPending() {
							return "确认删除 " + itoa(s.DeleteConfirmTrees()) + " 棵子树"
						}
						return "已选 " + itoa(n) + " 项"
					})
					ui.Button("完成所选").OnClick(func() {
						if err := s.CompleteSelected(); err != nil {
							m.message.Set(err.Error())
						}
						m.redraw()
					})
					ui.Button("删除所选").OnClick(func() {
						if err := s.DeleteSelected(); err != nil {
							m.message.Set(err.Error())
						}
						m.redraw()
					})
					ui.Button("取消选择").OnClick(func() {
						s.ClearSelection()
						m.redraw()
					})
				})
			}
		})
		// 撤销横幅：10 秒内有可撤销删除时显示（含移除的子树数）。
		ui.Dynamic(func() {
			m.generation.Get()
			if !s.UndoDeadline(m.state).IsZero() {
				ui.Row().Style(Gap(8)).Children(func() {
					ui.Text("已删除 " + itoa(s.UndoTrees(m.state)) + " 棵子树 · 10 秒内可撤销")
					ui.Button("撤销删除").OnClick(func() {
						if err := s.UndoToday(); err != nil {
							m.message.Set(err.Error())
						} else {
							s.loadToday(false)
						}
						m.redraw()
					})
				})
			}
		})
		ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
			ui.Dynamic(func() {
				m.rendering = true
				defer func() { m.rendering = false }()
				m.generation.Get()
				if m.doc == nil {
					return
				}
				proj := outline.Project(m.doc)
				completedSet := map[int]bool{}
				for _, id := range proj.Completed {
					completedSet[id] = true
				}
				shown := false
				for _, n := range m.doc.Roots {
					if completedSet[n.ID] {
						continue // 已完成根移入已完成区
					}
					shown = true
					s.renderTodayTree(n, 0, proj, completedSet)
				}
				// 空状态：全部完成或尚无任务（交互稿空态文案）。
				if !shown {
					if len(completedRootIDs(m.doc)) > 0 {
						ui.Text("今天的任务已全部完成。")
					} else {
						ui.Text("今天还没有任务，在上方输入标题，按回车添加第一项。")
					}
				}
				completedPage(s)
				// 清除入口：有已完成条目时显示。
				if s.ClearCompletedVisible() {
					ui.Button("清除已完成").OnClick(func() {
						if err := s.ClickClearCompleted(); err != nil {
							m.message.Set(err.Error())
						}
						m.redraw()
					})
				}
			})
		})
	})
}

// countPendingTasks 统计文档中未完成的任务数（含已完成区外与混合树内的
// 后代，分组不计；与交互稿「今日任务 N」口径一致）。
func countPendingTasks(doc *outline.Document) int {
	pending := 0
	var visit func(*outline.Node)
	visit = func(n *outline.Node) {
		if n.Kind == outline.KindTask && n.State != outline.CheckChecked {
			pending++
		}
		for _, c := range n.Children {
			visit(c)
		}
	}
	for _, r := range doc.Roots {
		visit(r)
	}
	return pending
}

// itoa 是小整数转字符串（避免 fmt 依赖）。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
