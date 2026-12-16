package view

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"deck/internal/outline"
	"deck/internal/settings"
	"deck/internal/workspace"
)

// outlineAdd 是测试里构造新增操作的简写。
func outlineAdd(title string) outline.Op {
	return outline.Op{Type: outline.OpAdd, Kind: outline.KindTask, Title: title}
}

// waitText 轮询等待面板出现指定文本（后台探针完成后回填）。
// drain 非空时同时执行排队的回填（无窗口上下文的测试环境）。
func waitText(t *testing.T, tt *ui.Tester, want string, drain ...func()) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, d := range drain {
			d()
		}
		tt.Frame()
		if tt.HasText(want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待 %q 超时，面板 %q", want, tt.Texts())
}

// TestSettingsPaths 验证 AC-31/32/33/35 的设置页入口：hc 测试连接显示
// 成功或失败原因，笔记库校验、授权开关与切库隔离，路径保存并回读。
func TestSettingsPaths(t *testing.T) {
	dir := t.TempDir()
	store, err := settings.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	sh := NewShell(store.Get())
	sh.AttachStore(store)

	s := workspace.NewSession()
	sh.AttachSession(s)
	t.Cleanup(sh.Close)

	// 无窗口上下文：面板构建走 Tester。
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	sh.Page.Set(PageSettings)
	tt.Frame()

	vault := testVault(t)
	hc := filepath.Join(t.TempDir(), "hc.sh")
	if err := os.WriteFile(hc, []byte("#!/bin/sh\nprintf '{\"terminals\":[],\"machines\":[]}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// hc 路径：输入并测试连接；成功显示已连接零 Agent。
	sh.hcInput.Set(hc)
	tt.Frame()
	if err := tt.Click("测试连接"); err != nil {
		t.Fatalf("点击测试连接: %v", err)
	}
	waitText(t, tt, "已连接，0 个 Agent")
	if store.Get().HCPath != hc {
		t.Errorf("hc 路径未保存: %q", store.Get().HCPath)
	}

	// 无效路径：显示失败原因，不覆盖已保存路径。
	sh.hcInput.Set(filepath.Join(dir, "missing-hc"))
	tt.Frame()
	if err := tt.Click("测试连接"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "hc 路径无效")
	if store.Get().HCPath != hc {
		t.Errorf("失败后路径被覆盖: %q", store.Get().HCPath)
	}

	// 笔记库：输入路径并应用，校验通过后保存。
	sh.vaultInput.Set(vault)
	tt.Frame()
	if err := tt.Click("应用笔记库"); err != nil {
		t.Fatalf("点击应用笔记库: %v", err)
	}
	tt.Frame()
	if store.Get().Vault != vault {
		t.Errorf("笔记库未保存: %q", store.Get().Vault)
	}
	if !tt.HasText("校验通过") {
		t.Errorf("缺校验通过 %q", tt.Texts())
	}

	// 非法库：显示具体原因，不改设置。
	bad := t.TempDir()
	sh.vaultInput.Set(bad)
	tt.Frame()
	if err := tt.Click("应用笔记库"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("日记配置") && !tt.HasText("校验失败") {
		t.Errorf("非法库未指出问题 %q", tt.Texts())
	}
	if store.Get().Vault != vault {
		t.Errorf("非法库被保存: %q", store.Get().Vault)
	}

	// 授权开关：开 → Session 授权，关 → 撤销。
	if err := tt.Click("授权 Deck 写入"); err != nil {
		t.Fatalf("点击授权: %v", err)
	}
	tt.Frame()
	if _, ok := s.Vault(); !ok {
		t.Error("授权后 Session 未授权")
	}
	if err := tt.Click("撤销授权"); err != nil {
		t.Fatalf("点击撤销: %v", err)
	}
	tt.Frame()
	if _, ok := s.Vault(); ok {
		t.Error("撤销后仍授权")
	}

	// 重开外壳后三条路径从 Store 回读显示。
	sh2 := NewShell(store.Get())
	sh2.AttachStore(store)
	tt2 := ui.NewTester(sh2.Body, 960, 640)
	defer tt2.Close()
	sh2.Page.Set(PageSettings)
	tt2.Frame()
	if sh2.hcInput.Get() != hc || sh2.vaultInput.Get() != vault {
		t.Errorf("重开回读 hc=%q vault=%q", sh2.hcInput.Get(), sh2.vaultInput.Get())
	}
}

// TestAuthorizedSwitchSync 验证授权入口一致（QA-4 新发现缺陷）：
// 拨动授权开关接通或撤销会话授权；点「授权 Deck 写入」按钮后开关
// 同步显示为开，两个入口不互斥、不脱节。
func TestAuthorizedSwitchSync(t *testing.T) {
	dir := t.TempDir()
	store, _ := settings.Open(dir)
	sh := NewShell(store.Get())
	sh.AttachStore(store)
	s := workspace.NewSession()
	sh.AttachSession(s)
	t.Cleanup(sh.Close)
	vault := testVault(t)
	sh.ApplyVault(vault)

	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	sh.Page.Set(PageSettings)
	tt.Frame()

	// 拨开关：会话获得授权。
	if err := tt.Click("授权开关"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := s.Vault(); !ok {
		t.Error("拨开关后会话未授权")
	}
	if !sh.authorized.Get() {
		t.Error("拨开关后开关信号未置开")
	}

	// 再拨：撤销授权。
	if err := tt.Click("授权开关"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := s.Vault(); ok {
		t.Error("再拨开关后授权未撤销")
	}

	// 按钮授权：开关同步显示为开。
	if err := tt.Click("授权 Deck 写入"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := s.Vault(); !ok {
		t.Error("按钮未授权")
	}
	if !sh.authorized.Get() {
		t.Error("按钮授权后开关未同步为开")
	}
}

// TestSwitchVaultFromSettings 验证 AC-33：设置页换库后 Today 隔离。
func TestSwitchVaultFromSettings(t *testing.T) {
	dir := t.TempDir()
	store, _ := settings.Open(dir)
	sh := NewShell(store.Get())
	sh.AttachStore(store)
	s := workspace.NewSession()
	sh.AttachSession(s)
	t.Cleanup(sh.Close)

	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	sh.Page.Set(PageSettings)

	a, b := testVault(t), testVault(t)
	sh.vaultInput.Set(a)
	tt.Frame()
	if err := tt.Click("应用笔记库"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("授权 Deck 写入"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// 在 A 建档并新增。
	if _, err := s.OpenToday(); err != nil {
		t.Fatal(err)
	}
	base, _ := s.RefreshToday()
	if !sh.submitToday(outlineAdd("甲"), base) {
		t.Fatal("A 新增失败")
	}
	// 切到 B：授权失效，内容为空。
	sh.vaultInput.Set(b)
	tt.Frame()
	if err := tt.Click("应用笔记库"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if path, ok := s.Vault(); ok {
		t.Errorf("换库后授权带入 B: %q", path)
	} else if filepath.Base(path) != filepath.Base(b) {
		t.Errorf("Session 库 = %q, want 库 %q", path, b)
	}
	// B 未授权时 OpenToday 不建档；单独授权后建档为空模板，甲不在其中。
	if err := tt.Click("授权 Deck 写入"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	state, err := s.OpenToday()
	if err != nil {
		t.Fatal(err)
	}
	if string(state.Today.Raw) != "## Herdr Todos\n" {
		t.Errorf("B 初始 %q", state.Today.Raw)
	}
}
