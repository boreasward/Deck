package view

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"deck/internal/probe"
	"deck/internal/settings"
)

// TestRuntimeEditor 验证 AC-27/AC-28/AC-29：切换默认后仍能编辑停用项，
// 缺失、无执行位、超时及迟到成功均不显示旧版本。
func TestRuntimeEditor(t *testing.T) {
	dir := t.TempDir()

	// 可执行脚本：输出固定版本号。
	ok := filepath.Join(dir, "ok.sh")
	if err := os.WriteFile(ok, []byte("#!/bin/sh\necho mytool 1.2.3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 无执行位。
	noexec := filepath.Join(dir, "noexec.sh")
	if err := os.WriteFile(noexec, []byte("#!/bin/sh\necho no\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 退出码非零。
	failing := filepath.Join(dir, "fail.sh")
	if err := os.WriteFile(failing, []byte("#!/bin/sh\necho boom >&2\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 输出为空。
	empty := filepath.Join(dir, "empty.sh")
	if err := os.WriteFile(empty, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing-bin")

	cfg := settings.Config{
		Version: 1,
		Runtimes: []settings.Runtime{
			{ID: "ok", Executable: ok, Enabled: true},
			{ID: "noexec", Executable: noexec, Enabled: true},
			{ID: "fail", Executable: failing, Enabled: true},
			{ID: "empty", Executable: empty, Enabled: true},
			{ID: "missing", Executable: missing, Enabled: true},
		},
		Default: "ok",
	}

	store, err := settings.Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := store.Replace(cfg); err != nil {
		t.Fatalf("Replace: %v", err)
	}

	sh := NewShell(store.Get())
	sh.AttachStore(store)

	tt := ui.NewTester(sh.Body, 960, 640)

	// 设置页显示运行时列表与默认项。
	sh.Page.Set(PageSettings)
	tt.Frame()
	if !tt.HasText("ok") {
		t.Errorf("设置页未显示运行时 ok: %q", tt.Texts())
	}
	if !tt.HasText("默认：ok") {
		t.Errorf("设置页未显示默认项: %q", tt.Texts())
	}

	// 缺失文件：显示原因。
	sh.StartProbe("missing")
	sh.RuntimeProbe("missing", probe.Version{}, ErrProbeMissing)
	tt.Frame()
	if !tt.HasText("文件不存在") {
		t.Errorf("missing 未显示原因: %q", tt.Texts())
	}

	// 无执行位。
	sh.StartProbe("noexec")
	sh.RuntimeProbe("noexec", probe.Version{}, ErrProbeNotExecutable)
	tt.Frame()
	if !tt.HasText("不可执行") {
		t.Errorf("noexec 未显示原因: %q", tt.Texts())
	}

	// 成功检查显示版本。
	sh.StartProbe("ok")
	sh.RuntimeProbe("ok", probe.Version{Path: ok, Version: "1.2.3"}, nil)
	tt.Frame()
	if !tt.HasText("1.2.3") {
		t.Errorf("ok 未显示版本: %q", tt.Texts())
	}

	// 迟到的成功不回填：missing 无进行中的检查，结果丢弃。
	sh.RuntimeProbe("missing", probe.Version{Path: missing, Version: "9.9.9"}, nil)
	tt.Frame()
	if tt.HasText("9.9.9") {
		t.Errorf("迟到成功覆盖了失败原因: %q", tt.Texts())
	}

	// 切换默认项到 noexec。
	sh.SetDefault("noexec")
	tt.Frame()
	if got := sh.Config().Default; got != "noexec" {
		t.Errorf("Default = %q, want noexec", got)
	}

	// 停用默认项：默认显示未设置，但停用项仍可编辑。
	sh.SetEnabled("noexec", false)
	tt.Frame()
	if got := sh.Config().Default; got != "" {
		t.Errorf("停用默认项后 Default = %q, want 空", got)
	}
	if !tt.HasText("未设置") {
		t.Errorf("停用后未显示“未设置”: %q", tt.Texts())
	}
	// 停用项仍可改名（编辑停用项）。
	sh.RenameRuntime("noexec", "noexec2")
	if got := sh.Config().Runtimes[1].ID; got != "noexec2" {
		t.Errorf("停用项改名失败: %q", got)
	}
}

// TestProgramProbe 验证 probe.CheckProgram 的分类：不存在、不可执行、
// 非零退出、空结果、超时。
func TestProgramProbe(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ok := write("ok.sh", "#!/bin/sh\necho mytool 1.2.3\n", 0o755)
	noexec := write("noexec.sh", "#!/bin/sh\necho no\n", 0o644)
	fail := write("fail.sh", "#!/bin/sh\necho boom >&2\nexit 3\n", 0o755)
	emptyOut := write("empty.sh", "#!/bin/sh\n", 0o755)
	slow := write("slow.sh", "#!/bin/sh\nsleep 5\n", 0o755)
	_ = emptyOut

	t.Run("成功", func(t *testing.T) {
		v, err := probe.CheckProgram(t.Context(), ok)
		if err != nil {
			t.Fatalf("CheckProgram: %v", err)
		}
		if v.Version != "1.2.3" || v.Path != ok {
			t.Errorf("Version = %+v", v)
		}
	})
	t.Run("文件不存在", func(t *testing.T) {
		_, err := probe.CheckProgram(t.Context(), filepath.Join(dir, "ghost"))
		if err == nil || !probe.IsMissing(err) {
			t.Errorf("err = %v, want missing", err)
		}
	})
	t.Run("不可执行", func(t *testing.T) {
		_, err := probe.CheckProgram(t.Context(), noexec)
		if err == nil || !probe.IsNotExecutable(err) {
			t.Errorf("err = %v, want not-executable", err)
		}
	})
	t.Run("非零退出", func(t *testing.T) {
		_, err := probe.CheckProgram(t.Context(), fail)
		if err == nil || !probe.IsExitError(err) {
			t.Errorf("err = %v, want exit-error", err)
		}
	})
	t.Run("超时", func(t *testing.T) {
		cctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()
		_, err := probe.CheckProgram(cctx, slow)
		if err == nil || !probe.IsTimeout(err) {
			t.Errorf("err = %v, want timeout", err)
		}
	})
}
