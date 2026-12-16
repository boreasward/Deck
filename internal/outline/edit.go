package outline

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"sort"
	"strings"
)

type Action string

const (
	OpAdd     Action = "add"
	OpRename  Action = "rename"
	OpToggle  Action = "toggle"
	OpSetDone Action = "setDone"
)

type Op struct {
	Type    Action
	ID      int
	Kind    Kind
	Title   string
	Done    *bool
	Version [32]byte
}

// Edit applies an operation to the snapshot identified by op.Version.
func Edit(doc *Document, op Op) ([]byte, error) {
	if err := editable(doc); err != nil {
		return nil, err
	}
	if op.Version != doc.Version || sha256.Sum256(doc.Raw) != doc.Version {
		return nil, errors.New("日记版本已变更")
	}
	node := doc.Node(op.ID)
	if node == nil && (op.ID != 0 || op.Type != OpAdd) {
		return nil, errors.New("当前小节没有对应列表项")
	}
	switch op.Type {
	case OpAdd, OpRename:
		title, err := cleanTitle(op.Title)
		if err != nil {
			return nil, err
		}
		if op.Type == OpAdd {
			return addNode(doc, node, op.Kind, title)
		}
		return renameNode(doc, node, title)
	case OpToggle, OpSetDone:
		done := node.State != CheckChecked
		if op.Type == OpSetDone {
			if op.Done == nil {
				return nil, errors.New("缺少目标完成态")
			}
			done = *op.Done
		}
		return setDone(doc, node, done)
	default:
		return nil, fmt.Errorf("未知编辑操作 %q", op.Type)
	}
}

func editable(doc *Document) error {
	if doc == nil || !doc.HasSection {
		return errors.New("缺少 Herdr Todos 小节")
	}
	if len(doc.Issues) != 0 {
		issue := doc.Issues[0]
		return boundaryError(issue.Line, issue.Reason)
	}
	return nil
}

func cleanTitle(s string) (string, error) {
	if strings.ContainsAny(s, "\r\n\u2028\u2029") {
		return "", errors.New("名称必须为单行")
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("名称不能为空")
	}
	return s, nil
}

type patch struct {
	Span
	replacement string
}

func applyPatches(raw []byte, patches []patch) ([]byte, error) {
	sort.SliceStable(patches, func(i, j int) bool { return patches[i].Start < patches[j].Start })
	var out bytes.Buffer
	cursor := 0
	for _, p := range patches {
		if p.Start < cursor || p.End < p.Start || p.End > len(raw) {
			return nil, errors.New("编辑区间无效或重叠")
		}
		out.Write(raw[cursor:p.Start])
		out.WriteString(p.replacement)
		cursor = p.End
	}
	out.Write(raw[cursor:])
	return out.Bytes(), nil
}

func patchedDocument(doc *Document, patches []patch) (*Document, error) {
	next, err := applyPatches(doc.Raw, patches)
	if err != nil {
		return nil, err
	}
	parsed, err := Parse(next)
	if err != nil {
		return nil, err
	}
	if err := editable(parsed); err != nil {
		return nil, err
	}
	if parsed.Section.End != doc.Section.End+len(next)-len(doc.Raw) {
		return nil, errors.New("编辑会改变任务小节边界")
	}
	return parsed, nil
}

func renameNode(doc *Document, node *Node, title string) ([]byte, error) {
	parsed, err := patchedDocument(doc, []patch{{node.TitleSpan, title}})
	if err != nil {
		return nil, err
	}
	updated := parsed.Node(node.ID)
	shift := len(title) - len(node.Title)
	if updated == nil || updated.Start != node.Start || updated.End != node.End+shift || updated.Kind != node.Kind || updated.Title != title || len(updated.Parts) != len(node.Parts) || len(updated.Children) != len(node.Children) {
		return nil, boundaryError(node.Line, "新名称会改变列表结构")
	}
	for i, part := range node.Parts {
		if updated.Parts[i] != (Span{part.Start + shift, part.End + shift}) {
			return nil, boundaryError(node.Line, "新名称会改变附属内容范围")
		}
	}
	return parsed.Raw, nil
}

func reopenAncestors(doc *Document, node *Node) []patch {
	var changes []patch
	for node != nil {
		if node.State == CheckChecked {
			changes = append(changes, patch{node.CheckSpan, " "})
		}
		node = doc.Node(node.Parent)
	}
	return changes
}

func setDone(doc *Document, node *Node, done bool) ([]byte, error) {
	if node.Kind != KindTask {
		return nil, boundaryError(node.Line, "普通分组没有复选框")
	}
	var changes []patch
	mark := "x"
	if !done {
		mark = " "
		changes = reopenAncestors(doc, doc.Node(node.Parent))
	}
	for n := range subtree(node) {
		if n.Kind == KindTask && (n.State == CheckChecked) != done {
			changes = append(changes, patch{n.CheckSpan, mark})
		}
	}
	next, err := patchedDocument(doc, changes)
	if err != nil {
		return nil, err
	}
	return next.Raw, nil
}

func subtree(node *Node) func(func(*Node) bool) {
	return func(yield func(*Node) bool) {
		var walk func(*Node) bool
		walk = func(n *Node) bool {
			if !yield(n) {
				return false
			}
			for _, child := range n.Children {
				if !walk(child) {
					return false
				}
			}
			return true
		}
		walk(node)
	}
}

func markerSpace(doc *Document, node *Node) string {
	start := node.Start + len(node.Indent) + len(node.Marker)
	end := start
	for end < len(doc.Raw) && (doc.Raw[end] == ' ' || doc.Raw[end] == '\t') {
		end++
	}
	return string(doc.Raw[start:end])
}

func addNode(doc *Document, parent *Node, kind Kind, title string) ([]byte, error) {
	if kind != KindGroup && kind != KindTask {
		return nil, errors.New("列表项类型无效")
	}
	siblings, offset, indent := doc.Roots, doc.Section.Start, ""
	if parent != nil {
		siblings, offset = parent.Children, parent.End
		indent = parent.Indent + strings.Repeat(" ", parent.ContentColumn-parent.Column)
	}
	marker, space, checkSpace := "-", " ", " "
	if len(siblings) > 0 {
		last := siblings[len(siblings)-1]
		indent, marker, space = last.Indent, last.Marker, markerSpace(doc, last)
		if parent == nil {
			offset = last.End
		}
		if last.Kind == KindTask {
			sample := string(doc.Raw[last.CheckSpan.End+1 : last.TitleSpan.Start])
			if strings.Trim(sample, " \t") == "" && sample != "" {
				checkSpace = sample
			}
		}
	}
	content := indent + marker + space + title
	var changes []patch
	if kind == KindTask {
		content = indent + marker + space + "[ ]" + checkSpace + title
		changes = reopenAncestors(doc, parent)
	}
	before, after := "", ""
	if offset > 0 && !endsLine(doc.Raw[:offset]) {
		before = doc.EOL
	}
	if offset < len(doc.Raw) || endsLine(doc.Raw) {
		after = doc.EOL
	}
	start := offset + len(before)
	parentID := 0
	if parent != nil {
		parentID = parent.ID
	}
	insert := func(separator string) ([]byte, error) {
		next, err := patchedDocument(doc, append(changes, patch{Span{offset, offset}, before + content + after + separator}))
		if err != nil {
			return nil, err
		}
		for _, root := range next.Roots {
			for n := range subtree(root) {
				if n.Start == start && n.End == start+len(content)+len(after) && n.Parent == parentID && n.Kind == kind && n.Title == title {
					return next.Raw, nil
				}
			}
		}
		return nil, errors.New("新增会改变列表结构")
	}
	next, err := insert("")
	if err != nil && parent == nil && len(siblings) == 0 && offset < doc.Section.End {
		return insert(doc.EOL)
	}
	return next, err
}

func endsLine(raw []byte) bool {
	return len(raw) > 0 && (raw[len(raw)-1] == '\r' || raw[len(raw)-1] == '\n')
}
