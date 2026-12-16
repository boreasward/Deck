package view

import (
	"path/filepath"
	"testing"

	"deck/internal/settings"
)

// TestRuntimeEditorForm 验证 AC-27/29 的表单层：新增、改名、编辑字段、
// 默认模型校验、启停联动与删除。
func TestRuntimeEditorForm(t *testing.T) {
	dir := t.TempDir()
	store, _ := settings.Open(dir)
	sh := NewShell(store.Get())
	sh.AttachStore(store)
	t.Cleanup(sh.Close)

	// 新增：空标识拒绝，非法路径拒绝，合法保存。
	if err := sh.AddRuntime("", "/x/y"); err == nil {
		t.Error("空标识被接受")
	}
	if err := sh.AddRuntime("alpha", "relative/path"); err == nil {
		t.Error("相对路径被接受")
	}
	if err := sh.AddRuntime("alpha", "/x/alpha"); err != nil {
		t.Fatalf("新增 alpha: %v", err)
	}
	if err := sh.AddRuntime("alpha", "/x/dup"); err == nil {
		t.Error("重复标识被接受")
	}
	if err := sh.AddRuntime("beta", "/x/beta"); err != nil {
		t.Fatalf("新增 beta: %v", err)
	}
	cfg := store.Get()
	if len(cfg.Runtimes) != 2 || cfg.Runtimes[0].ID != "alpha" || cfg.Runtimes[1].ID != "beta" {
		t.Fatalf("保存的运行时 %+v", cfg.Runtimes)
	}

	// 改名：beta → gamma，默认引用同步。
	sh.SetDefault("beta")
	if err := sh.RenameRuntimeWith("beta", "gamma"); err != nil {
		t.Fatalf("改名: %v", err)
	}
	cfg = store.Get()
	if cfg.Default != "gamma" {
		t.Errorf("默认引用 = %q, want gamma", cfg.Default)
	}
	if err := sh.RenameRuntimeWith("gamma", "alpha"); err == nil {
		t.Error("冲突标识被接受")
	}

	// 编辑表单：打开回填，保存模型列表与默认模型。
	sh.openRuntimeEditor("alpha")
	f := sh.runtimeEditorForm()
	if f == nil || !sh.runtimeEditorVisible() {
		t.Fatal("编辑表单未打开")
	}
	if f.path.Get() != "/x/alpha" {
		t.Errorf("表单路径 = %q", f.path.Get())
	}
	f.models.Set("m1\nm2")
	f.defaultModel.Set("m2")
	f.args.Set("--flag value")
	sh.SaveRuntimeEditor()
	rt := store.Get().Runtimes[0]
	if rt.ID != "alpha" || rt.DefaultModel != "m2" || len(rt.Models) != 2 || len(rt.Args) != 2 {
		t.Errorf("保存的字段 %+v", rt)
	}
	if sh.runtimeEditorVisible() {
		t.Error("保存后表单未关闭")
	}

	// 默认模型不在候选列表：拒绝且保留原值。
	sh.openRuntimeEditor("alpha")
	f = sh.runtimeEditorForm()
	f.defaultModel.Set("m9")
	sh.SaveRuntimeEditor()
	if got := store.Get().Runtimes[0].DefaultModel; got != "m2" {
		t.Errorf("非法默认模型被保存: %q", got)
	}

	// 启停：停用默认项后默认为空。
	sh.SetEnabled("gamma", false)
	if got := store.Get().Default; got != "" {
		t.Errorf("停用默认项后默认 = %q", got)
	}

	// 删除。
	sh.RemoveRuntime("gamma")
	for _, r := range store.Get().Runtimes {
		if r.ID == "gamma" {
			t.Error("删除后仍存在")
		}
	}
}

// TestRuntimePanelSwitch 验证启停开关信号与配置双向同步。
func TestRuntimePanelSwitch(t *testing.T) {
	dir := t.TempDir()
	store, _ := settings.Open(dir)
	cfg := store.Get()
	cfg.Runtimes = []settings.Runtime{{ID: "ok", Executable: "/x/ok", Enabled: true}}
	if err := store.Replace(cfg); err != nil {
		t.Fatal(err)
	}
	sh := NewShell(store.Get())
	sh.AttachStore(store)
	t.Cleanup(sh.Close)

	sh.runtimes.mu.Lock()
	rv := sh.runtimes.views["ok"]
	sh.runtimes.mu.Unlock()
	if rv == nil {
		t.Fatal("视图缺失")
	}
	rv.enabled.Set(false)
	if store.Get().Runtimes[0].Enabled {
		t.Error("开关翻转未写回配置")
	}
	rv.enabled.Set(true)
	if !store.Get().Runtimes[0].Enabled {
		t.Error("重新启用未写回配置")
	}
	_ = filepath.Join
}
