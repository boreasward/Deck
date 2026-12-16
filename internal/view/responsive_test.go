package view

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestResponsiveNoWarnings 验证 MyGo 响应式诊断干净（QA-3 观察项）：
// 挂载三页、录入任务、定时刷新、翻页往返后，
//   - OwnedWrites 为空：组件体、memo 或 effect 运行期间不写信号（写在
//     handler 或 Watch 的 apply 中）；
//   - Untracked 为空：组件体中不出现只读一次、永不更新的信号读取。
func TestResponsiveNoWarnings(t *testing.T) {
	sh, _ := newShellWithToday(t)
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()

	// 初始挂载（Today 页：装载、tick 注册、渲染）。
	tt.Frame()
	// 越过 1 秒 tick：定时刷新走 timer 回调路径。
	tt.Advance(1100 * time.Millisecond)
	tt.Frame()

	// Today 页录入一条任务（handler 路径提交）。
	if err := tt.Focus("新增条目"); err != nil {
		t.Fatal(err)
	}
	tt.Type("甲")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	// 翻到设置页与 Agents 页再返回 Today（面板重建、Watch 重新建立）。
	sh.Page.Set(PageSettings)
	tt.Frame()
	sh.Page.Set(PageAgents)
	tt.Frame()
	sh.Page.Set(PageToday)
	tt.Frame()

	if owned := tt.OwnedWrites(); len(owned) != 0 {
		t.Fatalf("组件体运行期间写信号: %v", owned)
	}
	if untracked := tt.Untracked(); len(untracked) != 0 {
		t.Fatalf("组件体中无绑定读信号: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) != 0 {
		t.Fatalf("首跑未读任何信号的 Watch/Effect: %v", static)
	}
}
