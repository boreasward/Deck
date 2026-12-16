package outline

import (
	"strings"
	"testing"
)

// lineStart 返回第 n 行（1-based）在 raw 中的起始字节偏移。
func lineStart(raw string, n int) int {
	count := 1
	for i := 0; i < len(raw); i++ {
		if count == n {
			return i
		}
		if raw[i] == '\n' {
			count++
		}
	}
	return len(raw)
}

// TestParseJournal 验证 AC-3/AC-19/AC-21/AC-23：混合列表、双链、围栏、引用
// 及同名项范围正确，重复标题和不明缩进给出行号。
func TestParseJournal(t *testing.T) {
	t.Run("代码不是任务，二级标题结束本节", func(t *testing.T) {
		raw := "## Herdr Todos\r\n- 投资\r\n\t* [ ] 腾讯\r\n\t\t~~~\r\n\t\t## Herdr Todos\r\n\t\t- [x] 假任务\r\n\t\t~~~\r\n## 正文\r\n- [ ] 别动"
		doc, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		group := doc.Roots[0]
		if group.Kind != KindGroup || len(group.Children) != 1 || len(group.Children[0].Children) != 0 {
			t.Errorf("结构不符: %+v", group)
		}
		if rest := raw[doc.Section.End:]; rest != "## 正文\r\n- [ ] 别动" {
			t.Errorf("section.End 后内容 = %q", rest)
		}
		if len(doc.Issues) != 0 {
			t.Errorf("issues = %v", doc.Issues)
		}
		if doc.EOL != "\r\n" {
			t.Errorf("EOL = %q", doc.EOL)
		}
	})

	t.Run("YAML注释引用围栏的伪标题与伪任务均被跳过", func(t *testing.T) {
		raw := strings.Join([]string{
			"\ufeff---",
			"简介: |",
			"  ## Herdr Todos",
			"  - [x] YAML",
			"---",
			"<!--",
			"## Herdr Todos",
			"-->",
			"> ## Herdr Todos",
			"> ```",
			"````md",
			"## Herdr Todos",
			"```",
			"````",
			"## Herdr Todos  \t",
			"%%",
			"## 假边界",
			"- [ ] 注释",
			"%%",
			"> - [ ] 引用",
			"- [X] [[腾讯]] #投资",
			"### 三级标题",
			"+ [ ] 仍在本节",
			"# 下节",
			"- [ ] 保留",
		}, "\n")
		doc, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if want := strings.Index(raw, "\n%%") + 1; doc.Section.Start != want {
			t.Errorf("section.Start = %d, want %d", doc.Section.Start, want)
		}
		if rest := raw[doc.Section.End:]; rest != "# 下节\n- [ ] 保留" {
			t.Errorf("section.End 后内容 = %q", rest)
		}
		if len(doc.Roots) != 2 {
			t.Fatalf("roots = %d, want 2", len(doc.Roots))
		}
		if doc.Roots[0].Title != "[[腾讯]] #投资" || doc.Roots[0].State != CheckChecked {
			t.Errorf("roots[0] = %+v", doc.Roots[0])
		}
		if doc.Roots[1].Title != "仍在本节" || doc.Roots[1].State != CheckUnchecked {
			t.Errorf("roots[1] = %+v", doc.Roots[1])
		}
		if len(doc.Issues) != 0 {
			t.Errorf("issues = %v", doc.Issues)
		}
	})

	t.Run("重复标题报告行号", func(t *testing.T) {
		for _, tc := range []struct {
			raw  string
			line int
		}{
			{"## Herdr Todos\n## Herdr Todos", 2},
			{"## Herdr Todos\n## 正文\n## Herdr Todos \t", 3},
		} {
			_, err := Parse([]byte(tc.raw))
			if err == nil || !strings.Contains(err.Error(), "重复") {
				t.Fatalf("raw %q: err = %v, want 重复标题", tc.raw, err)
			}
			if !strings.Contains(err.Error(), "行") || !strings.Contains(err.Error(), itoa(tc.line)) {
				t.Errorf("err = %v, want 第 %d 行", err, tc.line)
			}
		}
	})

	t.Run("缺目标标题返回空文档", func(t *testing.T) {
		raw := "# Herdr Todos\n## Herdr Todos ##\n## Herdr Todos 说明\n> ## Herdr Todos"
		doc, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if doc.HasSection || len(doc.Roots) != 0 || len(doc.Issues) != 0 {
			t.Errorf("doc = %+v", doc)
		}
	})

	t.Run("未闭合块报告起始行", func(t *testing.T) {
		for _, tc := range []struct {
			raw  string
			line int
		}{
			{"---\n标题: 日记\n## Herdr Todos", 1},
			{"正文\n<!--\n## Herdr Todos", 2},
			{"正文\n%%\n## Herdr Todos", 2},
			{"## Herdr Todos\n- [ ] 任务\n  ```js\n  ~~~", 3},
			{"## Herdr Todos\n## 正文\n~~~~\n~~~", 3},
		} {
			_, err := Parse([]byte(tc.raw))
			if err == nil {
				t.Fatalf("raw %q: 未报错", tc.raw)
			}
			if !strings.Contains(err.Error(), itoa(tc.line)) {
				t.Errorf("raw %q: err = %v, want 第 %d 行", tc.raw, err, tc.line)
			}
		}
	})

	t.Run("Tab两格四格层级与标记保留", func(t *testing.T) {
		raw := strings.Join([]string{
			"## Herdr Todos",
			"- 两格",
			"  * [ ] 子项",
			"    + [[孙项]]",
			"* 四格",
			"    - [x] 子项",
			"        + 孙项",
			"+ Tab",
			"\t+ [X] 子项",
			"\t\t* 孙项",
		}, "\n")
		doc, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		type row struct {
			kind    Kind
			marker  string
			state   CheckState
			indent  string
		}
		got := []row{}
		for _, root := range doc.Roots {
			got = append(got, row{root.Kind, root.Marker, root.State, root.Indent})
			for _, c := range root.Children {
				got = append(got, row{c.Kind, c.Marker, c.State, c.Indent})
			}
		}
		want := []row{
			{KindGroup, "-", CheckNone, ""},
			{KindTask, "*", CheckUnchecked, "  "},
			{KindGroup, "*", CheckNone, ""},
			{KindTask, "-", CheckChecked, "    "},
			{KindGroup, "+", CheckNone, ""},
			{KindTask, "+", CheckChecked, "\t"},
		}
		if len(got) != len(want) {
			t.Fatalf("行数 = %d, want %d: %+v", len(got), len(want), got)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("行 %d = %+v, want %+v", i, got[i], want[i])
			}
		}
		// 孙项的缩进也保留。
		if doc.Roots[0].Children[0].Children[0].Indent != "    " {
			t.Errorf("两格孙项缩进 = %q", doc.Roots[0].Children[0].Children[0].Indent)
		}
	})

	t.Run("同名序号分别按同级和类型递增", func(t *testing.T) {
		doc, err := Parse([]byte("## Herdr Todos\n- 同名\n  - [ ] 同名\n* [ ] 同名 \n+ [X] 同名\n- 同名"))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		got := []int{}
		for _, r := range doc.Roots {
			got = append(got, r.Ordinal)
		}
		want := []int{1, 1, 2, 2}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("ordinal[%d] = %d, want %d", i, got[i], want[i])
			}
		}
		if doc.Roots[0].Children[0].Ordinal != 1 {
			t.Errorf("子项 ordinal = %d", doc.Roots[0].Children[0].Ordinal)
		}
	})

	t.Run("未知复选状态记录问题并保留子树", func(t *testing.T) {
		raw := "## Herdr Todos\n- [?] 核对\n  - [ ] 子项\n- [ ] 下一项"
		doc, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		unknown, next := doc.Roots[0], doc.Roots[1]
		if unknown.Kind != KindTask || unknown.State != CheckUnknown || unknown.Title != "核对" {
			t.Errorf("unknown = %+v", unknown)
		}
		if unknown.Children[0].Title != "子项" {
			t.Errorf("子项丢失")
		}
		if got := raw[unknown.Start:unknown.End]; got != "- [?] 核对\n  - [ ] 子项\n" {
			t.Errorf("unknown 范围 = %q", got)
		}
		if next.Title != "下一项" {
			t.Errorf("next = %+v", next)
		}
		if len(doc.Issues) != 1 || doc.Issues[0].Line != 2 {
			t.Errorf("issues = %+v", doc.Issues)
		}
	})

	t.Run("范围包含子树附属仅当前项", func(t *testing.T) {
		raw := "\ufeff## Herdr Todos\r\n- [ ] 研究😀\r\n  说明\r\n  [[文档]]\r\n" +
			"  - [x] 子项\r\n    子项说明\r\n  ```js\r\n    - [ ] 假任务\r\n  ```\r\n" +
			"\r\n独立正文\r\n\r\n- 结尾"
		doc, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		parent, tail := doc.Roots[0], doc.Roots[1]
		child := parent.Children[0]
		if doc.EOL != "\r\n" {
			t.Errorf("EOL = %q", doc.EOL)
		}
		if want := len("\ufeff## Herdr Todos\r\n"); doc.Section.Start != want {
			t.Errorf("section.Start = %d, want %d", doc.Section.Start, want)
		}
		if doc.Section.End != len(raw) {
			t.Errorf("section.End = %d, want %d", doc.Section.End, len(raw))
		}
		if parent.Line != 2 || child.Line != 5 || tail.Line != 13 {
			t.Errorf("行号 parent=%d child=%d tail=%d", parent.Line, child.Line, tail.Line)
		}
		if got := raw[parent.Start:parent.End]; got != "- [ ] 研究😀\r\n  说明\r\n  [[文档]]\r\n"+
			"  - [x] 子项\r\n    子项说明\r\n  ```js\r\n    - [ ] 假任务\r\n  ```\r\n" {
			t.Errorf("parent 范围 = %q", got)
		}
		if len(parent.Parts) != 2 ||
			raw[parent.Parts[0].Start:parent.Parts[0].End] != "  说明\r\n  [[文档]]\r\n" ||
			raw[parent.Parts[1].Start:parent.Parts[1].End] != "  ```js\r\n    - [ ] 假任务\r\n  ```\r\n" {
			t.Errorf("parent parts = %+v", parent.Parts)
		}
		if len(child.Parts) != 1 || raw[child.Parts[0].Start:child.Parts[0].End] != "    子项说明\r\n" {
			t.Errorf("child parts = %+v", child.Parts)
		}
		if got := raw[parent.End:tail.Start]; got != "\r\n独立正文\r\n\r\n" {
			t.Errorf("parent 与 tail 之间 = %q", got)
		}
		if got := raw[tail.Start:tail.End]; got != "- 结尾" {
			t.Errorf("tail 范围 = %q", got)
		}
		if len(doc.Issues) != 0 {
			t.Errorf("issues = %v", doc.Issues)
		}
	})

	t.Run("无法确定归属的续行报告行号", func(t *testing.T) {
		raw := "## Herdr Todos\n- [ ] 任务\n没有缩进\n- 下一项\n 一空格说明\n"
		doc, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if len(doc.Roots) != 2 || doc.Roots[0].Title != "任务" || doc.Roots[1].Title != "下一项" {
			t.Fatalf("roots = %+v", doc.Roots)
		}
		if len(doc.Roots[0].Parts) != 0 || len(doc.Roots[1].Parts) != 0 {
			t.Errorf("parts = %+v / %+v", doc.Roots[0].Parts, doc.Roots[1].Parts)
		}
		if len(doc.Issues) != 2 || doc.Issues[0].Line != 3 || doc.Issues[1].Line != 5 {
			t.Errorf("issues = %+v", doc.Issues)
		}
		if doc.Roots[0].End != strings.Index(raw, "- 下一项") {
			t.Errorf("任务子树 End = %d", doc.Roots[0].End)
		}
	})

	t.Run("歧义续行后的子项仍在受影响子树内", func(t *testing.T) {
		raw := "## Herdr Todos\n- [ ] 父项\n可能的续行\n  - [ ] 子项\n- [ ] 根项"
		doc, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if len(doc.Roots) != 2 || doc.Roots[0].Title != "父项" || doc.Roots[1].Title != "根项" {
			t.Fatalf("roots = %+v", doc.Roots)
		}
		parent := doc.Roots[0]
		if len(parent.Children) != 1 || parent.Children[0].Title != "子项" {
			t.Errorf("children = %+v", parent.Children)
		}
		if len(doc.Issues) != 1 || doc.Issues[0].Line != 3 {
			t.Errorf("issues = %+v", doc.Issues)
		}
		if len(parent.Parts) != 0 {
			t.Errorf("parts = %+v", parent.Parts)
		}
		if got := raw[parent.Start:parent.End]; got != "- [ ] 父项\n可能的续行\n  - [ ] 子项\n" {
			t.Errorf("parent 范围 = %q", got)
		}
	})

	t.Run("不满足列表缩进的子项报告问题", func(t *testing.T) {
		doc, err := Parse([]byte("## Herdr Todos\n- 父项\n - [ ] 缩进不足\n- [ ] 后续"))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if len(doc.Issues) != 1 || doc.Issues[0].Line != 3 {
			t.Errorf("issues = %+v", doc.Issues)
		}
		if doc.Roots[len(doc.Roots)-1].Title != "后续" {
			t.Errorf("roots = %+v", doc.Roots)
		}
	})

	t.Run("分隔线和独立缩进代码在任务范围之外", func(t *testing.T) {
		raw := "## Herdr Todos\n    - [ ] 代码\n    ## 假边界\n\n- [ ] 任务\n\n* * *\n  ## 正文\n- [ ] 节外"
		doc, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if len(doc.Roots) != 1 || doc.Roots[0].Title != "任务" {
			t.Fatalf("roots = %+v", doc.Roots)
		}
		if got := raw[doc.Roots[0].Start:doc.Roots[0].End]; got != "- [ ] 任务\n" {
			t.Errorf("任务范围 = %q", got)
		}
		if got := raw[doc.Section.End:]; got != "  ## 正文\n- [ ] 节外" {
			t.Errorf("section.End 后 = %q", got)
		}
	})

	t.Run("缩进代码里的注释和围栏标记不打开新块", func(t *testing.T) {
		raw := "## Herdr Todos\n    <!--\n    ```\n    - [x] 代码\n\n- [ ] 真实任务"
		doc, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if len(doc.Roots) != 1 || doc.Roots[0].Title != "真实任务" {
			t.Errorf("roots = %+v", doc.Roots)
		}
		if len(doc.Issues) != 0 {
			t.Errorf("issues = %v", doc.Issues)
		}
	})

	t.Run("列表标记同行开启的围栏隐藏示例任务", func(t *testing.T) {
		raw := "## Herdr Todos\n- ```text\n  - [x] 假任务\n  ```\n- [ ] 真实任务"
		doc, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if len(doc.Roots) != 1 || doc.Roots[0].Title != "真实任务" {
			t.Errorf("roots = %+v", doc.Roots)
		}
	})

	t.Run("列表标记后五格的缩进代码不产生任务", func(t *testing.T) {
		raw := "## Herdr Todos\n-     [x] 假任务\n- [ ] 真实任务"
		doc, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if len(doc.Roots) != 1 || doc.Roots[0].Title != "真实任务" {
			t.Errorf("roots = %+v", doc.Roots)
		}
		if len(doc.Issues) != 0 {
			t.Errorf("issues = %v", doc.Issues)
		}
	})

	t.Run("目标标题前的列表围栏允许开闭缩进不同", func(t *testing.T) {
		raw := "- 普通列表\n    ```text\n    ## Herdr Todos\n  ```\n## Herdr Todos\n- [ ] 真实任务"
		doc, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if got := raw[doc.Section.Start:doc.Section.End]; got != "- [ ] 真实任务" {
			t.Errorf("section = %q", got)
		}
		if len(doc.Roots) != 1 || doc.Roots[0].Title != "真实任务" {
			t.Errorf("roots = %+v", doc.Roots)
		}
	})

	t.Run("非1起始的有序行不打断段落", func(t *testing.T) {
		raw := "正文\n2. 续文\n   ~~~\n## Herdr Todos\n~~~\n## Herdr Todos\n- [ ] 真任务"
		doc, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if got := raw[doc.Section.Start:doc.Section.End]; got != "- [ ] 真任务" {
			t.Errorf("section = %q", got)
		}
		if len(doc.Roots) != 1 || doc.Roots[0].Title != "真任务" {
			t.Errorf("roots = %+v", doc.Roots)
		}
	})

	t.Run("归属于任务的围栏跨出容器时报告行号", func(t *testing.T) {
		raw := "## Herdr Todos\n- [ ] 父项\n  ```\n## 可能是节外\n  ```"
		_, err := Parse([]byte(raw))
		if err == nil || !strings.Contains(err.Error(), "4") {
			t.Errorf("err = %v, want 第 4 行", err)
		}
	})

	t.Run("有明确缩进归属的二级标题是列表续行", func(t *testing.T) {
		raw := "## Herdr Todos\n- 父项\n  ## 列表说明\n  - [ ] 子项\n## 后续"
		doc, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		parent := doc.Roots[0]
		if rest := raw[doc.Section.End:]; rest != "## 后续" {
			t.Errorf("section.End 后 = %q", rest)
		}
		if len(parent.Children) != 1 || parent.Children[0].Title != "子项" {
			t.Errorf("children = %+v", parent.Children)
		}
		if len(parent.Parts) != 1 || raw[parent.Parts[0].Start:parent.Parts[0].End] != "  ## 列表说明\n" {
			t.Errorf("parts = %+v", parent.Parts)
		}
	})

	t.Run("双链内联代码与跨行注释", func(t *testing.T) {
		raw := "## Herdr Todos\n- [[主题]] `<!--`\n- [ ] 任务 <!--\n- [x] 假任务\n-->\n- [ ] 后续"
		doc, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if len(doc.Roots) != 3 {
			t.Fatalf("roots = %d: %+v", len(doc.Roots), doc.Roots)
		}
		if doc.Roots[0].Kind != KindGroup || doc.Roots[0].Title != "[[主题]] `<!--`" {
			t.Errorf("roots[0] = %+v", doc.Roots[0])
		}
		if doc.Roots[1].Kind != KindTask || doc.Roots[1].Title != "任务 <!--" {
			t.Errorf("roots[1] = %+v", doc.Roots[1])
		}
		if len(doc.Roots[1].Parts) != 1 ||
			raw[doc.Roots[1].Parts[0].Start:doc.Roots[1].Parts[0].End] != "- [x] 假任务\n-->\n" {
			t.Errorf("roots[1] parts = %+v", doc.Roots[1].Parts)
		}
		if doc.Roots[2].Title != "后续" {
			t.Errorf("roots[2] = %+v", doc.Roots[2])
		}
	})

	t.Run("编号与父编号按文档序分配", func(t *testing.T) {
		doc, err := Parse([]byte("## Herdr Todos\n- 甲\n  - [ ] 乙\n- [ ] 丙"))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		// 甲=1, 乙=2, 丙=3。
		if doc.Roots[0].ID != 1 || doc.Roots[0].Children[0].ID != 2 || doc.Roots[1].ID != 3 {
			t.Errorf("IDs = %d/%d/%d", doc.Roots[0].ID, doc.Roots[0].Children[0].ID, doc.Roots[1].ID)
		}
		if doc.Roots[0].Children[0].Parent != 1 || doc.Roots[1].Parent != 0 {
			t.Errorf("parent = %d/%d", doc.Roots[0].Children[0].Parent, doc.Roots[1].Parent)
		}
		if doc.Node(2) != doc.Roots[0].Children[0] {
			t.Errorf("Node(2) 不符")
		}
	})
}

// itoa 测试辅助。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
