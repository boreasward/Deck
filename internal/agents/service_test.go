package agents

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"deck/internal/probe"
)

const hcRunningSample = `{"core":{"id":"fed07901028b50356b9001381c616e78","name":"fixture-host"},"finished":0,"holder":null,"holders":[],"installed_by":null,"keeps_running_after_logout":null,"live":0,"logout_linger_user":null,"pid":45137,"uptime_ms":10,"version":"0.1.23"}`

func writeScript(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func shq(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func testHost(home string) probe.Host {
	return probe.Host{Home: home, Dirs: []string{"/usr/bin", "/bin"}, Env: []string{"PATH=/usr/bin:/bin"}}
}

func testClient(t *testing.T, dir, body string) (*Client, string, string) {
	t.Helper()
	log := filepath.Join(dir, "calls.log")
	hc := writeScript(t, filepath.Join(dir, "hc"), "printf '%s\\n' \"$*\" >> "+shq(log)+"\n"+body)
	return NewWithHost(hc, testHost(dir)), hc, log
}

func readCalls(t *testing.T, log string) []string {
	t.Helper()
	raw, err := os.ReadFile(log)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		t.Fatal(err)
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func countCalls(calls []string, prefix string) int {
	n := 0
	for _, c := range calls {
		if c == prefix || strings.HasPrefix(c, prefix+" ") {
			n++
		}
	}
	return n
}

// fakeClock 是可推进的虚拟时钟：Sleep 记录时长并推进 Now，不真正等待。
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	sleeps  []time.Duration
	onSleep func(context.Context, time.Duration)
}

func newFakeClock() *fakeClock { return &fakeClock{now: time.Unix(1_700_000_000, 0)} }

func (f *fakeClock) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	f.mu.Lock()
	f.sleeps = append(f.sleeps, d)
	hook := f.onSleep
	f.mu.Unlock()
	if hook != nil {
		hook(ctx, d)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
	return nil
}

func (f *fakeClock) allSleeps() []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sleeps)
}

func backoffDelays(clock *fakeClock) []time.Duration {
	var out []time.Duration
	for _, d := range clock.allSleeps() {
		if d == verifyPollInterval {
			continue
		}
		out = append(out, d)
	}
	return out
}

// TestServiceStatus 核对 hc 0.1.23 的 status 输出分类：只有带非空 core.id/name
// 的退出 0 JSON 才判为 Running；其余无法证实的响应、无效 JSON、权限不足、
// 普通非零退出与超时都保持 Unknown 并保留归类原因。
func TestServiceStatus(t *testing.T) {
	t.Run("running", func(t *testing.T) {
		dir := t.TempDir()
		client, _, log := testClient(t, dir, "printf '%s\\n' "+shq(hcRunningSample))
		state, err := client.Status(t.Context())
		if err != nil || state != Running {
			t.Fatalf("state=%v err=%v", state, err)
		}
		if calls := readCalls(t, log); !slices.Equal(calls, []string{"server status --json"}) {
			t.Fatalf("calls=%v", calls)
		}
	})

	unverified := []struct {
		name string
		body string
	}{
		{"core空对象", "printf '%s\\n' '{\"core\":{\"id\":\"\",\"name\":\"\"}}'"},
		{"core为null", "printf '%s\\n' '{\"core\":null,\"version\":\"0.1.23\"}'"},
		{"stop结果不是status", "printf '%s\\n' '{\"stopped\":true}'"},
		{"无core字段", "printf '%s\\n' '{\"version\":\"0.1.23\"}'"},
	}
	for _, tc := range unverified {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			client, _, log := testClient(t, dir, tc.body)
			state, err := client.Status(t.Context())
			if state != Unknown || err == nil {
				t.Fatalf("state=%v err=%v", state, err)
			}
			if calls := readCalls(t, log); !slices.Equal(calls, []string{"server status --json"}) {
				t.Fatalf("未知状态不应触发其他命令: %v", calls)
			}
		})
	}

	t.Run("无效JSON", func(t *testing.T) {
		dir := t.TempDir()
		client, _, _ := testClient(t, dir, "printf 'not json\\n'")
		state, err := client.Status(t.Context())
		if state != Unknown || !errors.Is(err, errHCOutput) {
			t.Fatalf("state=%v err=%v", state, err)
		}
	})

	t.Run("权限不足", func(t *testing.T) {
		dir := t.TempDir()
		hc := filepath.Join(dir, "hc")
		if err := os.WriteFile(hc, []byte("#!/bin/sh\nexit 0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		client := NewWithHost(hc, testHost(dir))
		state, err := client.Status(t.Context())
		if state != Unknown || err == nil {
			t.Fatalf("state=%v err=%v", state, err)
		}
		if desc := Describe(err); desc == "" || strings.Contains(desc, dir) {
			t.Fatalf("诊断泄露路径或为空: %q", desc)
		}
	})

	t.Run("服务不可用退出5", func(t *testing.T) {
		dir := t.TempDir()
		client, _, _ := testClient(t, dir, `printf '%s\n' '{"error":{"hint":"check the core log in the state directory","kind":"unavailable","message":"cannot start core: Permission denied (os error 13)"}}' >&2
printf 'fixture-private\n' >&2
exit 5`)
		state, err := client.Status(t.Context())
		if state != Unknown || err == nil {
			t.Fatalf("state=%v err=%v", state, err)
		}
		if code := probe.ExitCode(err); code != 5 {
			t.Fatalf("exit code=%d err=%v", code, err)
		}
		if strings.Contains(err.Error(), "fixture-private") {
			t.Fatalf("错误泄露输出: %v", err)
		}
		if desc := Describe(err); !strings.Contains(desc, "5") || strings.Contains(desc, "fixture-private") {
			t.Fatalf("Describe=%q", desc)
		}
	})

	t.Run("普通非零退出", func(t *testing.T) {
		dir := t.TempDir()
		client, _, _ := testClient(t, dir, "exit 1")
		state, err := client.Status(t.Context())
		if state != Unknown || err == nil {
			t.Fatalf("state=%v err=%v", state, err)
		}
	})

	t.Run("超时", func(t *testing.T) {
		dir := t.TempDir()
		client, _, _ := testClient(t, dir, "sleep 5")
		ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
		defer cancel()
		start := time.Now()
		state, err := client.Status(ctx)
		if state != Unknown || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("state=%v err=%v", state, err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("超时耗时过长: %v", elapsed)
		}
	})

	t.Run("缺路径", func(t *testing.T) {
		client := NewWithHost(filepath.Join(t.TempDir(), "ghost"), testHost(t.TempDir()))
		state, err := client.Status(t.Context())
		if state != Unknown || err == nil {
			t.Fatalf("state=%v err=%v", state, err)
		}
	})
}

// serviceScript 生成模拟 CLI 的假 hc：记录每次参数，按模式切换 start/ls 行为。
func serviceScript(t *testing.T, dir, log, startMode, listMode string) (*Client, string) {
	t.Helper()
	started := filepath.Join(dir, "started")
	counter := filepath.Join(dir, "counter")
	body := fmt.Sprintf(`
printf '%%s\n' "$*" >> %s
case "$1 $2" in
  "server start")
    case %s in
      ok) : > %s; printf '%%s\n' %s ;;
      fail) printf 'start failed\n' >&2; exit 1 ;;
      once)
        n=$(cat %s 2>/dev/null || printf 0)
        if [ "$n" = "0" ]; then printf 1 > %s; exit 1; fi
        : > %s; printf '%%s\n' %s ;;
      *) exit 1 ;;
    esac ;;
  "ls --all")
    case %s in
      ok) printf '%%s\n' '{"terminals":[],"machines":[],"hidden_finished":0}' ;;
      one) printf '%%s\n' '{"terminals":[{"address":"t1","name":"a1","agent":"pi","cwd":"/w1","status":"working","state":"live"}],"machines":[],"hidden_finished":0}' ;;
      fail) printf 'ls failed\n' >&2; exit 1 ;;
      *) exit 1 ;;
    esac ;;
esac`,
		shq(log), shq(startMode), shq(started), shq(hcRunningSample),
		shq(counter), shq(counter), shq(started), shq(hcRunningSample), shq(listMode))
	hc := writeScript(t, filepath.Join(dir, "hc"), body)
	return NewWithHost(hc, testHost(dir)), hc
}

// TestHerdrSingleStart 验证 CLI 模式的启动入口使用官方幂等 server start，
// 启动命令结束后以 ls 验证连接，空列表算在线；失败退避与取消见后续用例。
func TestHerdrSingleStart(t *testing.T) {
	t.Run("启动一次并验证列表", func(t *testing.T) {
		dir := t.TempDir()
		log := filepath.Join(dir, "calls.log")
		client, _ := serviceScript(t, dir, log, "ok", "ok")
		if err := client.Ensure(t.Context()); err != nil {
			t.Fatal(err)
		}
		calls := readCalls(t, log)
		if !slices.Equal(calls, []string{"server start --json", "ls --all --json"}) {
			t.Fatalf("calls=%v", calls)
		}
		snap, err := client.Snapshot(t.Context())
		if err != nil || !snap.Connected || len(snap.Agents) != 0 {
			t.Fatalf("空列表应连接成功: %+v %v", snap, err)
		}
	})

	t.Run("start失败但列表已可读以连接为准", func(t *testing.T) {
		dir := t.TempDir()
		log := filepath.Join(dir, "calls.log")
		client, _ := serviceScript(t, dir, log, "fail", "ok")
		if err := client.Ensure(t.Context()); err != nil {
			t.Fatalf("抢先启动后应连接成功: %v", err)
		}
		calls := readCalls(t, log)
		if got := countCalls(calls, "server start"); got != 1 {
			t.Fatalf("start 次数=%d calls=%v", got, calls)
		}
		if calls[len(calls)-1] != "ls --all --json" {
			t.Fatalf("应以列表连接结果为准: %v", calls)
		}
	})

	t.Run("启动失败有限退避三次", func(t *testing.T) {
		dir := t.TempDir()
		log := filepath.Join(dir, "calls.log")
		client, _ := serviceScript(t, dir, log, "fail", "fail")
		clock := newFakeClock()
		client.clock = clock
		if err := client.Ensure(t.Context()); err == nil {
			t.Fatal("启动持续失败应返回错误")
		}
		calls := readCalls(t, log)
		if got := countCalls(calls, "server start"); got != 4 {
			t.Fatalf("start 次数=%d 应为首次+3次重试: %v", got, calls)
		}
		for _, c := range calls {
			if strings.Contains(c, "stop") || strings.Contains(c, "restart") || strings.Contains(c, "status") {
				t.Fatalf("出现非预期命令: %v", calls)
			}
		}
		if delays := backoffDelays(clock); !slices.Equal(delays, []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second}) {
			t.Fatalf("退避间隔=%v", delays)
		}
	})

	t.Run("首次失败后重试成功", func(t *testing.T) {
		dir := t.TempDir()
		log := filepath.Join(dir, "calls.log")
		client, _ := serviceScript(t, dir, log, "once", "fail")
		// ls 在 start 成功后才成功：动态脚本由 once 模式写入 started，用独立脚本覆盖。
		_ = client
		started := filepath.Join(dir, "started")
		counter := filepath.Join(dir, "counter")
		body := fmt.Sprintf(`
printf '%%s\n' "$*" >> %s
case "$1 $2" in
  "server start")
    n=$(cat %s 2>/dev/null || printf 0)
    if [ "$n" = "0" ]; then printf 1 > %s; exit 1; fi
    : > %s
    printf '%%s\n' %s ;;
  "ls --all")
    if [ -f %s ]; then printf '%%s\n' '{"terminals":[],"machines":[],"hidden_finished":0}'; else exit 1; fi ;;
esac`, shq(log), shq(counter), shq(counter), shq(started), shq(hcRunningSample), shq(started))
		hc := writeScript(t, filepath.Join(dir, "hc2"), body)
		client = NewWithHost(hc, testHost(dir))
		clock := newFakeClock()
		client.clock = clock
		if err := client.Ensure(t.Context()); err != nil {
			t.Fatalf("重试应成功: %v", err)
		}
		calls := readCalls(t, log)
		if got := countCalls(calls, "server start"); got != 2 {
			t.Fatalf("start 次数=%d calls=%v", got, calls)
		}
		if delays := backoffDelays(clock); !slices.Equal(delays, []time.Duration{2 * time.Second}) {
			t.Fatalf("退避间隔=%v", delays)
		}
	})
}

// TestHerdrBackoffCancel 用可推进计时器验证退避取消、已取消与切换路径后
// 旧客户端不再产生命令。
func TestHerdrBackoffCancel(t *testing.T) {
	t.Run("退避中取消不再启动", func(t *testing.T) {
		dir := t.TempDir()
		log := filepath.Join(dir, "calls.log")
		client, _ := serviceScript(t, dir, log, "fail", "fail")
		clock := newFakeClock()
		client.clock = clock
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		clock.onSleep = func(_ context.Context, d time.Duration) {
			if d == 2*time.Second {
				cancel()
			}
		}
		err := client.Ensure(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("取消应返回 context.Canceled: %v", err)
		}
		before := len(readCalls(t, log))
		if got := countCalls(readCalls(t, log), "server start"); got != 1 {
			t.Fatalf("取消后不应再启动: %d", got)
		}
		time.Sleep(30 * time.Millisecond)
		if after := len(readCalls(t, log)); after != before {
			t.Fatalf("取消后仍有后台命令: before=%d after=%d", before, after)
		}
	})

	t.Run("已取消直接返回", func(t *testing.T) {
		dir := t.TempDir()
		log := filepath.Join(dir, "calls.log")
		client, _ := serviceScript(t, dir, log, "fail", "fail")
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := client.Ensure(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("已取消应直接返回: %v", err)
		}
		if calls := readCalls(t, log); len(calls) != 0 {
			t.Fatalf("已取消仍执行命令: %v", calls)
		}
	})

	t.Run("切换路径后旧路径不再产生命令", func(t *testing.T) {
		dirA := t.TempDir()
		logA := filepath.Join(dirA, "calls.log")
		clientA, _ := serviceScript(t, dirA, logA, "fail", "fail")
		clockA := newFakeClock()
		clientA.clock = clockA
		ctxA, cancelA := context.WithCancel(t.Context())
		defer cancelA()
		clockA.onSleep = func(_ context.Context, d time.Duration) {
			if d == 2*time.Second {
				cancelA()
			}
		}
		if err := clientA.Ensure(ctxA); !errors.Is(err, context.Canceled) {
			t.Fatalf("旧路径取消失败: %v", err)
		}
		beforeA := len(readCalls(t, logA))

		dirB := t.TempDir()
		logB := filepath.Join(dirB, "calls.log")
		clientB, _ := serviceScript(t, dirB, logB, "ok", "ok")
		if err := clientB.Ensure(t.Context()); err != nil {
			t.Fatalf("新路径应连接成功: %v", err)
		}
		time.Sleep(30 * time.Millisecond)
		if afterA := len(readCalls(t, logA)); afterA != beforeA {
			t.Fatalf("旧路径在切换后仍产生命令: before=%d after=%d", beforeA, afterA)
		}
		if callsB := readCalls(t, logB); countCalls(callsB, "server start") != 1 {
			t.Fatalf("新路径应启动一次: %v", callsB)
		}
	})
}

// TestHerdrReconnect 验证空列表也算在线；断线后旧清单标为非实时，
// 恢复后刷新且重连过程只调用只读列表，不调用 stop/start/restart。
func TestHerdrReconnect(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	modeFile := filepath.Join(dir, "mode")
	if err := os.WriteFile(modeFile, []byte("empty"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`
printf '%%s\n' "$*" >> %s
case "$1 $2" in
  "ls --all")
    mode=$(cat %s)
    case "$mode" in
      empty) printf '%%s\n' '{"terminals":[],"machines":[],"hidden_finished":0}' ;;
      one) printf '%%s\n' '{"terminals":[{"address":"t9","name":"a9","agent":"pi","cwd":"/w9","status":"idle","state":"live"}],"machines":[],"hidden_finished":0}' ;;
      offline) exit 1 ;;
    esac ;;
esac`, shq(log), shq(modeFile))
	hc := writeScript(t, filepath.Join(dir, "hc"), body)
	client := NewWithHost(hc, testHost(dir))

	first, err := client.Snapshot(t.Context())
	if err != nil || !first.Connected || len(first.Agents) != 0 || first.Stale {
		t.Fatalf("空列表应在线: %+v %v", first, err)
	}

	var mu sync.Mutex
	var frames []Frame
	monitor := NewMonitor(client, 80*time.Millisecond, func(f Frame) {
		mu.Lock()
		frames = append(frames, f)
		mu.Unlock()
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go monitor.Run(ctx)
	last := func() Frame {
		mu.Lock()
		defer mu.Unlock()
		if len(frames) == 0 {
			return Frame{}
		}
		return frames[len(frames)-1]
	}
	waitFor := func(cond func() bool, msg string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal(msg)
	}
	waitFor(func() bool {
		f := last()
		return f.Snapshot != nil && f.Snapshot.Connected && f.ErrorReason == ""
	}, "初始在线帧未到")

	if err := os.WriteFile(modeFile, []byte("offline"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(func() bool { f := last(); return f.ErrorReason != "" }, "断线未反映")
	if f := last(); f.Snapshot == nil || !f.Snapshot.Stale {
		t.Fatalf("断线旧数据应标非实时: %+v", f)
	}

	if err := os.WriteFile(modeFile, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(func() bool {
		f := last()
		return f.ErrorReason == "" && f.Snapshot != nil && !f.Snapshot.Stale && len(f.Snapshot.Agents) == 1
	}, "恢复后未刷新")
	cancel()

	calls := readCalls(t, log)
	if got := countCalls(calls, "ls --all"); got == 0 {
		t.Fatalf("未查询列表: %v", calls)
	}
	for _, c := range calls {
		if strings.HasPrefix(c, "server ") {
			t.Fatalf("重连不应调用服务管理命令: %v", calls)
		}
	}
}
