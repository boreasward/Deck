package outline

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Candidate describes an unchecked task and its ancestor titles, in document order.
type Candidate struct {
	ID    int
	Title string
	Path  []string
}

func Preview(yesterday *Document) []Candidate {
	var candidates []Candidate
	if yesterday == nil || !yesterday.HasSection {
		return nil
	}
	var walk func(*Node, []string)
	walk = func(n *Node, path []string) {
		if n.State == CheckUnchecked {
			candidates = append(candidates, Candidate{n.ID, n.Title, slices.Clone(path)})
		}
		path = append(slices.Clone(path), n.Title)
		for _, child := range n.Children {
			walk(child, path)
		}
	}
	for _, n := range yesterday.Roots {
		walk(n, nil)
	}
	return candidates
}

// Pair contains the complete expected bytes for both files.
type Pair struct{ Yesterday, Today []byte }

type splitTree struct {
	node     *Node
	own      bool
	children []*splitTree
}

func splitNode(n *Node) (stay, move *splitTree) {
	before := &splitTree{node: n}
	after := &splitTree{node: n}
	for _, child := range n.Children {
		kept, moved := splitNode(child)
		if kept != nil {
			before.children = append(before.children, kept)
		}
		if moved != nil {
			after.children = append(after.children, moved)
		}
	}
	before.own = n.State == CheckChecked || n.Kind == KindGroup && (len(n.Parts) > 0 || len(after.children) == 0 || len(before.children) > 0)
	after.own = n.State == CheckUnchecked
	if before.own || len(before.children) > 0 {
		stay = before
	}
	if after.own || len(after.children) > 0 {
		move = after
	}
	return stay, move
}

func firstLine(doc *Document, n *Node) []byte {
	_, end, _ := findEOL(doc.Raw, n.Start)
	return doc.Raw[n.Start:end]
}

// renderTree preserves direct parts and their positions relative to owned children.
func renderTree(doc *Document, t *splitTree, columnDelta int) []byte {
	n := t.node
	line := firstLine(doc, n)
	var out bytes.Buffer
	if t.own || n.Kind == KindGroup {
		out.Write(reindent(line, n.Indent, columnDelta))
	} else {
		// A continuation group has no copy of the task's checkbox or owned parts.
		prefix := n.Indent + n.Marker + markerSpace(doc, n)
		title := n.Title
		// Group syntax can otherwise reinterpret a task title as another checkbox.
		if checkboxRe.MatchString(title) || fenceOpen(title) != "" || thematicBreakRe.MatchString(n.Marker+" "+title) {
			title = "\\" + title
		}
		ending := ""
		if pos, end, ok := findEOL(line, 0); ok {
			ending = string(line[pos:end])
		}
		out.Write(reindent([]byte(prefix+title+ending), n.Indent, columnDelta))
	}
	parts := n.Parts
	if !t.own {
		parts = nil
	}
	for _, child := range t.children {
		for len(parts) > 0 && parts[0].Start < child.node.Start {
			out.Write(reindent(doc.Raw[parts[0].Start:parts[0].End], n.Indent, columnDelta))
			parts = parts[1:]
		}
		out.Write(renderTree(doc, child, columnDelta))
	}
	for _, part := range parts {
		out.Write(reindent(doc.Raw[part.Start:part.End], n.Indent, columnDelta))
	}
	return out.Bytes()
}

func reindent(raw []byte, prefix string, delta int) []byte {
	if delta == 0 {
		return raw
	}
	var out bytes.Buffer
	for _, line := range splitLines(raw) {
		if line.text == "" {
			out.Write(raw[line.start:line.end])
			continue
		}
		column := indentationColumn(line.indent, 0)
		if delta > 0 && strings.HasPrefix(line.indent, prefix) && delta%4 == 0 {
			out.WriteString(strings.Repeat(" ", delta) + line.indent)
		} else {
			out.WriteString(strings.Repeat(" ", max(0, column+delta)))
		}
		out.Write(raw[line.start+len(line.indent) : line.end])
	}
	return out.Bytes()
}

func insertionOffset(doc *Document, parent *Node, siblings []*Node) int {
	if parent != nil {
		return parent.End
	}
	if len(siblings) > 0 {
		return siblings[len(siblings)-1].End
	}
	return doc.Section.Start
}

func appendTreeInsertions(yesterday, today *Document, trees []*splitTree, parent *Node, insertions map[int]*bytes.Buffer) {
	siblings := today.Roots
	if parent != nil {
		siblings = parent.Children
	}
	targetColumn := 0
	if parent != nil {
		targetColumn = parent.ContentColumn
	}
	if len(siblings) > 0 {
		targetColumn = siblings[len(siblings)-1].Column
	}
	for _, tree := range trees {
		var matches []*Node
		// Ordinary source groups may merge. A split task's continuation retains its own identity.
		if tree.node.Kind == KindGroup {
			for _, sibling := range siblings {
				if sibling.Kind == KindGroup && sibling.Title == tree.node.Title {
					matches = append(matches, sibling)
				}
			}
		}
		if len(matches) == 1 {
			appendTreeInsertions(yesterday, today, tree.children, matches[0], insertions)
			continue
		}
		offset := insertionOffset(today, parent, siblings)
		if insertions[offset] == nil {
			insertions[offset] = new(bytes.Buffer)
		}
		buf := insertions[offset]
		if buf.Len() > 0 && !endsLine(buf.Bytes()) {
			buf.WriteString(today.EOL)
		}
		buf.Write(renderTree(yesterday, tree, targetColumn-tree.node.Column))
	}
}

type taskContent struct {
	title string
	mark  string
	own   string
}

func taskContents(doc *Document) []taskContent {
	var result []taskContent
	for _, root := range doc.Roots {
		for n := range subtree(root) {
			if n.Kind != KindTask {
				continue
			}
			var own strings.Builder
			// Compare attached content with indentation relative to the item's column.
			for _, p := range n.Parts {
				own.Write(reindent(doc.Raw[p.Start:p.End], n.Indent, -n.Column))
			}
			result = append(result, taskContent{n.Title, string(doc.Raw[n.CheckSpan.Start:n.CheckSpan.End]), own.String()})
		}
	}
	return result
}

func Split(yesterday, today *Document) (Pair, error) {
	if err := editable(yesterday); err != nil {
		return Pair{}, fmt.Errorf("昨天：%w", err)
	}
	if err := editable(today); err != nil {
		return Pair{}, fmt.Errorf("今天：%w", err)
	}
	var stayPatches []patch
	var moved []*splitTree
	for _, n := range yesterday.Roots {
		stay, move := splitNode(n)
		var replacement string
		if stay != nil {
			replacement = string(renderTree(yesterday, stay, 0))
		}
		if replacement != string(yesterday.Raw[n.Start:n.End]) {
			stayPatches = append(stayPatches, patch{Span{n.Start, n.End}, replacement})
		}
		if move != nil {
			moved = append(moved, move)
		}
	}
	yd, err := patchedDocument(yesterday, stayPatches)
	if err != nil {
		return Pair{}, err
	}
	inserts := make(map[int]*bytes.Buffer)
	appendTreeInsertions(yesterday, today, moved, nil, inserts)
	var movePatches []patch
	for offset, buf := range inserts {
		text := buf.String()
		if !endsLine(today.Raw[:offset]) {
			text = today.EOL + text
		}
		if offset < len(today.Raw) && !endsLine([]byte(text)) {
			text += today.EOL
		}
		if len(today.Roots) == 0 && offset < today.Section.End {
			text += today.EOL
		}
		movePatches = append(movePatches, patch{Span{offset, offset}, text})
	}
	td, err := patchedDocument(today, movePatches)
	if err != nil {
		return Pair{}, err
	}
	expectedToday := make(map[taskContent]int)
	for _, c := range taskContents(today) {
		expectedToday[c]++
	}
	var expectedYesterday []taskContent
	for _, c := range taskContents(yesterday) {
		if c.mark == " " {
			expectedToday[c]++
		} else {
			expectedYesterday = append(expectedYesterday, c)
		}
	}
	if !slices.Equal(expectedYesterday, taskContents(yd)) {
		return Pair{}, errors.New("昨日任务或附属内容核对失败")
	}
	for _, c := range taskContents(td) {
		expectedToday[c]--
	}
	for _, count := range expectedToday {
		if count != 0 {
			return Pair{}, errors.New("今日任务或附属内容核对失败")
		}
	}
	return Pair{Yesterday: yd.Raw, Today: td.Raw}, nil
}
