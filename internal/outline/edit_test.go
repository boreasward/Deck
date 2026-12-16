package outline

import (
	"crypto/sha256"
	"strings"
	"testing"
)

// applyEdit 便捷函数：解析后执行操作，返回新原文。
func applyEdit(t *testing.T, raw string, op testOp) string {
	t.Helper()
	doc, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse(%q): %v", raw, err)
	}
	next, err := Edit(doc, op.forDoc(doc))
	if err != nil {
		t.Fatalf("Edit(%+v): %v", op, err)
	}
	return string(next)
}

// mustEditErr 断言操作报错且错误含 want 子串。
func mustEditErr(t *testing.T, raw string, op testOp, want string) {
	t.Helper()
	doc, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse(%q): %v", raw, err)
	}
	_, err = Edit(doc, op.forDoc(doc))
	if err == nil {
		t.Fatalf("Edit(%+v) 未报错, want 含 %q", op, want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v, want 含 %q", err, want)
	}
}

// TestEditSpans 验证 AC-4/5/6/8/21/23：混合换行下仅目标字节改变，
// 跨分组取消向上恢复，勾最后子项不自动勾父。
func TestEditSpans(t *testing.T) {
	t.Run("根层新增沿用最后一项格式插在正文之前", func(t *testing.T) {
		prefix := "# 日记\r\n\r\n## Herdr Todos \r\n- 分组\r\n+  [X] 现有\r\n"
		suffix := "\r\n独立正文\r\n\r\n## 后一节\r\n- [ ] 节外"
		got := applyEdit(t, prefix+suffix, testOp{Type: OpAdd, Kind: KindTask, Title: "新增"})
		if got != prefix+"+  [ ] 新增\r\n"+suffix {
			t.Errorf("got = %q", got)
		}
	})

	t.Run("空节可追加分组并保持末尾无换行", func(t *testing.T) {
		got := applyEdit(t, "## Herdr Todos", testOp{Type: OpAdd, Kind: KindGroup, Title: "工作"})
		if got != "## Herdr Todos\n- 工作" {
			t.Errorf("got = %q", got)
		}
	})

	t.Run("文件最后一项无换行时新增行保留末尾习惯", func(t *testing.T) {
		got := applyEdit(t, "## Herdr Todos\r\n* [x] 已有", testOp{Type: OpAdd, Kind: KindTask, Title: "新项"})
		if got != "## Herdr Todos\r\n* [x] 已有\r\n* [ ] 新项" {
			t.Errorf("got = %q", got)
		}
	})

	t.Run("空节已有独立正文时新增根项与正文独立", func(t *testing.T) {
		got := applyEdit(t, "## Herdr Todos\n独立正文\n## 后一节\n",
			testOp{Type: OpAdd, Kind: KindTask, Title: "首项"})
		if got != "## Herdr Todos\n- [ ] 首项\n\n独立正文\n## 后一节\n" {
			t.Errorf("got = %q", got)
		}
	})

	t.Run("向已有子树追加沿用同级缩进并保留附属块", func(t *testing.T) {
		prefix := "## Herdr Todos\n- [X] 父\n\t* 分组\n\t\t+ [x] 子任务\n\t\t说明\n"
		suffix := "\n独立正文\n- [ ] 下一项"
		got := applyEdit(t, prefix+suffix, testOp{Type: OpAdd, Line: 3, Kind: KindTask, Title: " 新子项 "})
		want := strings.Replace(prefix, "[X]", "[ ]", 1) + "\t\t+ [ ] 新子项\n" + suffix
		if got != want {
			t.Errorf("got = %q, want %q", got, want)
		}
	})

	t.Run("新增首个子任务用两空格缩进并恢复已完成父项", func(t *testing.T) {
		got := applyEdit(t, "## Herdr Todos\n+ [x] 父\n  附属说明\n\n## 后文\n",
			testOp{Type: OpAdd, Line: 2, Kind: KindTask, Title: "子项"})
		if got != "## Herdr Todos\n+ [ ] 父\n  附属说明\n  - [ ] 子项\n\n## 后文\n" {
			t.Errorf("got = %q", got)
		}
	})

	t.Run("父项标记后的额外空白决定子项起始列", func(t *testing.T) {
		got := applyEdit(t, "## Herdr Todos\n-  父项\n",
			testOp{Type: OpAdd, Line: 2, Kind: KindTask, Title: "子项"})
		if got != "## Herdr Todos\n-  父项\n   - [ ] 子项\n" {
			t.Errorf("got = %q", got)
		}
	})

	t.Run("新增普通子分组保留父项已完成状态", func(t *testing.T) {
		got := applyEdit(t, "## Herdr Todos\n- [x] 父\n",
			testOp{Type: OpAdd, Line: 2, Kind: KindGroup, Title: "分组"})
		if got != "## Herdr Todos\n- [x] 父\n  - 分组\n" {
			t.Errorf("got = %q", got)
		}
	})

	t.Run("改名保留双链标签与两侧原文", func(t *testing.T) {
		prefix := "# 前文\r\n## Herdr Todos\r\n- [ ] [[腾讯]] #投资\r\n\t+\t[X]  "
		suffix := " \t\r\n\t\t子项说明\r\n\r\n## 后文\r\n尾部"
		got := applyEdit(t, prefix+"[[腾讯]] #投资"+suffix,
			testOp{Type: OpRename, Line: 4, Title: " [[腾讯|0700]] #投资 过一遍 记要点 "})
		if got != prefix+"[[腾讯|0700]] #投资 过一遍 记要点"+suffix {
			t.Errorf("got = %q", got)
		}
	})

	t.Run("重命名普通分组保留类型与子项", func(t *testing.T) {
		got := applyEdit(t, "## Herdr Todos\n* [[旧名]]\n  - [ ] 子项\n",
			testOp{Type: OpRename, Line: 2, Title: "[[新名]] #分组"})
		if got != "## Herdr Todos\n* [[新名]] #分组\n  - [ ] 子项\n" {
			t.Errorf("got = %q", got)
		}
	})

	t.Run("拒绝空标题", func(t *testing.T) {
		raw := "## Herdr Todos\n- [ ] 有效项\n## 后节\n- [x] 其他"
		mustEditErr(t, raw, testOp{Type: OpAdd, Kind: KindTask, Title: " \r\n\t"}, "名称")
		mustEditErr(t, raw, testOp{Type: OpRename, Line: 2, Title: "\n "}, "名称")
	})

	t.Run("拒绝会被解析成任务或破坏列表行的分组名", func(t *testing.T) {
		raw := "## Herdr Todos\n- 分组\n"
		mustEditErr(t, raw, testOp{Type: OpAdd, Kind: KindGroup, Title: "[ ] 误作任务"}, "")
		mustEditErr(t, raw, testOp{Type: OpRename, Line: 2, Title: "[?] 误作任务"}, "")
		mustEditErr(t, raw, testOp{Type: OpRename, Line: 2, Title: "- -"}, "")
		mustEditErr(t, raw, testOp{Type: OpAdd, Kind: KindGroup, Title: "```text"}, "")
	})

	t.Run("拒绝解除多行注释的改名", func(t *testing.T) {
		raw := "## Herdr Todos\n- [ ] 原名 <!--\n- [ ] 注释示例\n-->\n- 分组"
		mustEditErr(t, raw, testOp{Type: OpRename, Line: 2, Title: "新名"}, "")
	})

	t.Run("取消子项穿过普通分组只改复选字符", func(t *testing.T) {
		s := "## Herdr Todos\r\n- [x] 父\r\n  - 投资\r\n    + [X] [[腾讯]]\r\n## 保留"
		got := applyEdit(t, s, testOp{Type: OpToggle, Line: 4})
		if got != strings.Replace(strings.Replace(s, "[x]", "[ ]", 1), "[X]", "[ ]", 1) {
			t.Errorf("toggle 子项 got = %q", got)
		}
		got = applyEdit(t, s, testOp{Type: OpToggle, Line: 2})
		if got != strings.Replace(strings.Replace(s, "[x]", "[ ]", 1), "[X]", "[ ]", 1) {
			t.Errorf("toggle 父项 got = %q", got)
		}
	})

	t.Run("勾父任务穿过分组保留已完成项", func(t *testing.T) {
		raw := "## Herdr Todos\n- [ ] 父\n  * 分组\n    + [ ] 孙\n    + [X] 已完成\n    > - [ ] 引用\n- [ ] 下一个根项"
		got := applyEdit(t, raw, testOp{Type: OpToggle, Line: 2})
		want := "## Herdr Todos\n- [x] 父\n  * 分组\n    + [x] 孙\n    + [X] 已完成\n    > - [ ] 引用\n- [ ] 下一个根项"
		if got != want {
			t.Errorf("got = %q, want %q", got, want)
		}
	})

	t.Run("取消任务同步后代和各级任务祖先", func(t *testing.T) {
		raw := "## Herdr Todos\n- [X] 祖父\n  - [x] 父\n    - [x] 目标\n      - [x] 后代\n    - [x] 同级"
		got := applyEdit(t, raw, testOp{Type: OpToggle, Line: 4})
		want := "## Herdr Todos\n- [ ] 祖父\n  - [ ] 父\n    - [ ] 目标\n      - [ ] 后代\n    - [x] 同级"
		if got != want {
			t.Errorf("got = %q, want %q", got, want)
		}
	})

	t.Run("勾最后子任务父任务保留未完成", func(t *testing.T) {
		raw := "## Herdr Todos\n- [ ] 父\n  * [X] 已勾\n  + [ ] 最后"
		got := applyEdit(t, raw, testOp{Type: OpToggle, Line: 4})
		if got != "## Herdr Todos\n- [ ] 父\n  * [X] 已勾\n  + [x] 最后" {
			t.Errorf("got = %q", got)
		}
	})

	t.Run("普通分组无复选框", func(t *testing.T) {
		mustEditErr(t, "## Herdr Todos\n- 分组\n", testOp{Type: OpToggle, Line: 2}, "第 2 行")
	})

	t.Run("特殊状态封锁受影响子树全篇只读", func(t *testing.T) {
		raw := "## Herdr Todos\n- [ ] 上层\n  - [?] 特殊\n    - [ ] 子项\n- [ ] 独立"
		for _, op := range []testOp{
			{Type: OpToggle, Line: 2},
			{Type: OpToggle, Line: 3},
			{Type: OpRename, Line: 4, Title: "新名"},
			{Type: OpAdd, Line: 3, Kind: KindTask, Title: "新项"},
		} {
			mustEditErr(t, raw, op, "复选")
		}
		mustEditErr(t, raw, testOp{Type: OpToggle, Line: 5}, "复选")
	})

	t.Run("歧义续行所属的子树拒绝新增与改名", func(t *testing.T) {
		raw := "## Herdr Todos\n- [ ] 父\n可能的续行\n  - [ ] 子项\n- [ ] 独立"
		mustEditErr(t, raw, testOp{Type: OpAdd, Line: 2, Kind: KindTask, Title: "新项"}, "归属")
		mustEditErr(t, raw, testOp{Type: OpRename, Line: 4, Title: "新名"}, "归属")
	})

	t.Run("混合换行下仅目标字节改变", func(t *testing.T) {
		raw := "## Herdr Todos\r\n- [ ] 甲\r\n* 乙\n  + [ ] 丙\n## 后节\n- [x] 节外"
		got := applyEdit(t, raw, testOp{Type: OpToggle, Line: 4})
		want := "## Herdr Todos\r\n- [ ] 甲\r\n* 乙\n  + [x] 丙\n## 后节\n- [x] 节外"
		if got != want {
			t.Errorf("got = %q, want %q", got, want)
		}
	})

	t.Run("setDone 目标态恒定", func(t *testing.T) {
		raw := "## Herdr Todos\n- [x] 父\n  - [ ] 子\n  - [x] 完成子\n"
		got := applyEdit(t, raw, testOp{Type: OpSetDone, Line: 2, Done: boolPtr(true)})
		if got != "## Herdr Todos\n- [x] 父\n  - [x] 子\n  - [x] 完成子\n" {
			t.Errorf("setDone true got = %q", got)
		}
		got = applyEdit(t, raw, testOp{Type: OpToggle, Line: 2})
		if got != "## Herdr Todos\n- [ ] 父\n  - [ ] 子\n  - [ ] 完成子\n" {
			t.Errorf("toggle got = %q", got)
		}
	})

	t.Run("setDone false 与 toggle 取消分支相同", func(t *testing.T) {
		raw := "## Herdr Todos\r\n- [X] 祖父\r\n  - [x] 父\r\n    - [x] 目标\r\n      - [x] 后代\r\n    - [x] 同级\r\n"
		a := applyEdit(t, raw, testOp{Type: OpSetDone, Line: 4, Done: boolPtr(false)})
		b := applyEdit(t, raw, testOp{Type: OpToggle, Line: 4})
		if a != b {
			t.Errorf("setDone false 与 toggle 不一致")
		}
	})

	t.Run("setDone true 不重开祖先", func(t *testing.T) {
		raw := "## Herdr Todos\n- [x] 祖父\n  - [ ] 父\n    - [ ] 目标\n"
		got := applyEdit(t, raw, testOp{Type: OpSetDone, Line: 4, Done: boolPtr(true)})
		if got != "## Herdr Todos\n- [x] 祖父\n  - [ ] 父\n    - [x] 目标\n" {
			t.Errorf("got = %q", got)
		}
	})

	t.Run("setDone 非法与分组行报错", func(t *testing.T) {
		mustEditErr(t, "## Herdr Todos\n- 分组\n- [ ] 甲\n", testOp{Type: OpSetDone, Line: 2, Done: boolPtr(true)}, "第 2 行")
		mustEditErr(t, "## Herdr Todos\n- [ ] 甲\n", testOp{Type: OpSetDone, Line: 9, Done: boolPtr(true)}, "对应列表项")
		mustEditErr(t, "## Herdr Todos\n- [ ] 甲\n", testOp{Type: OpSetDone, Line: 2, Done: nil}, "完成态")
	})

	t.Run("行号越界与小节缺失", func(t *testing.T) {
		mustEditErr(t, "## Herdr Todos\n- [ ] 甲\n- [ ] 乙\n## 后节\n- [x] 其他", testOp{Type: OpToggle, Line: 4}, "对应列表项")
		mustEditErr(t, "## 其他", testOp{Type: OpAdd, Kind: KindTask, Title: "名称"}, "Herdr Todos")
		mustEditErr(t, "## Herdr Todos\n- [ ] 甲\n", testOp{Type: OpAdd, Line: 9, Kind: KindTask, Title: "x"}, "对应列表项")
		mustEditErr(t, "## Herdr Todos\n- 甲\n", testOp{Type: OpAdd, Kind: Kind(9), Title: "x"}, "类型")
	})

	t.Run("改名后重解析核对范围不变", func(t *testing.T) {
		raw := "## Herdr Todos\n- [ ] 甲\n  说明\n- [ ] 乙\n"
		got := applyEdit(t, raw, testOp{Type: OpRename, Line: 2, Title: "甲乙丙"})
		if got != "## Herdr Todos\n- [ ] 甲乙丙\n  说明\n- [ ] 乙\n" {
			t.Errorf("got = %q", got)
		}
	})
}

func boolPtr(b bool) *bool { return &b }

// Test fixtures use physical lines for readability and submit snapshot-bound IDs.
type testOp struct {
	Type  Action
	Line  int
	Kind  Kind
	Title string
	Done  *bool
}

func (op testOp) forDoc(doc *Document) Op {
	id := 0
	if op.Line != 0 {
		id = -1
		for i := 1; doc.Node(i) != nil; i++ {
			if doc.Node(i).Line == op.Line {
				id = i
				break
			}
		}
	}
	return Op{Type: op.Type, ID: id, Kind: op.Kind, Title: op.Title, Done: op.Done, Version: sha256.Sum256(doc.Raw)}
}
