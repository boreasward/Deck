package view

import (
	"time"

	"deck/internal/outline"
)

// selectionModel 维护可见顺序中的多选状态与删除确认倒计时。
type selectionModel struct {
	selected map[int]bool
	anchor   int
	batch    []int // 待确认的批量删除
	deadline int64 // 确认截止（毫秒）；0 表示无待确认
}

func (s *Shell) initSelection() {
	if s.today != nil && s.today.selection == nil {
		s.today.selection = &selectionModel{selected: map[int]bool{}}
	}
}

// ToggleSelect 按 ⌘/Ctrl 语义切换单项；Shift 按锚点选范围。改变后驱动面板重绘。
func (s *Shell) ToggleSelect(id int, extend bool) {
	s.initSelection()
	before := len(s.today.selection.selected)
	s.toggleSelect(id, extend)
	if len(s.today.selection.selected) != before && !s.today.rendering {
		s.today.redraw()
	}
}

// toggleSelect 是选择本体逻辑。
func (s *Shell) toggleSelect(id int, extend bool) {
	s.initSelection()
	m := s.today.selection
	if extend {
		if m.anchor == 0 {
			m.anchor = id
		}
		order := s.visibleOrder()
		lo, hi := orderIndex(order, m.anchor), orderIndex(order, id)
		if lo > hi {
			lo, hi = hi, lo
		}
		for _, v := range order[lo : hi+1] {
			m.selected[v] = true
		}
		return
	}
	if m.selected[id] {
		delete(m.selected, id)
	} else {
		m.selected[id] = true
		m.anchor = id
	}
}

// visibleOrder 返回当前可见行的 ID，主列表在前、已完成区展开项在后。
// 已折叠的分组子树不可见，不参与选择（AC-11）。
func (s *Shell) visibleOrder() []int {
	m := s.today
	var order []int
	if m == nil || m.doc == nil {
		return nil
	}
	proj := outline.Project(m.doc)
	var walk func(*outline.Node)
	walk = func(n *outline.Node) {
		order = append(order, n.ID)
		if len(n.Children) > 0 && s.isFolded(proj, n) {
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, n := range m.doc.Roots {
		count := proj.Progress[n.ID]
		if n.State == outline.CheckChecked && (count.Total == 0 || count.Done == count.Total) {
			if !m.completedExpanded.Get() {
				continue // 折叠的完成树不可见，不参与选择
			}
		}
		walk(n)
	}
	return order
}

func orderIndex(order []int, id int) int {
	for i, v := range order {
		if v == id {
			return i
		}
	}
	return 0
}

// SelectedCount 返回当前选中数量（批量条显示用），只计当前可见行：
// 折叠、刷新或重新显示后已不可见的行已退出选择（AC-11）。
func (s *Shell) SelectedCount() int {
	s.initSelection()
	m := s.today
	if len(m.selection.selected) == 0 {
		return 0
	}
	s.pruneSelection()
	return len(m.selection.selected)
}

// pruneSelection 把选择集合裁剪到当前可见行：清余锚点。
func (s *Shell) pruneSelection() {
	m := s.today
	sel := m.selection
	if len(sel.selected) == 0 {
		return
	}
	visible := map[int]bool{}
	for _, id := range s.visibleOrder() {
		visible[id] = true
	}
	for id := range sel.selected {
		if !visible[id] {
			delete(sel.selected, id)
		}
	}
	if !visible[sel.anchor] {
		sel.anchor = 0
	}
}

// ClearSelection 取消后清零，并复位待确认的批量删除（否则 3 秒内
// 重新选择后点「删除所选」会误删上一批）。
func (s *Shell) ClearSelection() {
	s.initSelection()
	s.today.selection.selected = map[int]bool{}
	s.today.selection.anchor = 0
	s.today.selection.batch = nil
	s.today.selection.deadline = 0
}

// CompleteSelected 批量完成：选中的任务及后代全部完成，操作后清空选择。
func (s *Shell) CompleteSelected() error {
	s.initSelection()
	m := s.today
	var ids []int
	for id := range m.selection.selected {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	doc := m.doc
	ordered := outline.Targets(doc, ids, true)
	base := m.state
	err := s.session.Complete(ordered, base)
	s.loadToday(false)
	s.ClearSelection()
	return err
}

// DeleteSelected 首次点击只进入确认状态；3 秒内再次点击才删除。
func (s *Shell) DeleteSelected() error {
	s.initSelection()
	m := s.today
	sel := m.selection
	if sel.deadline == 0 {
		// 首次：记录待删集合与 3 秒截止。
		var ids []int
		for id := range sel.selected {
			ids = append(ids, id)
		}
		sel.batch = ids
		sel.deadline = timeNowMs() + 3000
		return nil
	}
	if timeNowMs() > sel.deadline {
		sel.deadline = 0
		sel.batch = nil
		return nil
	}
	ids := sel.batch
	sel.deadline = 0
	sel.batch = nil
	base := m.state
	err := s.session.Delete(ids, false, base)
	s.loadToday(false)
	s.ClearSelection()
	return err
}

// DeleteConfirmPending 报告是否在等待第二次确认。
func (s *Shell) DeleteConfirmPending() bool {
	s.initSelection()
	return s.today.selection.deadline != 0
}

// DeleteConfirmTrees 返回等待确认的删除涉及多少棵独立子树（父子同选
// 只算一棵）；不在确认状态时为 0（删除确认横幅显示用）。
func (s *Shell) DeleteConfirmTrees() int {
	s.initSelection()
	sel := s.today.selection
	if sel.deadline == 0 || s.today.doc == nil || len(sel.batch) == 0 {
		return 0
	}
	return len(outline.Targets(s.today.doc, sel.batch, false))
}

// ClearCompletedVisible 报告清除入口是否可见。
func (s *Shell) ClearCompletedVisible() bool {
	m := s.today
	if m == nil || m.doc == nil {
		return false
	}
	return len(completedRootIDs(m.doc)) > 0
}

// completedRootIDs 返回全部已完成根，含尚未展示的条目。
func completedRootIDs(doc *outline.Document) []int {
	p := outline.Project(doc)
	var ids []int
	for _, n := range doc.Roots {
		count := p.Progress[n.ID]
		if n.State == outline.CheckChecked && (count.Total == 0 || count.Done == count.Total) {
			ids = append(ids, n.ID)
		}
	}
	return ids
}

// ClickClearCompleted 清除全部已完成条目（含未展示项），保留未完成任务。
func (s *Shell) ClickClearCompleted() error {
	m := s.today
	if m == nil || m.doc == nil {
		return nil
	}
	ids := completedRootIDs(m.doc)
	base := m.state
	err := s.session.Delete(ids, true, base)
	s.loadToday(false)
	s.ClearSelection()
	return err
}

// UndoToday 在 10 秒内撤销最近一批删除。
func (s *Shell) UndoToday() error {
	return s.session.Undo()
}

func timeNowMs() int64 {
	return time.Now().UnixMilli()
}
