package outline

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestProjectTrees(t *testing.T) {
	raw := "## Herdr Todos\n- [x] 混合\n  - 分组\n    - [ ] 待办\n    - [X] 已完成\n\n独立正文\n\n"
	for i := 1; i <= 17; i++ {
		raw += fmt.Sprintf("- [x] 完成 %d\n  - [X] 子项\n", i)
	}
	raw += "## 别节\n- [x] 保留\n"
	doc, err := Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	p := Project(doc)
	if len(p.Completed) != 18 || !reflect.DeepEqual(p.Main, []int{1, 2, 3}) || p.Progress[1] != (Progress{Done: 1, Total: 2}) {
		t.Fatalf("unexpected projection %+v", p)
	}
	if got := Targets(doc, []int{4, 2, 1, 3}, true); !reflect.DeepEqual(got, []int{1}) {
		t.Errorf("completion targets %v", got)
	}
	if got := Targets(doc, []int{2, 3, 4}, true); !reflect.DeepEqual(got, []int{3, 4}) {
		t.Errorf("group completion targets %v", got)
	}
	if p.Keys[3] == "" || p.Keys[3] == p.Keys[4] {
		t.Errorf("invalid keys %v", p.Keys)
	}
	next, err := Delete(doc, p.Completed)
	want := "## Herdr Todos\n- [x] 混合\n  - 分组\n    - [ ] 待办\n\n独立正文\n\n## 别节\n- [x] 保留\n"
	if err != nil || string(next) != want {
		t.Fatalf("clear: %q %v", next, err)
	}
	next, err = Delete(doc, []int{3, 2, 2})
	if err != nil || strings.Contains(string(next), "分组") || !strings.Contains(string(next), "独立正文") {
		t.Errorf("delete: %q %v", next, err)
	}
	if _, err := Delete(doc, []int{999}); err == nil {
		t.Fatal("unknown ID accepted")
	}
}
