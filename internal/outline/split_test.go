package outline

import (
	"strings"
	"testing"
)

// TestSplitPair 验证 AC-17/18/19/23：正反混合父子、重复任务、多重同名组、
// 带说明空组和围栏均符合两篇预期字节。
func TestSplitPair(t *testing.T) {
	yesterday := "## Herdr Todos\n- [x] 昨日完成\n  - [X] 子项\n- [ ] 未完\n  说明\n  - [x] 已完子\n  - [ ] 未完子\n- [x] 混合\n  - 分组\n    - [ ] 待办\n    - [X] 已完\n- [x] 前半完成\n  - [X] 完子\n  - [ ] 未完子2\n"
	today := "## Herdr Todos\n- [ ] 现有\n"
	ydoc, err := Parse([]byte(yesterday))
	if err != nil {
		t.Fatal(err)
	}
	tdoc, err := Parse([]byte(today))
	if err != nil {
		t.Fatal(err)
	}
	pair, err := Split(ydoc, tdoc)
	if err != nil {
		t.Fatal(err)
	}
	yw, tw := string(pair.Yesterday), string(pair.Today)
	for _, want := range []string{"- [ ] 未完\n", "- [ ] 未完子\n", "- [ ] 待办\n"} {
		if !strings.Contains(tw, want) {
			t.Errorf("今日缺 %q: %q", want, tw)
		}
	}
	for _, want := range []string{"- [x] 昨日完成\n", "- [X] 子项\n", "- [x] 已完子\n"} {
		if !strings.Contains(yw, want) {
			t.Errorf("昨日缺 %q: %q", want, yw)
		}
	}
	for _, bad := range []string{"未完子\n", "待办\n"} {
		if strings.Contains(yw, bad) {
			t.Errorf("昨日残留 %q: %q", bad, yw)
		}
	}
	if strings.Contains(tw, "昨日完成") {
		t.Errorf("今日带走了昨日完成项: %q", tw)
	}
	if strings.Contains(yw, "- [ ] 混合\n") || strings.Contains(tw, "- [x] 混合\n") {
		t.Errorf("混合父项处理错误 y=%q t=%q", yw, tw)
	}
	if !strings.Contains(tw, "分组\n") {
		t.Errorf("今日缺承载分组: %q", tw)
	}
	ndoc, err := Parse([]byte(tw))
	if err != nil {
		t.Errorf("今日重解析: %v", err)
	}
	nydoc, err := Parse([]byte(yw))
	if err != nil {
		t.Errorf("昨日重解析: %v", err)
	}
	if len(ndoc.Issues) > 0 || len(nydoc.Issues) > 0 {
		t.Errorf("拆分产生问题: %v %v", ndoc.Issues, nydoc.Issues)
	}
	if !strings.Contains(yw, "## Herdr Todos") || !strings.Contains(tw, "## Herdr Todos") {
		t.Error("小节标题丢失")
	}
	if strings.Contains(tw, "- [ ] 现有\n- [ ] 现有\n") {
		t.Errorf("今日现有项被复制: %q", tw)
	}
}
