package view

import (
	"deck/internal/outline"
	"deck/internal/workspace"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type rowDraft struct {
	id    int
	base  workspace.TodayState
	add   bool
	title *ui.Signal[string]
	focus bool
}

// renderTodayTree 渲染一棵主列表树：已完成子树移入已完成区，不在主
// 列表渲染（AC-9，含分组内的完成子树）。
func (s *Shell) renderTodayTree(n *outline.Node, depth int, proj outline.Projection, completedSet map[int]bool) {
	if completedSet[n.ID] {
		return
	}
	s.renderTaskRow(n, depth, proj)
	// 折叠时不渲染后代。
	if s.foldedNow(n, proj) {
		return
	}
	for _, child := range n.Children {
		s.renderTodayTree(child, depth+1, proj, completedSet)
	}
}

// foldedNow 按当前投影报告节点是否折叠（无偏好时永为展开）。
func (s *Shell) foldedNow(n *outline.Node, proj outline.Projection) bool {
	m := s.today
	if m == nil || m.doc == nil || m.prefs == nil || len(n.Children) == 0 {
		return false
	}
	return s.isFolded(proj, n)
}

func (s *Shell) renderTaskRow(n *outline.Node, depth int, proj outline.Projection) {
	m := s.today
	base := m.state
	disabled := func() bool { return m.reason.Get() != "" }
	selected := s.rowSelected(n.ID)
	// 行内进度 m/n：全部后代任务中已完成数（含已移入已完成区的后代，
	// 分组不计；AC-9 的进度口径），有后代任务时显示在标题旁。
	prog := proj.Progress[n.ID]
	ui.Row().Style(Gap(6), style.PaddingLeft(12+depth*16), style.Align(style.Center)).Children(func() {
		// 捕获本行点击携带的修饰键，供选择框分流（AC-11）。
		trackMods := func(event ui.PointerEvent) {
			if event.Kind == ui.PointerPress {
				s.todayKeyMods = event.Mods
			}
		}
		// 选择框：无修饰键单击切换单项；Shift 从锚点选连续范围；
		// ⌘/Ctrl Shift 在当前选择上追加范围（AC-11）。OnClick 覆盖
		// Checkbox 内建 toggle，避免重复翻转。
		check := NewSignal(selected)
		ui.Checkbox(check, "选择 "+n.Title).OnPointer(trackMods).OnClick(func() {
			if s.todayKeyMods&ui.Shift != 0 {
				// Shift（含 ⌘Shift）：从锚点选范围；追加语义由
				// toggleSelect 自身保证（只在原有集合上扩）。
				s.toggleSelect(n.ID, true)
			} else {
				// 无修饰键或 ⌘/Ctrl 单击：切换单项。
				s.ToggleSelect(n.ID, false)
			}
			if !s.today.rendering {
				m.redraw()
			}
		})
		// 删除行：移除该行及整个子树。
		ui.Button("删除").Label("删除 " + n.Title).Disabled(disabled).OnClick(func() {
			if err := s.DeleteOne(n.ID, base); err != nil {
				m.message.Set(err.Error())
			}
			m.redraw()
		})
		// 分组折叠箭头：有子项时显示，点击切换。
		if n.Kind == outline.KindGroup && len(n.Children) > 0 {
			label := "折叠 " + n.Title
			if s.foldedNow(n, proj) {
				label = "展开 " + n.Title
			}
			ui.Button(label).OnClick(func() {
				s.toggleFold(proj, n)
			})
		}
		if n.Kind == outline.KindTask {
			checked := NewSignal(n.State == outline.CheckChecked)
			ui.Checkbox(checked, "完成 "+n.Title).Disabled(disabled)
			// Watch 的首次 apply 以零值 prev 运行，不是用户点击；跳过首帧。
			first := true
			ui.Watch(func() bool { return checked.Get() }, func(value, prev bool) {
				if first {
					first = false
					return
				}
				if value == prev || disabled() {
					return
				}
				if !s.submitToday(outline.Op{Type: outline.OpSetDone, ID: n.ID, Done: &value}, base) {
					checked.Set(prev)
				}
			})
		}
		if d := m.row; d != nil && d.id == n.ID {
			action, kind, label := outline.OpRename, n.Kind, "改名"
			if d.add {
				action, kind, label = outline.OpAdd, outline.KindTask, "新增子任务"
			}
			el := ui.TextInput(d.title).ReadOnly(disabled).OnTextKey(func(k ui.TextKey) bool {
				if k.Key != ui.KeyEscape {
					return false
				}
				m.row = nil
				m.redraw()
				return true
			}).OnSubmit(func() {
				if s.submitToday(outline.Op{Type: action, ID: d.id, Kind: kind, Title: d.title.Get()}, d.base) {
					m.row = nil
					m.redraw()
				}
			}).Label(label).Style(style.Grow(1))
			if d.focus {
				d.focus = false
				ui.Current().After(0, func() { el.Focus() })
			}
			return
		}
		startEdit := func(add bool) {
			if disabled() {
				return
			}
			title := n.Title
			if add {
				title = ""
			}
			m.row = &rowDraft{id: n.ID, base: base, add: add, title: NewSignal(title), focus: true}
			m.redraw()
		}
		if n.Kind == outline.KindGroup && len(n.Children) > 0 {
			// 单击分组名折叠/展开，不进入编辑。
			ui.Button("分组 " + n.Title).OnClick(func() {
				s.toggleFold(proj, n)
			})
		} else {
			ui.Button(n.Title).OnPointer(func(event ui.PointerEvent) {
				trackMods(event)
				if event.Kind == ui.PointerRelease && event.Button == 0 && event.Clicks == 2 {
					startEdit(false)
				}
			})
		}
		if prog.Total > 0 {
			ui.Text(itoa(prog.Done) + "/" + itoa(prog.Total))
		}
		ui.Button("+").Label("新增子任务 " + n.Title).Disabled(disabled).OnClick(func() { startEdit(true) })
	})
}
