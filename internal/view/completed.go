package view

import (
	"deck/internal/outline"
	"fmt"
	"github.com/egoist/mygo/ui"
)

// completedPage 渲染已完成区：总数、展开按钮和当前页的完成树。
// 折叠偏好由 workspace.Preferences 持久化（按库按日）。
func completedPage(s *Shell) {
	m := s.today
	if m == nil || m.doc == nil {
		return
	}
	p := outline.Project(m.doc)
	var roots []*outline.Node
	for _, n := range m.doc.Roots {
		count := p.Progress[n.ID]
		if n.State == outline.CheckChecked && (count.Total == 0 || count.Done == count.Total) {
			roots = append(roots, n)
		}
	}
	if len(roots) == 0 {
		return
	}
	expanded := m.completedExpanded.Get()
	ui.Text(fmt.Sprintf("已完成 %d", len(roots)))
	if !expanded {
		ui.Button("展开已完成").OnClick(func() {
			m.completedShown = 5
			m.completedExpanded.Set(true)
			// AC-10：重开保留展开偏好，写回按库按日偏好。
			if m.prefs != nil {
				m.prefs.SetCompletedExpanded(true)
			}
		})
		return
	}
	// 展开后提供收起入口，同样写回偏好（重开后保持收起）。
	ui.Button("收起已完成").OnClick(func() {
		m.completedShown = 0
		m.completedExpanded.Set(false)
		if m.prefs != nil {
			m.prefs.SetCompletedExpanded(false)
		}
	})
	limit := m.completedShown
	if limit <= 0 {
		limit = 5
	}
	for i := 0; i < len(roots) && i < limit; i++ {
		s.renderTodayTree(roots[i], 0)
	}
	if len(roots) > limit {
		ui.Button("显示更多").OnClick(func() {
			m.completedShown += 10
			m.generation.Update(func(v int) int { return v + 1 })
		})
	}
}
