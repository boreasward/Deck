package agents

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"deck/internal/probe"
)

const rawTerminalsFixture = `[{"address":"t1","name":"pi-worker","argv":["/usr/local/bin/pi","--x"],"cwd":"/w1","state":"live","status":{"state":"working","app":"pi"},"foreground":{"cwd":"/w1/sub"}},{"address":"t2","name":null,"argv":["/bin/zsh"],"cwd":"/w2","state":"live","status":null},{"address":"t3","name":"claude","argv":["claude"],"cwd":"/w3","state":"finished","status":{"state":"blocked","app":"claude"}}]`

func jsonRPCOK(terminals string) string {
	return `{"jsonrpc":"2.0","id":1,"result":{"terminals":` + terminals + `,"hidden_finished":0,"machines":[]}}`
}

func socketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "hcs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func writeSocketReply(conn net.Conn, line string) {
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, _ = conn.Write([]byte(line + "\n"))
}

// fakeSocketCore 是隔离的假 Herdr core：只在 Unix socket 上应答 JSON-RPC
// terminal.list，绝不执行真实 hc。
type fakeSocketCore struct {
	t        *testing.T
	path     string
	ln       net.Listener
	mu       sync.Mutex
	requests []string
	conns    map[net.Conn]struct{}
	closed   chan struct{}
	wg       sync.WaitGroup
}

func startFakeSocketCore(t *testing.T, path string, handle func(net.Conn, []byte)) *fakeSocketCore {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeSocketCore{t: t, path: path, ln: ln, conns: map[net.Conn]struct{}{}, closed: make(chan struct{})}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns[conn] = struct{}{}
			s.mu.Unlock()
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				defer func() {
					_ = conn.Close()
					s.mu.Lock()
					delete(s.conns, conn)
					s.mu.Unlock()
				}()
				br := bufio.NewReader(conn)
				line, err := br.ReadString('\n')
				if err != nil {
					return
				}
				s.mu.Lock()
				s.requests = append(s.requests, line)
				s.mu.Unlock()
				if handle != nil {
					handle(conn, []byte(line))
				}
			}()
		}
	}()
	t.Cleanup(s.Close)
	return s
}

func (s *fakeSocketCore) Close() {
	select {
	case <-s.closed:
		return
	default:
		close(s.closed)
	}
	_ = s.ln.Close()
	s.mu.Lock()
	for c := range s.conns {
		_ = c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *fakeSocketCore) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.requests...)
}

func replyWith(line string) func(net.Conn, []byte) {
	return func(conn net.Conn, _ []byte) { writeSocketReply(conn, line) }
}

func socketHost(home, sock string, extra ...string) probe.Host {
	env := []string{"PATH=/usr/bin:/bin"}
	if sock != "" {
		env = append(env, "HC_SOCKET="+sock)
	}
	env = append(env, extra...)
	return probe.Host{Home: home, Dirs: []string{"/usr/bin", "/bin"}, Env: env}
}

func socketTestClient(t *testing.T, dir, sock, hcBody string, extraEnv ...string) (*Client, string) {
	t.Helper()
	log := filepath.Join(dir, "calls.log")
	hc := writeScript(t, filepath.Join(dir, "hc"), "printf '%s\\n' \"$*\" >> "+shq(log)+"\n"+hcBody)
	return NewWithHost(hc, socketHost(dir, sock, extraEnv...)).ReadOnlySocket(), log
}

func waitFile(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等待文件超时: %s", path)
}

// waitingStartScript 生成假 hc：收到 server start --json 后写 marker，等待 ack
// 文件出现才退出 0，让测试在启动命令返回前把假 socket core 准备好。
func waitingStartScript(t *testing.T, path, log, marker, ack string) {
	t.Helper()
	body := fmt.Sprintf(`
printf '%%s\n' "$*" >> %s
case "$1 $2" in
  "server start")
    : > %s
    i=0
    while [ ! -f %s ]; do
      /bin/sleep 0.01
      i=$((i+1))
      if [ "$i" -gt 400 ]; then exit 1; fi
    done
    printf '%%s\n' %s
    exit 0 ;;
  *) exit 1 ;;
esac`, shq(log), shq(marker), shq(ack), shq(hcRunningSample))
	writeScript(t, path, body)
}

// TestSocketSnapshot 验证只读 socket 模式的官方请求格式、原始 Terminal 字段映射、
// 有界读取、取消和错误归类，且全程不调用 hc 命令。
func TestSocketSnapshot(t *testing.T) {
	t.Run("请求与字段映射", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "hc.sock")
		core := startFakeSocketCore(t, sock, replyWith(jsonRPCOK(rawTerminalsFixture)))
		client, log := socketTestClient(t, dir, sock, "")
		snap, err := client.Snapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !snap.Connected || snap.Stale || len(snap.Agents) != 2 {
			t.Fatalf("snap=%+v", snap)
		}
		byAddr := map[string]Agent{}
		for _, a := range snap.Agents {
			byAddr[a.Address] = a
		}
		a1 := byAddr["t1"]
		if a1.Name != "pi-worker" || a1.Runtime != "pi" || a1.StatusText != "工作中" || a1.LifeText != "存活" || a1.Cwd != "/w1/sub" {
			t.Fatalf("t1 映射错误: %+v", a1)
		}
		a3 := byAddr["t3"]
		if a3.Runtime != "claude" || a3.StatusText != "等待处理" || a3.LifeText != "已退出" || a3.Cwd != "/w3" {
			t.Fatalf("t3 映射错误: %+v", a3)
		}
		if _, ok := byAddr["t2"]; ok {
			t.Fatalf("普通 zsh 不应混入: %+v", snap.Agents)
		}
		reqs := core.Requests()
		if len(reqs) != 1 {
			t.Fatalf("请求数=%d", len(reqs))
		}
		var req struct {
			JSONRPC string         `json:"jsonrpc"`
			ID      int            `json:"id"`
			Method  string         `json:"method"`
			Params  map[string]any `json:"params"`
		}
		if err := json.Unmarshal([]byte(reqs[0]), &req); err != nil {
			t.Fatalf("请求不是合法 JSON: %v %q", err, reqs[0])
		}
		labels, ok := req.Params["labels"].(map[string]any)
		if req.JSONRPC != "2.0" || req.ID != 1 || req.Method != "terminal.list" || req.Params["all"] != true || !ok || len(labels) != 0 {
			t.Fatalf("请求格式不符官方 ListParams: %s", reqs[0])
		}
		if calls := readCalls(t, log); len(calls) != 0 {
			t.Fatalf("只读模式调用了 hc: %v", calls)
		}
	})

	t.Run("空列表算在线", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "hc.sock")
		startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
		client, log := socketTestClient(t, dir, sock, "")
		snap, err := client.Snapshot(t.Context())
		if err != nil || !snap.Connected || len(snap.Agents) != 0 {
			t.Fatalf("snap=%+v err=%v", snap, err)
		}
		if calls := readCalls(t, log); len(calls) != 0 {
			t.Fatalf("只读模式调用了 hc: %v", calls)
		}
	})

	t.Run("无效JSON", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "hc.sock")
		startFakeSocketCore(t, sock, replyWith("not json"))
		client, log := socketTestClient(t, dir, sock, "")
		if _, err := client.Snapshot(t.Context()); !errors.Is(err, errHCOutput) {
			t.Fatalf("err=%v", err)
		}
		if err := client.Ensure(t.Context()); err == nil {
			t.Fatal("无效响应应报错")
		}
		if calls := readCalls(t, log); len(calls) != 0 {
			t.Fatalf("无效JSON不应触发启动: %v", calls)
		}
	})

	t.Run("服务返回错误", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "hc.sock")
		startFakeSocketCore(t, sock, replyWith(`{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"fixture-private","data":{"kind":"unknown_method","hint":"fixture-hint"}}}`))
		client, log := socketTestClient(t, dir, sock, "")
		_, err := client.Snapshot(t.Context())
		if !errors.Is(err, errHCService) {
			t.Fatalf("err=%v", err)
		}
		if strings.Contains(err.Error(), "fixture-private") || strings.Contains(Describe(err), "fixture-private") {
			t.Fatalf("错误泄露服务消息: %v", err)
		}
		if err := client.Ensure(t.Context()); err == nil {
			t.Fatal("服务错误应报错")
		}
		if calls := readCalls(t, log); len(calls) != 0 {
			t.Fatalf("服务错误不应触发启动: %v", calls)
		}
	})

	t.Run("响应过大有界", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "hc.sock")
		big := bytes.Repeat([]byte("x"), maxSocketResponse+1024)
		startFakeSocketCore(t, sock, func(conn net.Conn, _ []byte) {
			_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
			_, _ = conn.Write(big)
		})
		client, log := socketTestClient(t, dir, sock, "")
		if _, err := client.Snapshot(t.Context()); !errors.Is(err, probe.ErrLimitExceeded) {
			t.Fatalf("err=%v", err)
		}
		if err := client.Ensure(t.Context()); err == nil {
			t.Fatal("响应过大应报错")
		}
		if calls := readCalls(t, log); len(calls) != 0 {
			t.Fatalf("响应过大不应触发启动: %v", calls)
		}
	})

	t.Run("超时与取消", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "hc.sock")
		startFakeSocketCore(t, sock, func(conn net.Conn, _ []byte) {
			select {
			case <-time.After(400 * time.Millisecond):
			case <-time.After(400 * time.Millisecond):
			}
		})
		client, log := socketTestClient(t, dir, sock, "")

		ctx, cancel := context.WithTimeout(t.Context(), 120*time.Millisecond)
		start := time.Now()
		_, err := client.Snapshot(ctx)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("超时 err=%v", err)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("超时响应过慢: %v", elapsed)
		}

		ctx2, cancel2 := context.WithTimeout(t.Context(), 120*time.Millisecond)
		if err := client.Ensure(ctx2); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Ensure 超时 err=%v", err)
		}
		cancel2()

		ctx3, cancel3 := context.WithCancel(t.Context())
		go func() {
			time.Sleep(60 * time.Millisecond)
			cancel3()
		}()
		if _, err := client.Snapshot(ctx3); !errors.Is(err, context.Canceled) {
			t.Fatalf("取消 err=%v", err)
		}
		if calls := readCalls(t, log); len(calls) != 0 {
			t.Fatalf("超时/取消不应触发启动: %v", calls)
		}
	})

	t.Run("权限不足不触发启动", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "hc.sock")
		startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
		if err := os.Chmod(sock, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(sock, 0o600) })
		client, log := socketTestClient(t, dir, sock, "")
		state, err := client.Status(t.Context())
		if state != Unknown || err == nil {
			t.Fatalf("状态=%v err=%v", state, err)
		}
		if err := client.Ensure(t.Context()); err == nil {
			t.Fatal("权限不足应报错")
		}
		if desc := Describe(err); !strings.Contains(desc, "不可访问") {
			t.Fatalf("诊断=%q", desc)
		}
		if calls := readCalls(t, log); len(calls) != 0 {
			t.Fatalf("权限不足不应触发启动: %v", calls)
		}
	})
}

func TestSocketPathResolution(t *testing.T) {
	t.Run("HC_SOCKET优先", func(t *testing.T) {
		dir := socketDir(t)
		sockA := filepath.Join(dir, "a.sock")
		cfg := filepath.Join(dir, "cfg")
		if err := os.MkdirAll(filepath.Join(cfg, "herdr-core"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfg, "herdr-core", "config.toml"), []byte("socket = '"+filepath.Join(dir, "b.sock")+"'\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		startFakeSocketCore(t, sockA, replyWith(jsonRPCOK("[]")))
		client, _ := socketTestClient(t, dir, sockA, "", "XDG_CONFIG_HOME="+cfg, "XDG_RUNTIME_DIR="+filepath.Join(dir, "run"), "HC_SESSION=work")
		if _, err := client.Snapshot(t.Context()); err != nil {
			t.Fatalf("应使用 HC_SOCKET: %v", err)
		}
	})

	t.Run("config.socket", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "cfg.sock")
		cfg := filepath.Join(dir, "cfg")
		if err := os.MkdirAll(filepath.Join(cfg, "herdr-core"), 0o755); err != nil {
			t.Fatal(err)
		}
		content := "# comment\nsocket = \"" + sock + "\"\n"
		if err := os.WriteFile(filepath.Join(cfg, "herdr-core", "config.toml"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
		client := NewWithHost(filepath.Join(dir, "hc"), socketHost(dir, "", "XDG_CONFIG_HOME="+cfg, "XDG_STATE_HOME="+filepath.Join(dir, "state"), "XDG_RUNTIME_DIR="+filepath.Join(dir, "run"))).ReadOnlySocket()
		if _, err := client.Snapshot(t.Context()); err != nil {
			t.Fatalf("应使用 config socket: %v", err)
		}
	})

	t.Run("XDG_RUNTIME_DIR默认路径", func(t *testing.T) {
		dir := socketDir(t)
		rt := filepath.Join(dir, "run")
		sock := filepath.Join(rt, "herdr-core", "work.sock")
		startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
		client := NewWithHost(filepath.Join(dir, "hc"), socketHost(dir, "", "XDG_CONFIG_HOME="+filepath.Join(dir, "cfg"), "XDG_STATE_HOME="+filepath.Join(dir, "state"), "XDG_RUNTIME_DIR="+rt, "HC_SESSION=work")).ReadOnlySocket()
		if _, err := client.Snapshot(t.Context()); err != nil {
			t.Fatalf("应使用 runtime socket: %v", err)
		}
	})

	t.Run("无runtime时回退state目录", func(t *testing.T) {
		if info, err := os.Stat(fmt.Sprintf("/run/user/%d", os.Getuid())); err == nil && info.IsDir() {
			t.Skip("/run/user 存在，官方会优先使用它")
		}
		dir := socketDir(t)
		state := filepath.Join(dir, "state")
		sock := filepath.Join(state, "herdr-core", "default", "default.sock")
		startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
		client := NewWithHost(filepath.Join(dir, "hc"), socketHost(dir, "", "HOME="+dir, "XDG_CONFIG_HOME="+filepath.Join(dir, "cfg"), "XDG_STATE_HOME="+state)).ReadOnlySocket()
		if _, err := client.Snapshot(t.Context()); err != nil {
			t.Fatalf("应回退 state 目录: %v", err)
		}
	})

	t.Run("TOML引号键与完整解码", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "quoted.sock")
		cfg := filepath.Join(dir, "cfg")
		if err := os.MkdirAll(filepath.Join(cfg, "herdr-core"), 0o755); err != nil {
			t.Fatal(err)
		}
		content := `"socket" = "` + sock + `"
[other]
socket = "` + filepath.Join(dir, "wrong.sock") + `"
`
		if err := os.WriteFile(filepath.Join(cfg, "herdr-core", "config.toml"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
		client := NewWithHost(filepath.Join(dir, "hc"), socketHost(dir, "", "XDG_CONFIG_HOME="+cfg, "XDG_STATE_HOME="+filepath.Join(dir, "state"), "XDG_RUNTIME_DIR="+filepath.Join(dir, "run"))).ReadOnlySocket()
		if _, err := client.Snapshot(t.Context()); err != nil {
			t.Fatalf("合法引号键应生效: %v", err)
		}
	})

	t.Run("TOML语法错误忽略整份配置", func(t *testing.T) {
		dir := socketDir(t)
		rt := filepath.Join(dir, "run")
		sock := filepath.Join(rt, "herdr-core", "default.sock")
		cfg := filepath.Join(dir, "cfg")
		if err := os.MkdirAll(filepath.Join(cfg, "herdr-core"), 0o755); err != nil {
			t.Fatal(err)
		}
		content := "socket = \"" + filepath.Join(dir, "wrong.sock") + "\"\nbroken = [\n"
		if err := os.WriteFile(filepath.Join(cfg, "herdr-core", "config.toml"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
		client := NewWithHost(filepath.Join(dir, "hc"), socketHost(dir, "", "XDG_CONFIG_HOME="+cfg, "XDG_RUNTIME_DIR="+rt)).ReadOnlySocket()
		if _, err := client.Snapshot(t.Context()); err != nil {
			t.Fatalf("语法错误的配置应整份忽略并回退默认路径: %v", err)
		}
	})

	t.Run("相对socket按Host.Home解析", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "rel", "hc.sock")
		cfg := filepath.Join(dir, "cfg")
		if err := os.MkdirAll(filepath.Join(cfg, "herdr-core"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfg, "herdr-core", "config.toml"), []byte("socket = \"rel/hc.sock\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
		client := NewWithHost(filepath.Join(dir, "hc"), socketHost(dir, "", "XDG_CONFIG_HOME="+cfg)).ReadOnlySocket()
		if _, err := client.Snapshot(t.Context()); err != nil {
			t.Fatalf("相对 socket 应按 Host.Home 解析: %v", err)
		}
	})

	t.Run("相对XDG与空格路径", func(t *testing.T) {
		dir := socketDir(t)
		rt := "run dir "
		sock := filepath.Join(dir, rt, "herdr-core", "work.sock")
		startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
		client := NewWithHost(filepath.Join(dir, "hc"), socketHost(dir, "", "XDG_CONFIG_HOME=cfg", "XDG_RUNTIME_DIR="+rt, "HC_SESSION=work")).ReadOnlySocket()
		if _, err := client.Snapshot(t.Context()); err != nil {
			t.Fatalf("相对 XDG 应按 Host.Home 解析且保留空格: %v", err)
		}
	})

	t.Run("socket路径首尾空格保留", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, " hc sock ")
		startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
		client, log := socketTestClient(t, dir, sock, "")
		if _, err := client.Snapshot(t.Context()); err != nil {
			t.Fatalf("socket 路径空格应保留: %v", err)
		}
		if calls := readCalls(t, log); len(calls) != 0 {
			t.Fatalf("不应调用 hc: %v", calls)
		}
	})

	t.Run("注入Host缺HOME不回退宿主", func(t *testing.T) {
		dir, err := os.MkdirTemp("/tmp", "h")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		t.Setenv("HOME", dir)
		sock := filepath.Join(dir, ".local", "state", "herdr-core", "default", "default.sock")
		startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
		log := filepath.Join(dir, "calls.log")
		hc := writeScript(t, filepath.Join(dir, "hc"), "printf '%s\\n' \"$*\" >> "+shq(log))
		host := probe.Host{Home: "", Dirs: []string{"/usr/bin", "/bin"}, Env: []string{"PATH=/usr/bin:/bin"}}
		client := NewWithHost(hc, host).ReadOnlySocket()
		if _, err := client.Snapshot(t.Context()); err == nil {
			t.Fatal("注入 Host 缺 HOME 不应回退宿主 HOME")
		}
		if calls := readCalls(t, log); len(calls) != 0 {
			t.Fatalf("不应调用 hc: %v", calls)
		}
	})

	t.Run("sessionUnicode控制字符无效", func(t *testing.T) {
		dir := socketDir(t)
		client := NewWithHost(filepath.Join(dir, "hc"), socketHost(dir, "", "HC_SESSION=bad\u0085name", "XDG_STATE_HOME="+filepath.Join(dir, "state"))).ReadOnlySocket()
		if _, err := client.Snapshot(t.Context()); err == nil || !strings.Contains(err.Error(), "非法会话名") {
			t.Fatalf("Unicode 控制字符应判非法 session: %v", err)
		}
	})

	t.Run("session校验先于HC_SOCKET", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "hc.sock")
		startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
		client, log := socketTestClient(t, dir, sock, "", "HC_SESSION=bad/name")
		if _, err := client.Snapshot(t.Context()); err == nil || !strings.Contains(err.Error(), "非法会话名") {
			t.Fatalf("非法 session 必须在 HC_SOCKET 之前校验: %v", err)
		}
		if calls := readCalls(t, log); len(calls) != 0 {
			t.Fatalf("非法 session 不应调用 hc: %v", calls)
		}
	})

	t.Run("无效session不启动", func(t *testing.T) {
		dir := socketDir(t)
		log := filepath.Join(dir, "calls.log")
		hc := writeScript(t, filepath.Join(dir, "hc"), "printf '%s\\n' \"$*\" >> "+shq(log))
		client := NewWithHost(hc, socketHost(dir, "", "HC_SESSION=bad/name", "XDG_STATE_HOME="+filepath.Join(dir, "state"))).ReadOnlySocket()
		if _, err := client.Snapshot(t.Context()); err == nil {
			t.Fatal("非法 session 应报错")
		}
		if calls := readCalls(t, log); len(calls) != 0 {
			t.Fatalf("非法 session 不应调用 hc: %v", calls)
		}
	})
}

// TestSocketConfigSemantics 集中验证 config.toml 已知字段的类型与两个 seconds
// 字段的有限性/范围：任一已知字段非法时整份配置回退默认 socket 位置；未知键忽略；
// 键名区分大小写。
func TestSocketConfigSemantics(t *testing.T) {
	invalid := []struct {
		name string
		body string
	}{
		{"shell字符串而非数组", `shell = "zsh"`},
		{"shell元素非字符串", `shell = ["zsh", 1]`},
		{"headless整数", `headless = 200`},
		{"detach_key整数", `detach_key = 1`},
		{"notes字符串", `notes = "yes"`},
		{"restore_screen整数", `restore_screen = 1`},
		{"wait_timeout字符串", `wait_timeout = "10"`},
		{"history_mb字符串", `history_mb = "5"`},
		{"machine_timeout布尔", `machine_timeout = true`},
		{"socket整数", `socket = 123`},
		{"notes_quiet_nan", `notes_quiet = nan`},
		{"notes_quiet_inf", `notes_quiet = inf`},
		{"notes_quiet负inf", `notes_quiet = -inf`},
		{"notes_quiet超大", `notes_quiet = 1e100`},
		{"notes_quiet溢出", `notes_quiet = 2e19`},
		{"draft_wait_nan", `draft_wait = nan`},
		{"draft_wait_inf", `draft_wait = inf`},
		{"draft_wait超大", `draft_wait = 1e100`},
	}
	for _, tc := range invalid {
		t.Run("非法走默认_"+tc.name, func(t *testing.T) {
			dir := socketDir(t)
			rt := filepath.Join(dir, "run")
			wrong := filepath.Join(dir, "wrong.sock")
			defaultSock := filepath.Join(rt, "herdr-core", "default.sock")
			defaultCore := startFakeSocketCore(t, defaultSock, replyWith(jsonRPCOK("[]")))
			cfg := filepath.Join(dir, "cfg")
			if err := os.MkdirAll(filepath.Join(cfg, "herdr-core"), 0o755); err != nil {
				t.Fatal(err)
			}
			content := tc.body + "\n"
			if !strings.Contains(tc.body, "socket =") {
				content = "socket = \"" + wrong + "\"\n" + content
			}
			if err := os.WriteFile(filepath.Join(cfg, "herdr-core", "config.toml"), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			client := NewWithHost(filepath.Join(dir, "hc"), socketHost(dir, "", "XDG_CONFIG_HOME="+cfg, "XDG_RUNTIME_DIR="+rt)).ReadOnlySocket()
			if _, err := client.Snapshot(t.Context()); err != nil {
				t.Fatalf("非法配置应回退默认 socket 位置: %v\nconfig:\n%s", err, content)
			}
			if len(defaultCore.Requests()) == 0 {
				t.Fatalf("未连接默认 socket；config:\n%s", content)
			}
		})
	}

	valid := []struct {
		name string
		body string
	}{
		{"全部已知字段合法", `shell = ["zsh", "-l"]
detach_key = "ctrl+]"
wait_timeout = 10
notes = true
notes_quiet = -1
draft_wait = 1e18
headless = "200x120"
history_mb = 5
restore_screen = false
machine_timeout = 30.5`},
		{"空shell数组合法", `shell = []`},
		{"未知键忽略", `custom = { anything = [1, true] }`},
		{"未知键大小写区分", "Socket = 123\nSOCKET = \"ignored\""},
	}
	for _, tc := range valid {
		t.Run("合法走配置_"+tc.name, func(t *testing.T) {
			dir := socketDir(t)
			rt := filepath.Join(dir, "run")
			wrong := filepath.Join(dir, "wrong.sock")
			defaultSock := filepath.Join(rt, "herdr-core", "default.sock")
			defaultCore := startFakeSocketCore(t, defaultSock, replyWith(jsonRPCOK("[]")))
			wrongCore := startFakeSocketCore(t, wrong, replyWith(jsonRPCOK("[]")))
			cfg := filepath.Join(dir, "cfg")
			if err := os.MkdirAll(filepath.Join(cfg, "herdr-core"), 0o755); err != nil {
				t.Fatal(err)
			}
			content := "socket = \"" + wrong + "\"\n" + tc.body + "\n"
			if err := os.WriteFile(filepath.Join(cfg, "herdr-core", "config.toml"), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			client := NewWithHost(filepath.Join(dir, "hc"), socketHost(dir, "", "XDG_CONFIG_HOME="+cfg, "XDG_RUNTIME_DIR="+rt)).ReadOnlySocket()
			if _, err := client.Snapshot(t.Context()); err != nil {
				t.Fatalf("合法配置应使用 config socket: %v\nconfig:\n%s", err, content)
			}
			if len(wrongCore.Requests()) == 0 || len(defaultCore.Requests()) != 0 {
				t.Fatalf("应连接 config 指定的 socket；wrong=%d default=%d\nconfig:\n%s", len(wrongCore.Requests()), len(defaultCore.Requests()), content)
			}
		})
	}
}

// TestSocketEnsure 验证只读优先、仅在 socket 不存在或拒绝连接时显式调用幂等
// server start、重试与退避、取消，以及权限/超时/未知绝不触发启动。
func TestSocketEnsure(t *testing.T) {
	t.Run("只读成功直接复用不启动", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "hc.sock")
		startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
		client, log := socketTestClient(t, dir, sock, "")
		if err := client.Ensure(t.Context()); err != nil {
			t.Fatal(err)
		}
		if calls := readCalls(t, log); len(calls) != 0 {
			t.Fatalf("只读成功仍启动: %v", calls)
		}
		state, err := client.Status(t.Context())
		if err != nil || state != Running {
			t.Fatalf("只读状态=%v err=%v", state, err)
		}
		if calls := readCalls(t, log); len(calls) != 0 {
			t.Fatalf("只读 Status 不应调用 hc: %v", calls)
		}
	})

	t.Run("socket不存在触发幂等start并验证", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "hc.sock")
		marker := filepath.Join(dir, "marker")
		ack := filepath.Join(dir, "ack")
		log := filepath.Join(dir, "calls.log")
		waitingStartScript(t, filepath.Join(dir, "hc"), log, marker, ack)
		client := NewWithHost(filepath.Join(dir, "hc"), socketHost(dir, sock)).ReadOnlySocket()

		done := make(chan error, 1)
		go func() { done <- client.Ensure(t.Context()) }()
		waitFile(t, marker, 3*time.Second)
		startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
		if err := os.WriteFile(ack, []byte("ok"), 0o600); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("启动后应连接成功: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("Ensure 未返回")
		}
		calls := readCalls(t, log)
		if len(calls) != 1 || calls[0] != "server start --json" {
			t.Fatalf("应只调用一次 server start: %v", calls)
		}
	})

	t.Run("socket拒绝连接触发start并验证", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "hc.sock")
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		if ul, ok := ln.(*net.UnixListener); ok {
			ul.SetUnlinkOnClose(false)
		}
		_ = ln.Close()
		if _, err := os.Stat(sock); err != nil {
			t.Fatalf("旧 socket 文件应保留: %v", err)
		}
		marker := filepath.Join(dir, "marker")
		ack := filepath.Join(dir, "ack")
		log := filepath.Join(dir, "calls.log")
		waitingStartScript(t, filepath.Join(dir, "hc"), log, marker, ack)
		client := NewWithHost(filepath.Join(dir, "hc"), socketHost(dir, sock)).ReadOnlySocket()

		done := make(chan error, 1)
		go func() { done <- client.Ensure(t.Context()) }()
		waitFile(t, marker, 3*time.Second)
		startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
		if err := os.WriteFile(ack, []byte("ok"), 0o600); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("拒绝连接启动后应成功: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("Ensure 未返回")
		}
		calls := readCalls(t, log)
		if len(calls) != 1 || calls[0] != "server start --json" {
			t.Fatalf("应只调用一次 server start: %v", calls)
		}
	})

	t.Run("启动失败有限退避", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "hc.sock")
		client, log := socketTestClient(t, dir, sock, `case "$1 $2" in "server start") exit 1 ;; *) exit 1 ;; esac`)
		clock := newFakeClock()
		client.clock = clock
		if err := client.Ensure(t.Context()); err == nil {
			t.Fatal("启动持续失败应报错")
		}
		calls := readCalls(t, log)
		if got := countCalls(calls, "server start"); got != 4 {
			t.Fatalf("start 次数=%d calls=%v", got, calls)
		}
		for _, c := range calls {
			if c != "server start --json" {
				t.Fatalf("出现非预期命令: %v", calls)
			}
		}
		if delays := backoffDelays(clock); !slicesEqualDur(delays, []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second}) {
			t.Fatalf("退避间隔=%v", delays)
		}
	})

	t.Run("首次失败后重试成功", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "hc.sock")
		marker := filepath.Join(dir, "marker")
		ack := filepath.Join(dir, "ack")
		counter := filepath.Join(dir, "counter")
		log := filepath.Join(dir, "calls.log")
		body := fmt.Sprintf(`
printf '%%s\n' "$*" >> %s
case "$1 $2" in
  "server start")
    n=$(cat %s 2>/dev/null || printf 0)
    if [ "$n" = "0" ]; then printf 1 > %s; exit 1; fi
    : > %s
    i=0
    while [ ! -f %s ]; do
      /bin/sleep 0.01
      i=$((i+1))
      if [ "$i" -gt 400 ]; then exit 1; fi
    done
    printf '%%s\n' %s
    exit 0 ;;
  *) exit 1 ;;
esac`, shq(log), shq(counter), shq(counter), shq(marker), shq(ack), shq(hcRunningSample))
		writeScript(t, filepath.Join(dir, "hc"), body)
		client := NewWithHost(filepath.Join(dir, "hc"), socketHost(dir, sock)).ReadOnlySocket()
		clock := newFakeClock()
		client.clock = clock

		done := make(chan error, 1)
		go func() { done <- client.Ensure(t.Context()) }()
		waitFile(t, marker, 3*time.Second)
		startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
		if err := os.WriteFile(ack, []byte("ok"), 0o600); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("重试应成功: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("Ensure 未返回")
		}
		calls := readCalls(t, log)
		if got := countCalls(calls, "server start"); got != 2 {
			t.Fatalf("start 次数=%d calls=%v", got, calls)
		}
		if delays := backoffDelays(clock); !slicesEqualDur(delays, []time.Duration{2 * time.Second}) {
			t.Fatalf("退避间隔=%v", delays)
		}
	})

	t.Run("启动后只读验证未知错误不再启动", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "hc.sock")
		marker := filepath.Join(dir, "marker")
		ack := filepath.Join(dir, "ack")
		log := filepath.Join(dir, "calls.log")
		waitingStartScript(t, filepath.Join(dir, "hc"), log, marker, ack)
		client := NewWithHost(filepath.Join(dir, "hc"), socketHost(dir, sock)).ReadOnlySocket()
		clock := newFakeClock()
		client.clock = clock

		done := make(chan error, 1)
		go func() { done <- client.Ensure(t.Context()) }()
		waitFile(t, marker, 3*time.Second)
		startFakeSocketCore(t, sock, replyWith("not json"))
		if err := os.WriteFile(ack, []byte("ok"), 0o600); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("只读验证无效 JSON 应报错")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("Ensure 未返回")
		}
		if got := countCalls(readCalls(t, log), "server start"); got != 1 {
			t.Fatalf("验证未知错误不应再次启动: %d", got)
		}
	})

	t.Run("退避中取消不再启动", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "hc.sock")
		client, log := socketTestClient(t, dir, sock, `case "$1 $2" in "server start") exit 1 ;; *) exit 1 ;; esac`)
		clock := newFakeClock()
		client.clock = clock
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		clock.onSleep = func(_ context.Context, d time.Duration) {
			if d == 2*time.Second {
				cancel()
			}
		}
		if err := client.Ensure(ctx); !errors.Is(err, context.Canceled) {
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
		dir := socketDir(t)
		sock := filepath.Join(dir, "hc.sock")
		client, log := socketTestClient(t, dir, sock, "")
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := client.Ensure(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("已取消应直接返回: %v", err)
		}
		if calls := readCalls(t, log); len(calls) != 0 {
			t.Fatalf("已取消仍执行命令: %v", calls)
		}
	})
}

func slicesEqualDur(a, b []time.Duration) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestSocketPollingDoesNotStartAfterManualStop 验证手动停服后轮询只做只读
// socket 检查，不调用任何 hc 命令，也不会把 core 拉起。
func TestSocketPollingDoesNotStartAfterManualStop(t *testing.T) {
	dir := socketDir(t)
	sock := filepath.Join(dir, "hc.sock")
	core := startFakeSocketCore(t, sock, replyWith(jsonRPCOK("[]")))
	client, log := socketTestClient(t, dir, sock, "")

	var mu sync.Mutex
	var frames []Frame
	monitor := NewMonitor(client, 60*time.Millisecond, func(f Frame) {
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

	// 模拟用户手动停服：关闭 fake core，socket 消失。
	core.Close()
	waitFor(func() bool { f := last(); return f.ErrorReason != "" }, "停服未反映")
	if f := last(); f.Snapshot == nil || !f.Snapshot.Stale {
		t.Fatalf("停服后旧数据应标非实时: %+v", f)
	}
	if desc := last().ErrorReason; !strings.Contains(desc, "未运行") {
		t.Fatalf("停服提示=%q", desc)
	}
	if _, err := client.Snapshot(t.Context()); err == nil {
		t.Fatal("停服后只读查询应报错")
	}
	if calls := readCalls(t, log); len(calls) != 0 {
		t.Fatalf("轮询在手动停服后调用了 hc: %v", calls)
	}
}
