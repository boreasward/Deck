package probe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeScript(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestHostFinder(t *testing.T) {
	home := t.TempDir()
	binA := filepath.Join(t.TempDir(), "empty")
	binB := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binA, 0o755); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := fakeScript(t, filepath.Join(t.TempDir(), "releases", "pi"), `printf 'pi 1.0.0\n'`)
	if err := os.Symlink(target, filepath.Join(linkDir, "pi")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(binB, 0o755); err != nil {
		t.Fatal(err)
	}
	hcTarget := fakeScript(t, filepath.Join(t.TempDir(), "hc"), `printf 'hc 0.1.23\n'`)
	hcLink := filepath.Join(binB, "hc")
	if err := os.Symlink(hcTarget, hcLink); err != nil {
		t.Fatal(err)
	}

	// PATH 含空目录项与相对目录，应跳过；PATH 绝对目录优先于 ~/.local/bin。
	env := []string{
		"PATH=" + binA + "::relative/bin:" + binB,
		"KEEP=1",
	}
	host := NewHost(home, env)
	if got := host.Dirs[0]; got != binA {
		t.Fatalf("Dirs 顺序 = %v", host.Dirs)
	}
	if got := host.Dirs[len(host.Dirs)-1]; got != "/sbin" {
		t.Fatalf("Dirs 未追加标准目录: %v", host.Dirs)
	}
	for _, d := range host.Dirs {
		if d == "" || !filepath.IsAbs(d) {
			t.Fatalf("Dirs 含空或相对目录: %q", d)
		}
	}
	if strings.Contains(strings.Join(host.Env, "\n"), "relative/bin") {
		t.Fatalf("子进程 PATH 含相对目录: %v", host.Env)
	}

	path, err := host.Resolve("pi", "")
	if err != nil {
		t.Fatalf("Resolve pi: %v", err)
	}
	if path != filepath.Join(home, ".local/bin/pi") || !filepath.IsAbs(path) {
		t.Fatalf("Resolve pi = %q", path)
	}
	path, err = host.Resolve("hc", "")
	if err != nil {
		t.Fatalf("Resolve hc: %v", err)
	}
	if path != hcLink {
		t.Fatalf("Resolve hc = %q, want %q", path, hcLink)
	}
	if v, err := host.Version(t.Context(), path); err != nil || v.Version != "0.1.23" {
		t.Fatalf("Version = %+v, %v", v, err)
	}

	// 未知内置名不猜测；相对路径与失效手动路径不回落自动发现。
	if _, err := host.Resolve("unknown-tool", ""); err == nil {
		t.Fatal("未知程序名应报错")
	}
	missingAbsolute := filepath.Join(t.TempDir(), "missing")
	if _, err := host.Resolve("hc", missingAbsolute); !errors.Is(err, ErrMissing) {
		t.Fatalf("手动缺失路径 err = %v", err)
	}
	if _, err := host.Resolve("hc", "bin/hc"); !errors.Is(err, ErrProbeNotAbs) {
		t.Fatalf("相对手动路径 err = %v", err)
	}
	absolute := fakeScript(t, filepath.Join(t.TempDir(), "custom-pi"), `printf 'pi 2.0.0\n'`)
	if got, err := host.Resolve("pi", absolute); err != nil || got != absolute {
		t.Fatalf("手动绝对路径 = %q, %v", got, err)
	}

	// 软链目标更新后，同一稳定入口返回新版本。
	if err := os.WriteFile(target, []byte("#!/bin/sh\nprintf 'pi 2.5.0\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	piLink := filepath.Join(home, ".local/bin/pi")
	got, err := host.Resolve("pi", "")
	if err != nil || got != piLink {
		t.Fatalf("更新后 Resolve = %q, %v", got, err)
	}
	if v, err := host.Version(t.Context(), got); err != nil || v.Version != "2.5.0" {
		t.Fatalf("更新后 Version = %+v, %v", v, err)
	}

	// 子进程仅看到同一组目录的 PATH，保留原环境，工作目录为 Home。
	out, err := host.Run(t.Context(), fakeScript(t, filepath.Join(t.TempDir(), "env.sh"), `printf '%s|%s|%s' "$PATH" "$PWD" "$KEEP"`))
	if err != nil {
		t.Fatalf("Run env: %v", err)
	}
	parts := strings.Split(string(out), "|")
	if len(parts) != 3 {
		t.Fatalf("env output = %q", out)
	}
	if parts[0] != strings.Join(host.Dirs, string(os.PathListSeparator)) {
		t.Fatalf("子进程 PATH = %q, want %q", parts[0], strings.Join(host.Dirs, ":"))
	}
	realHome, _ := filepath.EvalSymlinks(home)
	realPWD, _ := filepath.EvalSymlinks(parts[1])
	if realPWD != realHome {
		t.Fatalf("子进程工作目录 = %q, want %q", parts[1], home)
	}
	if parts[2] != "1" {
		t.Fatalf("子进程未保留环境: %q", parts[2])
	}
}

func TestHostFinderIsolationAndBrokenLinks(t *testing.T) {
	home := t.TempDir()
	dirA := filepath.Join(t.TempDir(), "a")
	dirB := filepath.Join(t.TempDir(), "b")
	if err := os.MkdirAll(dirA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirB, 0o755); err != nil {
		t.Fatal(err)
	}
	// 断链跳过并继续搜索后一目录。
	if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), filepath.Join(dirA, "hc")); err != nil {
		t.Fatal(err)
	}
	good := fakeScript(t, filepath.Join(dirB, "hc"), `printf 'hc 0.1.23\n'`)
	host := Host{Home: home, Dirs: []string{"relative", "", dirA, dirB}, Env: []string{"PATH=" + dirA + ":" + dirB}}
	got, err := host.Resolve("hc", "")
	if err != nil || got != good {
		t.Fatalf("断链后 Resolve = %q, %v", got, err)
	}
	// 只有断链时报缺失。
	onlyBroken := Host{Home: home, Dirs: []string{dirA}, Env: []string{"PATH=" + dirA}}
	if _, err := onlyBroken.Resolve("hc", ""); !errors.Is(err, ErrMissing) {
		t.Fatalf("断链 err = %v", err)
	}
	// 非可执行或目录不作为候选。
	noexecDir := t.TempDir()
	noexec := filepath.Join(noexecDir, "pi")
	if err := os.WriteFile(noexec, []byte("#!/bin/sh\nexit 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (Host{Home: home, Dirs: []string{noexecDir}}).Resolve("pi", ""); !errors.Is(err, ErrNotExecutable) {
		t.Fatalf("非可执行 err = %v", err)
	}
	sub := filepath.Join(t.TempDir(), "pi")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := (Host{Home: home, Dirs: []string{filepath.Dir(sub)}}).Resolve("pi", ""); !errors.Is(err, ErrNotExecutable) {
		t.Fatalf("目录 err = %v", err)
	}
	// 隔离目录之外的标准目录不参与手建 Host 的搜索。
	if _, err := (Host{Home: home, Dirs: []string{t.TempDir()}, Env: []string{"PATH=/usr/bin"}}).Resolve("sh", ""); err == nil {
		t.Fatal("手建 Host 不应回落到宿主标准目录")
	}
}

func TestHostRunBounded(t *testing.T) {
	home := t.TempDir()
	host := Host{Home: home, Dirs: []string{"/usr/bin", "/bin"}, Env: []string{"PATH=/usr/bin:/bin"}}

	t.Run("带空格参数", func(t *testing.T) {
		script := fakeScript(t, filepath.Join(t.TempDir(), "args.sh"), `for a in "$@"; do printf '%s|' "$a"; done`)
		out, err := host.Run(t.Context(), script, "a b", "c  d", "--flag")
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if string(out) != "a b|c  d|--flag|" {
			t.Fatalf("参数被改写: %q", out)
		}
	})

	t.Run("非零退出保留受限stdout", func(t *testing.T) {
		script := fakeScript(t, filepath.Join(t.TempDir(), "fail.sh"), `printf '{"state":"stopped"}\n'
printf 'fixture-private' >&2
exit 7`)
		out, err := host.Run(t.Context(), script, "fixture-private")
		if err == nil || !errors.Is(err, ErrExitFailed) || !IsExitError(err) || ExitCode(err) != 7 {
			t.Fatalf("err = %v, exit = %d", err, ExitCode(err))
		}
		if strings.TrimSpace(string(out)) != `{"state":"stopped"}` {
			t.Fatalf("stdout 未保留: %q", out)
		}
		if strings.Contains(err.Error(), "fixture-private") || strings.Contains(err.Error(), "stopped") {
			t.Fatalf("错误泄露输出: %v", err)
		}
	})

	t.Run("超时", func(t *testing.T) {
		script := fakeScript(t, filepath.Join(t.TempDir(), "slow.sh"), `sleep 5`)
		ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := host.Run(ctx, script, "fixture-private")
		if !errors.Is(err, ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) || !IsTimeout(err) {
			t.Fatalf("err = %v", err)
		}
		if strings.Contains(err.Error(), "fixture-private") {
			t.Fatalf("超时错误泄露参数: %v", err)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("超时耗时过长: %v", elapsed)
		}
	})

	t.Run("输出过大", func(t *testing.T) {
		script := fakeScript(t, filepath.Join(t.TempDir(), "big.sh"), `dd if=/dev/zero bs=1024 count=2300 2>/dev/null | tr '\0' x`)
		_, err := host.Run(t.Context(), script)
		if !errors.Is(err, ErrLimitExceeded) {
			t.Fatalf("err = %v, want ErrLimitExceeded", err)
		}
	})

	t.Run("路径分类", func(t *testing.T) {
		if _, err := host.Run(t.Context(), filepath.Join(t.TempDir(), "missing")); !errors.Is(err, ErrMissing) {
			t.Fatalf("缺失 err = %v", err)
		}
		if _, err := host.Run(t.Context(), "relative/tool"); !errors.Is(err, ErrProbeNotAbs) {
			t.Fatalf("相对 err = %v", err)
		}
		noexec := filepath.Join(t.TempDir(), "noexec.sh")
		if err := os.WriteFile(noexec, []byte("#!/bin/sh\nexit 0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := host.Run(t.Context(), noexec); !errors.Is(err, ErrNotExecutable) {
			t.Fatalf("不可执行 err = %v", err)
		}
	})
}
