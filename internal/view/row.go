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
	for _, child := range n.Children {
		s.renderTodayTree(child, depth+1)
	}
}

func (s *Shell) renderTaskRow(n *outline.Node, depth int) {
	m := s.today
	base := m.state
	disabled := func() bool { return m.reason.Get() != "" }
	ui.Row().Style(Gap(6), style.PaddingLeft(12+depth*16), style.Align(style.Center)).Children(func() {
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
		ui.Button(n.Title).OnPointer(func(event ui.PointerEvent) {
			if event.Kind == ui.PointerRelease && event.Button == 0 && event.Clicks == 2 {
				startEdit(false)
			}
		})
		ui.Button("+").Label("新增子任务 " + n.Title).Disabled(disabled).OnClick(func() { startEdit(true) })
	})
}
