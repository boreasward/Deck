package outline

import (
	"strconv"
)

// Progress counts a node's task descendants, excluding the node itself.
type Progress struct{ Done, Total int }

// Projection describes document-order rows and the largest complete subtrees.
type Projection struct {
	Main, Completed []int
	Progress        map[int]Progress
	Keys            map[int]string
}

func Project(doc *Document) Projection {
	p := Projection{Progress: make(map[int]Progress), Keys: make(map[int]string)}
	if doc == nil {
		return p
	}
	var measure func(*Node, string) Progress
	measure = func(n *Node, parentKey string) Progress {
		key := parentKey + "/" + n.Kind.String() + ":" + strconv.Quote(n.Title) + ":" + strconv.Itoa(n.Ordinal)
		p.Keys[n.ID] = key
		var count Progress
		for _, child := range n.Children {
			sub := measure(child, key)
			count.Done += sub.Done
			count.Total += sub.Total
		}
		p.Progress[n.ID] = count
		if n.Kind == KindTask {
			count.Total++
		}
		if n.State == CheckChecked {
			count.Done++
		}
		return count
	}
	var project func(*Node)
	project = func(n *Node) {
		count := p.Progress[n.ID]
		if n.State == CheckChecked && count.Done == count.Total {
			p.Completed = append(p.Completed, n.ID)
			return
		}
		p.Main = append(p.Main, n.ID)
		for _, child := range n.Children {
			project(child)
		}
	}
	for _, root := range doc.Roots {
		measure(root, "")
		project(root)
	}
	return p
}

// Targets returns selected roots in document order. In task-only mode an
// explicitly selected group has no effect on its selected descendants.
func Targets(doc *Document, ids []int, tasksOnly bool) []int {
	selected := make(map[int]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	var result []int
	var visit func(*Node)
	visit = func(n *Node) {
		if selected[n.ID] && (!tasksOnly || n.Kind == KindTask) {
			result = append(result, n.ID)
			return
		}
		for _, child := range n.Children {
			visit(child)
		}
	}
	for _, root := range doc.Roots {
		visit(root)
	}
	return result
}
