package view

import (
	"deck/internal/outline"
)

// foldKeys 返回当前折叠键集合（按日偏好）。
func (s *Shell) foldKeys() map[string]bool {
	m := s.today
	out := map[string]bool{}
	if m == nil || m.prefs == nil {
		return out
	}
	for _, k := range m.prefs.Folded() {
		out[k] = true
	}
	return out
}

// isFolded 报告一个节点当前是否折叠。
func (s *Shell) isFolded(p outline.Projection, n *outline.Node) bool {
	key, ok := p.Keys[n.ID]
	if !ok {
		return false
	}
	return s.foldKeys()[key]
}

// toggleFold 切换一个节点的折叠状态并写回按日偏好。
func (s *Shell) toggleFold(p outline.Projection, n *outline.Node) {
	m := s.today
	if m == nil || m.prefs == nil {
		return
	}
	key, ok := p.Keys[n.ID]
	if !ok {
		return
	}
	folded := s.foldKeys()
	if folded[key] {
		delete(folded, key)
	} else {
		folded[key] = true
	}
	keys := make([]string, 0, len(folded))
	for k := range folded {
		keys = append(keys, k)
	}
	m.prefs.SetFolded(keys)
	m.redraw()
}
