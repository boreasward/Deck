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

func (s *Shell) renderTodayTree(n *outline.Node, depth int) {
	s.renderTaskRow(n, depth)
	// 折叠时不渲染后代。
	if s.foldedNow(n) {
		return
	}
	for _, child := range n.Children {
		s.renderTodayTree(child, depth+1)
	}
}

// foldedNow 按当前投影报告节点是否折叠（无偏好时永为展开）。
func (s *Shell) foldedNow(n *outline.Node) bool {
	m := s.today
	if m == nil || m.doc == nil || m.prefs == nil || len(n.Children) == 0 {
		return false
	}
	p := outline.Project(m.doc)
	return s.isFolded(p, n)
}

func (s *Shell) renderTaskRow(n *outline.Node, depth int) {
	m := s.today
	base := m.state
	disabled := func() bool { return m.reason.Get() != "" }
	selected := s.rowSelected(n.ID)
	ui.Row().Style(Gap(6), style.PaddingLeft(12+depth*16), style.Align(style.Center)).Children(func() {
		// 选择框：单击切换，⌘/Shift 组合语义由 ToggleSelect 处理。
		check := NewSignal(selected)
		ui.Checkbox(check, "选择 "+n.Title)
		firstCheck := true
		ui.Watch(func() bool { return check.Get() }, func(value, prev bool) {
			if firstCheck {
				firstCheck = false
				return
			}
			if value != prev {
				s.ToggleSelect(n.ID, false)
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
			if s.foldedNow(n) {
				label = "展开 " + n.Title
			}
			ui.Button(label).OnClick(func() {
				p := outline.Project(m.doc)
				s.toggleFold(p, n)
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
				p := outline.Project(m.doc)
				s.toggleFold(p, n)
			})
		} else {
			ui.Button(n.Title).OnPointer(func(event ui.PointerEvent) {
				if event.Kind == ui.PointerRelease && event.Button == 0 && event.Clicks == 2 {
					startEdit(false)
				}
			})
		}
		ui.Button("+").Label("新增子任务 " + n.Title).Disabled(disabled).OnClick(func() { startEdit(true) })
	})
}
