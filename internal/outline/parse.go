// Package outline 对 Obsidian 日记的原文做纯字节解析、编辑与跨日拆分。
// 只处理内存字节，不访问磁盘。
package outline

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Kind 区分节点种类。
type Kind int

const (
	// KindGroup 是没有复选框的普通列表项，界面上显示为分组。
	KindGroup Kind = iota
	// KindTask 是带复选框的任务。
	KindTask
)

// String 返回种类的标识，用于同级同类序号的键。
func (k Kind) String() string {
	if k == KindTask {
		return "task"
	}
	return "group"
}

// CheckState 是任务的勾选状态。
type CheckState int

const (
	// CheckNone 表示非任务节点。
	CheckNone CheckState = iota
	// CheckUnchecked 是 [ ]。
	CheckUnchecked
	// CheckChecked 是 [x] 或 [X]。
	CheckChecked
	// CheckUnknown 是其他标记，记录问题。
	CheckUnknown
)

// Span 是原文中的左闭右开字节区间。
type Span struct {
	Start int
	End   int
}

// Issue 是解析时发现的语法问题。
type Issue struct {
	Line   int
	Reason string
}

// Node 是任务小节里的一个列表项。Start/End 覆盖整个子树。
type Node struct {
	ID            int    // 快照内编号，从 1 开始按文档序分配
	Parent        int    // 父编号，根为 0
	Kind          Kind   // 分组或任务
	Title         string // 标题（去除复选框与首尾空白）
	State         CheckState
	Indent        string // 原文缩进（Tab 原样保留）
	Marker        string // 列表标记：- * +
	Line          int    // 1-based 行号
	Start         int    // 子树起始字节
	End           int    // 子树结束字节
	Parts         []Span // 直接附属片段（说明、链接、代码块）
	TitleSpan     Span   // 去除首尾空白的标题范围
	CheckSpan     Span   // 复选状态字符范围，分组为空
	Column        int
	ContentColumn int
	Children      []*Node
	Ordinal       int // 同级同类序号，从 1 开始
}

// Document 是解析结果：完整原文、任务小节范围、树与问题。
type Document struct {
	Raw        []byte
	Version    [32]byte
	EOL        string
	HasSection bool
	Section    Span
	Roots      []*Node
	Issues     []Issue
}

// Node 返回快照内编号对应的节点；找不到返回 nil。
func (d *Document) Node(id int) *Node {
	var walk func([]*Node) *Node
	walk = func(nodes []*Node) *Node {
		for _, n := range nodes {
			if n.ID == id {
				return n
			}
			if c := walk(n.Children); c != nil {
				return c
			}
		}
		return nil
	}
	return walk(d.Roots)
}

var (
	bomUTF8         = []byte{0xEF, 0xBB, 0xBF}
	targetHeadingRe = regexp.MustCompile(`^## Herdr Todos[ \t]*$`)
	headingRe       = regexp.MustCompile(`^#{1,6}([ \t]|$)`)
	sectionEndRe    = regexp.MustCompile(`^#{1,2}([ \t]|$)`)
	frontMatterRe   = regexp.MustCompile(`^---[ \t]*$`)
	thematicBreakRe = regexp.MustCompile(`^(\*([ \t]*\*){2,}|-([ \t]*-){2,}|_([ \t]*_){2,})[ \t]*$`)
	listMarkerRe    = regexp.MustCompile(`^([-*+]|\d{1,9}[.)])([ \t]+)(.*)$`)
	checkboxRe      = regexp.MustCompile(`^\[([^\[\]])\]([ \t]+|$)(.*)$`)
	orderedOneRe    = regexp.MustCompile(`^1[.)]$`)
	orderedRe       = regexp.MustCompile(`^\d{1,9}[.)]([ \t]|$)`)
	fenceOpenRe     = regexp.MustCompile("^(`{3,}|~{3,})(.*)$")
	fenceCloseRe    = regexp.MustCompile("^(`{3,}|~{3,})[ \t]*$")
	indentRe        = regexp.MustCompile(`^[ \t]*`)
	eolRe           = regexp.MustCompile(`\r\n|\n|\r`)
	commentTokenRe  = regexp.MustCompile("`+|<!--|%%|\\\\.")
)

func boundaryError(line int, reason string) error {
	return fmt.Errorf("第 %d 行：%s", line, reason)
}

// line 是一行切分后的物理行。
type line struct {
	num    int    // 1-based 行号
	start  int    // 行起始字节（含 BOM）
	end    int    // 行结束字节（含换行符）
	indent string // 前导空格与 Tab
	text   string // 去掉缩进后的行内容（不含换行）
}

// findEOL 从 from 起找第一个换行（\r\n、\n 或 \r）。
func findEOL(raw []byte, from int) (index, end int, ok bool) {
	for i := from; i < len(raw); i++ {
		switch raw[i] {
		case '\n':
			return i, i + 1, true
		case '\r':
			if i+1 < len(raw) && raw[i+1] == '\n' {
				return i, i + 2, true
			}
			return i, i + 1, true
		}
	}
	return -1, len(raw), false
}

// splitLines 把原文切成物理行，首行去掉 BOM。
func splitLines(raw []byte) []line {
	lines := []line{}
	hasBOM := bytes.HasPrefix(raw, bomUTF8)
	start := 0
	for start < len(raw) {
		nlStart, nlEnd, found := findEOL(raw, start)
		end := len(raw)
		textEnd := len(raw)
		if found {
			end = nlEnd
			textEnd = nlStart
		}
		bodyStart := start
		if start == 0 && hasBOM {
			bodyStart = len(bomUTF8)
		}
		full := raw[bodyStart:textEnd]
		indent := indentRe.FindString(string(full))
		lines = append(lines, line{
			num:    len(lines) + 1,
			start:  start,
			end:    end,
			indent: indent,
			text:   string(full[len(indent):]),
		})
		start = end
	}
	return lines
}

// indentationColumn 计算缩进列，Tab 前进至下个四列边界。
func indentationColumn(indent string, column int) int {
	for _, r := range indent {
		if r == '\t' {
			column += 4 - column%4
		} else {
			column++
		}
	}
	return column
}

// fenceOpen 返回行首开启的围栏记号（``` 或 ~~~），无法开启时为空。
func fenceOpen(text string) string {
	m := fenceOpenRe.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	if m[1][0] == '`' && strings.Contains(m[2], "`") {
		return ""
	}
	return m[1]
}

// fenceCloses 报告 text 是否闭合 opening 开启的围栏。
func fenceCloses(text, opening string) bool {
	m := fenceCloseRe.FindStringSubmatch(text)
	return m != nil && m[1][0] == opening[0] && len(m[1]) >= len(opening)
}

// fenceEnd 从 openingIndex+1 起找围栏闭合行，返回其下标。
func fenceEnd(lines []line, openingIndex int, fence string, contentColumn int) (int, error) {
	for idx := openingIndex + 1; idx < len(lines); idx++ {
		ln := lines[idx]
		if ln.text == "" {
			continue
		}
		column := indentationColumn(ln.indent, 0)
		if column < contentColumn {
			return 0, boundaryError(ln.num, "代码围栏缩进超出所属列表")
		}
		if column < contentColumn+4 && fenceCloses(ln.text, fence) {
			return idx, nil
		}
	}
	return 0, boundaryError(lines[openingIndex].num, "代码围栏未闭合")
}

// openComment 是跨行注释的开启状态。
type openComment struct {
	end  string
	line int
}

// commentAtEnd 扫描一行的行内记号，返回仍未闭合的注释状态。
func commentAtEnd(text string, open *openComment, lineNum int) *openComment {
	start := 0
	for start < len(text) {
		if open != nil {
			rel := strings.Index(text[start:], open.end)
			if rel < 0 {
				return open
			}
			start += rel + len(open.end)
			open = nil
			continue
		}
		loc := commentTokenRe.FindStringIndex(text[start:])
		if loc == nil {
			break
		}
		idx := start + loc[0]
		token := text[start+loc[0] : start+loc[1]]
		start = start + loc[1]
		if token[0] == '`' {
			// 成对的反引号：下一个等长反引号串闭合它。
			found := false
			pos := start
			for pos < len(text) {
				if text[pos] != '`' {
					pos++
					continue
				}
				j := pos
				for j < len(text) && text[j] == '`' {
					j++
				}
				if j-pos == len(token) {
					start = j
					found = true
					break
				}
				pos = j
			}
			if !found {
				start = idx + len(token)
			}
		} else if token == "<!--" || token == "%%" {
			end := "-->"
			if token == "%%" {
				end = "%%"
			}
			open = &openComment{end: end, line: lineNum}
		}
	}
	return open
}

// listInfo 是一行识别出的列表标记信息。
type listInfo struct {
	marker        string
	body          string
	space         string
	contentColumn int
}

// block 是一个不可再分的原文块：一行或一个多行块（围栏、跨行注释）。
type block struct {
	ln       line
	column   int
	start    int
	end      int
	firstEnd int
	opaque   bool
	list     *listInfo
}

// blockScanner 按 bodyBlocks 的语义产出块。
type blockScanner struct {
	lines              []line
	index              int
	started            bool
	outsideListColumns []int
	paragraph          bool
	paragraphDepth     int
	sectionCol         func(column int) int // 返回 -1 表示小节外
}

func (bs *blockScanner) next() (block, error, bool) {
	if !bs.started {
		bs.started = true
		if len(bs.lines) > 0 && bs.lines[0].indent == "" && frontMatterRe.MatchString(bs.lines[0].text) {
			idx := -1
			for i := 1; i < len(bs.lines); i++ {
				if bs.lines[i].indent == "" && frontMatterRe.MatchString(bs.lines[i].text) {
					idx = i
					break
				}
			}
			if idx < 0 {
				return block{}, boundaryError(1, "YAML 未闭合"), false
			}
			bs.index = idx + 1
		}
	}

	if bs.index >= len(bs.lines) {
		return block{}, nil, false
	}
	first := bs.lines[bs.index]
	text, ln, indent := first.text, first, first.indent
	column := indentationColumn(indent, 0)
	sectionColumn := bs.sectionCol(column)
	if sectionColumn >= 0 {
		bs.outsideListColumns = bs.outsideListColumns[:0]
	} else if text != "" {
		for len(bs.outsideListColumns) > 0 && bs.outsideListColumns[len(bs.outsideListColumns)-1] > column {
			bs.outsideListColumns = bs.outsideListColumns[:len(bs.outsideListColumns)-1]
		}
	}
	contentColumn := 0
	if sectionColumn >= 0 {
		contentColumn = sectionColumn
	} else if len(bs.outsideListColumns) > 0 {
		contentColumn = bs.outsideListColumns[len(bs.outsideListColumns)-1]
	}

	if strings.HasPrefix(text, ">") || (text != "" && column >= contentColumn+4) {
		bs.paragraph = false
		blk := block{ln: ln, column: column, start: first.start, end: first.end, firstEnd: first.end, opaque: true}
		bs.index++
		return blk, nil, true
	}

	markerEnd := 0
	var list *listInfo
	if m := listMarkerRe.FindStringSubmatch(text); m != nil {
		markerEnd = column + len(m[1])
		list = &listInfo{marker: m[1], body: m[3], space: m[2], contentColumn: indentationColumn(m[2], markerEnd)}
	}
	if list != nil && list.body != "" && list.contentColumn > markerEnd+4 {
		bs.paragraph = false
		blk := block{ln: ln, column: column, start: first.start, end: first.end, firstEnd: first.end, opaque: true, list: list}
		bs.index++
		return blk, nil, true
	}

	listFence := ""
	if list != nil {
		listFence = fenceOpen(list.body)
	}
	fence := listFence
	if fence == "" {
		fence = fenceOpen(text)
	}
	if fence != "" {
		fenceContent := contentColumn
		if listFence != "" {
			fenceContent = list.contentColumn
		}
		closing, err := fenceEnd(bs.lines, bs.index, fence, fenceContent)
		if err != nil {
			return block{}, err, false
		}
		bs.paragraph = false
		blk := block{ln: ln, column: column, start: first.start, end: bs.lines[closing].end, firstEnd: first.end, opaque: true, list: list}
		bs.index = closing + 1
		return blk, nil, true
	}

	opaque := strings.HasPrefix(text, "<!--") || strings.HasPrefix(text, "%%")
	comment := commentAtEnd(text, nil, ln.num)
	for comment != nil {
		bs.index++
		if bs.index == len(bs.lines) {
			return block{}, boundaryError(comment.line, "注释未闭合"), false
		}
		comment = commentAtEnd(bs.lines[bs.index].text, comment, bs.lines[bs.index].num)
	}
	paragraphLive := bs.paragraph && bs.paragraphDepth <= len(bs.outsideListColumns)
	startsList := false
	if list != nil {
		startsList = sectionColumn >= 0 || len(list.marker) == 1 || orderedOneRe.MatchString(list.marker) || !paragraphLive
	}
	separator := !opaque && thematicBreakRe.MatchString(text)
	if sectionColumn < 0 && startsList && !opaque && !separator {
		bs.outsideListColumns = append(bs.outsideListColumns, list.contentColumn)
	}
	bs.paragraph = !opaque && text != "" && !startsList && !headingRe.MatchString(text) && !separator
	bs.paragraphDepth = len(bs.outsideListColumns)
	blk := block{ln: ln, column: column, start: first.start, end: bs.lines[bs.index].end, firstEnd: first.end, opaque: opaque, list: list}
	bs.index++
	return blk, nil, true
}

// stackEntry 是建树时栈里的一层。
type stackEntry struct {
	item          *Node
	column        int
	contentColumn int
	ordinals      map[string]int
}

func depthForColumn(stack []*stackEntry, column int) int {
	depth := len(stack)
	for depth > 0 && stack[depth-1].column >= column {
		depth--
	}
	return depth
}

func addPart(n *Node, start, end int) {
	if len(n.Parts) > 0 && n.Parts[len(n.Parts)-1].End == start {
		n.Parts[len(n.Parts)-1].End = end
	} else {
		n.Parts = append(n.Parts, Span{Start: start, End: end})
	}
	n.End = end
}

// Parse 解析日记原文，定位任务小节并建树。保留完整原文与字节区间；
// 重复标题、未闭合块与越界围栏返回错误并指出行号；未知复选状态等局部
// 问题记入 Issues，保留子树。
func Parse(raw []byte) (*Document, error) {
	doc := &Document{Raw: bytes.Clone(raw), Version: sha256.Sum256(raw)}
	if m := eolRe.Find(raw); m != nil {
		doc.EOL = string(m)
	} else {
		doc.EOL = "\n"
	}

	lines := splitLines(raw)
	ps := struct {
		stack []*stackEntry
	}{}
	rootOrdinals := map[string]int{}
	sectionStarted := false
	sectionEnded := false
	blankStart := -1
	nextID := 0

	closeTo := func(count int) {
		for len(ps.stack) > count {
			e := ps.stack[len(ps.stack)-1]
			ps.stack = ps.stack[:len(ps.stack)-1]
			if len(ps.stack) > 0 {
				ps.stack[len(ps.stack)-1].item.End = e.item.End
			}
		}
	}

	bs := &blockScanner{lines: lines}
	bs.sectionCol = func(column int) int {
		if !sectionStarted || sectionEnded {
			return -1
		}
		depth := depthForColumn(ps.stack, column)
		if depth == 0 {
			return 0
		}
		owner := ps.stack[depth-1]
		if column >= owner.contentColumn {
			return owner.contentColumn
		}
		return 0
	}

	for {
		blk, err, ok := bs.next()
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		text, ln := blk.ln.text, blk.ln
		indent, lineNum := ln.indent, ln.num
		start, end, firstEnd, column, opaque, list := blk.start, blk.end, blk.firstEnd, blk.column, blk.opaque, blk.list

		if !opaque && indent == "" && targetHeadingRe.MatchString(text) {
			if sectionStarted {
				return nil, boundaryError(lineNum, "Herdr Todos 标题重复")
			}
			sectionStarted = true
			doc.HasSection = true
			doc.Section = Span{Start: end, End: len(raw)}
			continue
		}
		if !sectionStarted || sectionEnded {
			continue
		}

		if text == "" {
			if blankStart < 0 {
				blankStart = start
			}
			continue
		}

		depth := depthForColumn(ps.stack, column)
		var owner *stackEntry
		if depth > 0 {
			owner = ps.stack[depth-1]
		}
		fitsOwner := owner != nil && column >= owner.contentColumn

		if !opaque && !fitsOwner && column < 4 && sectionEndRe.MatchString(text) {
			closeTo(0)
			doc.Section.End = start
			sectionEnded = true
			continue
		}

		separator := !opaque && thematicBreakRe.MatchString(text)
		bullet := !opaque && !separator && list != nil && len(list.marker) == 1
		if bullet && (owner == nil || fitsOwner) {
			closeTo(depth)
			marker, body, contentColumn := list.marker, list.body, list.contentColumn
			var kind Kind
			var state CheckState
			var title string
			bodyStart := start + len(indent) + len(marker) + len(list.space)
			titleStart := bodyStart
			var checkSpan Span
			if m := checkboxRe.FindStringSubmatch(body); m != nil {
				checkSpan = Span{Start: bodyStart + 1, End: bodyStart + 1 + len(m[1])}
				titleStart += len(body) - len(m[3])
				kind = KindTask
				switch m[1] {
				case "x", "X":
					state = CheckChecked
				case " ":
					state = CheckUnchecked
				default:
					state = CheckUnknown
					doc.Issues = append(doc.Issues, Issue{Line: lineNum, Reason: "不支持的复选状态"})
				}
				title = strings.TrimSpace(m[3])
			} else {
				kind = KindGroup
				title = strings.TrimSpace(body)
			}
			titleBytes := string(raw[titleStart : bodyStart+len(body)])
			titleStart += len(titleBytes) - len(strings.TrimLeftFunc(titleBytes, unicode.IsSpace))
			if title == "" {
				doc.Issues = append(doc.Issues, Issue{Line: lineNum, Reason: "列表项缺少名称"})
			}
			ordinals := rootOrdinals
			if owner != nil {
				ordinals = owner.ordinals
			}
			key := kind.String() + ":" + title
			ordinal := ordinals[key] + 1
			ordinals[key] = ordinal
			nextID++
			item := &Node{
				ID: nextID, Kind: kind, Title: title, State: state,
				Indent: indent, Marker: marker, Line: lineNum,
				Start: start, End: end, Ordinal: ordinal,
				TitleSpan: Span{Start: titleStart, End: titleStart + len(title)}, CheckSpan: checkSpan,
				Column: column, ContentColumn: contentColumn,
			}
			if owner != nil {
				item.Parent = owner.item.ID
			}
			if firstEnd < end {
				addPart(item, firstEnd, end)
			}
			if owner != nil {
				owner.item.Children = append(owner.item.Children, item)
			} else {
				doc.Roots = append(doc.Roots, item)
			}
			ps.stack = append(ps.stack, &stackEntry{item: item, column: column, contentColumn: contentColumn, ordinals: map[string]int{}})
		} else if fitsOwner {
			closeTo(depth)
			bs := blankStart
			if bs < 0 {
				bs = start
			}
			addPart(owner.item, bs, end)
		} else {
			standalone := opaque || separator || headingRe.MatchString(text) || orderedRe.MatchString(text)
			if owner != nil || (len(ps.stack) > 0 && !standalone && blankStart < 0) {
				var touched *Node
				closeCount := 0
				if owner != nil {
					touched = owner.item
					closeCount = depth
				} else {
					touched = ps.stack[len(ps.stack)-1].item
					closeCount = len(ps.stack)
				}
				closeTo(closeCount)
				touched.End = end
				reason := "无法确定续行归属"
				if owner != nil {
					reason = "列表缩进不明确"
				}
				doc.Issues = append(doc.Issues, Issue{Line: lineNum, Reason: reason})
			} else {
				closeTo(0)
			}
		}
		blankStart = -1
	}
	closeTo(0)

	return doc, nil
}
