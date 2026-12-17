package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/BurntSushi/toml"

	"deck/internal/probe"
)

// maxSocketResponse 是单条 JSON-RPC 响应的上限，防止异常服务耗尽内存。
const maxSocketResponse = 2 * 1024 * 1024

// terminalListRequest 是官方 terminal.list 的最小请求，参数与 hc ls --all 一致。
const terminalListRequest = `{"jsonrpc":"2.0","id":1,"method":"terminal.list","params":{"all":true,"labels":{}}}`

// resolveSocketPath 按 herdr-core 0.1.23 paths.rs 的优先级解析核心 Unix socket：
// HC_SOCKET > config.toml 顶层 socket > $XDG_RUNTIME_DIR/herdr-core/<session>.sock
// （或 /run/user/<uid>/herdr-core/<session>.sock）> state 目录下 <session>.sock。
// 路径值保留空格；相对路径按子进程工作目录（Host.Home）解析。
func (c *Client) resolveSocketPath() (string, error) {
	home, base, env := c.socketEnv()
	session, err := socketSession(env)
	if err != nil {
		return "", err
	}
	if raw := env["HC_SOCKET"]; raw != "" {
		return resolveHostPath(base, raw)
	}
	if home == "" {
		return "", fmt.Errorf("%w: 缺少主目录", errHCSocket)
	}
	stateHome := env["XDG_STATE_HOME"]
	if stateHome == "" {
		stateHome = filepath.Join(home, ".local", "state")
	} else if stateHome, err = resolveHostPath(base, stateHome); err != nil {
		return "", err
	}
	configHome := env["XDG_CONFIG_HOME"]
	if configHome == "" {
		configHome = filepath.Join(home, ".config")
	} else if configHome, err = resolveHostPath(base, configHome); err != nil {
		return "", err
	}
	if sock := configSocketPath(filepath.Join(configHome, "herdr-core", "config.toml")); sock != "" {
		return resolveHostPath(base, sock)
	}
	runDir := ""
	if runtimeDir := env["XDG_RUNTIME_DIR"]; runtimeDir != "" {
		resolved, err := resolveHostPath(base, runtimeDir)
		if err != nil {
			return "", err
		}
		runDir = filepath.Join(resolved, "herdr-core")
	} else if info, statErr := os.Stat(fmt.Sprintf("/run/user/%d", os.Getuid())); statErr == nil && info.IsDir() {
		runDir = fmt.Sprintf("/run/user/%d/herdr-core", os.Getuid())
	}
	if runDir != "" {
		return filepath.Join(runDir, session+".sock"), nil
	}
	stateDir := filepath.Join(stateHome, "herdr-core", session)
	return filepath.Join(stateDir, session+".sock"), nil
}

// resolveHostPath 保留路径原样；相对路径以子进程工作目录（Host.Home）为基准。
func resolveHostPath(base, p string) (string, error) {
	if p == "" || filepath.IsAbs(p) {
		return p, nil
	}
	if base == "" {
		return "", fmt.Errorf("%w: 缺少主目录", errHCSocket)
	}
	return filepath.Join(base, p), nil
}

// socketEnv 返回解析所需的 HOME、相对路径基准与隔离环境变量。注入的 Host
// 缺少 HOME/Home 时绝不回退宿主环境。
func (c *Client) socketEnv() (home, base string, env map[string]string) {
	env = map[string]string{}
	if c != nil && c.host != nil {
		for _, kv := range c.host.Env {
			if k, v, ok := strings.Cut(kv, "="); ok {
				env[k] = v
			}
		}
		home = env["HOME"]
		if home == "" {
			home = c.host.Home
		}
		base = c.host.Home
		return home, base, env
	}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	home = env["HOME"]
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	base, _ = os.Getwd()
	return home, base, env
}

// socketSession 校验 HC_SESSION：默认 default，禁止路径分隔符、跳转段与
// Unicode 控制字符。
func socketSession(env map[string]string) (string, error) {
	session := strings.TrimSpace(env["HC_SESSION"])
	if session == "" {
		return "default", nil
	}
	if session == "." || session == ".." || strings.ContainsAny(session, `/\:*?"<>|`) {
		return "", fmt.Errorf("%w: 非法会话名", errHCSocket)
	}
	for _, r := range session {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%w: 非法会话名", errHCSocket)
		}
	}
	return session, nil
}

// configSocketPath 用完整 TOML 解码读取顶层 socket 字符串；文件缺失、语法
// 错误，或任一已知字段类型/seconds 约束不符（与官方 Config 反序列化一致）时
// 整份忽略配置并返回空串，由调用方回退默认位置。未知键忽略，键名区分大小写。
func configSocketPath(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var cfg map[string]any
	if _, err := toml.Decode(string(raw), &cfg); err != nil {
		return ""
	}
	for key, value := range cfg {
		switch key {
		case "shell":
			if !isStringSlice(value) {
				return ""
			}
		case "detach_key", "headless", "socket":
			if _, ok := value.(string); !ok {
				return ""
			}
		case "notes", "restore_screen":
			if _, ok := value.(bool); !ok {
				return ""
			}
		case "wait_timeout", "history_mb", "machine_timeout":
			if _, ok := tomlNumber(value); !ok {
				return ""
			}
		case "notes_quiet", "draft_wait":
			num, ok := tomlNumber(value)
			if !ok || !validSeconds(num) {
				return ""
			}
		}
	}
	if sock, ok := cfg["socket"].(string); ok {
		return sock
	}
	return ""
}

// isStringSlice 对应 Option<Vec<String>>。
func isStringSlice(v any) bool {
	arr, ok := v.([]any)
	if !ok {
		return false
	}
	for _, elem := range arr {
		if _, ok := elem.(string); !ok {
			return false
		}
	}
	return true
}

// tomlNumber 对应 TOML 整数/浮点解码到 f64 字段（整数提升为浮点，与官方一致）。
func tomlNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case int64:
		return float64(n), true
	case int:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}

// validSeconds 对应官方 seconds 反序列化：必须有限；负数按 0 处理；正数须能
// 装入 Duration（f64 指数 >= 64 即 >= 2^64 秒会溢出）。
func validSeconds(v float64) bool {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return false
	}
	if v < 0 {
		return true
	}
	return v < math.Exp2(64)
}

type rawStatus struct {
	State string `json:"state"`
	App   string `json:"app"`
}

type rawForeground struct {
	Cwd string `json:"cwd"`
}

// rawTerminal 是官方 Terminal 的子集；展示字段从 status/foreground/argv 派生，
// 与 hc ls 的 short 投影一致。
type rawTerminal struct {
	Address    string         `json:"address"`
	Name       *string        `json:"name"`
	Argv       []string       `json:"argv"`
	Cwd        string         `json:"cwd"`
	State      string         `json:"state"`
	Status     *rawStatus     `json:"status"`
	Foreground *rawForeground `json:"foreground"`
}

func (r rawTerminal) toHCTerminal() hcTerminal {
	out := hcTerminal{
		Address: r.Address,
		Cwd:     r.Cwd,
		State:   r.State,
	}
	if r.Name != nil {
		out.Name = *r.Name
	}
	if r.Status != nil {
		out.Status = r.Status.State
		out.Agent = strings.TrimSpace(r.Status.App)
	}
	if out.Agent == "" && len(r.Argv) > 0 && r.Argv[0] != "" {
		out.Agent = filepath.Base(r.Argv[0])
	}
	if r.Foreground != nil && strings.TrimSpace(r.Foreground.Cwd) != "" {
		out.Cwd = r.Foreground.Cwd
	}
	return out
}

// snapshotSocket 通过 Unix socket 发送只读 terminal.list；超时 1.5 秒、单行响应
// 有界读取，绝不隐式启动核心。
func (c *Client) snapshotSocket(ctx context.Context) (Snapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	sockPath, err := c.resolveSocketPath()
	if err != nil {
		return Snapshot{}, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, lsTimeout)
	defer cancel()
	var dialer net.Dialer
	conn, err := dialer.DialContext(reqCtx, "unix", sockPath)
	if err != nil {
		return Snapshot{}, classifySocketError(ctx, reqCtx, err)
	}
	defer conn.Close()
	if deadline, ok := reqCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(reqCtx, func() {
		_ = conn.SetDeadline(time.Now())
	})
	defer stop()

	if _, err := conn.Write([]byte(terminalListRequest + "\n")); err != nil {
		return Snapshot{}, classifySocketError(ctx, reqCtx, err)
	}
	line, err := readBoundedLine(conn, maxSocketResponse)
	if err != nil {
		if errors.Is(err, probe.ErrLimitExceeded) {
			return Snapshot{}, err
		}
		return Snapshot{}, classifySocketError(ctx, reqCtx, err)
	}
	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(line, &envelope); err != nil {
		return Snapshot{}, fmt.Errorf("%w: %v", errHCOutput, err)
	}
	if len(envelope.Error) > 0 && string(envelope.Error) != "null" {
		return Snapshot{}, errHCService
	}
	if len(envelope.Result) == 0 || string(envelope.Result) == "null" {
		return Snapshot{}, fmt.Errorf("%w: 缺少 result", errHCOutput)
	}
	var result struct {
		Terminals []rawTerminal `json:"terminals"`
	}
	if err := json.Unmarshal(envelope.Result, &result); err != nil {
		return Snapshot{}, fmt.Errorf("%w: %v", errHCOutput, err)
	}
	if result.Terminals == nil {
		return Snapshot{}, fmt.Errorf("%w: 缺少 terminals", errHCOutput)
	}
	terminals := make([]hcTerminal, 0, len(result.Terminals))
	for _, raw := range result.Terminals {
		terminals = append(terminals, raw.toHCTerminal())
	}
	return buildSnapshot(terminals), nil
}

// readBoundedLine 读取一行 JSON，超过上限立即失败而不是继续扩容。
func readBoundedLine(conn net.Conn, limit int) ([]byte, error) {
	buf := make([]byte, 0, 4096)
	chunk := make([]byte, 32*1024)
	for {
		n, err := conn.Read(chunk)
		if n > 0 {
			buf = append(buf, chunk[:n]...)
			if idx := indexByte(buf, '\n'); idx >= 0 {
				if idx > limit {
					return nil, fmt.Errorf("%w: socket 响应过长", probe.ErrLimitExceeded)
				}
				return buf[:idx], nil
			}
			if len(buf) > limit {
				return nil, fmt.Errorf("%w: socket 响应过长", probe.ErrLimitExceeded)
			}
		}
		if err != nil {
			if len(buf) > limit {
				return nil, fmt.Errorf("%w: socket 响应过长", probe.ErrLimitExceeded)
			}
			if errors.Is(err, io.EOF) {
				if len(buf) > 0 {
					return buf, nil
				}
				return nil, fmt.Errorf("%w: 连接提前关闭", errHCSocket)
			}
			return nil, err
		}
	}
}

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}

// classifySocketError 保留上下文取消/超时与权限、未运行等分类；无法归类的错误
// 视为连接异常，绝不触发启动。
func classifySocketError(ctx, reqCtx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if reqErr := reqCtx.Err(); reqErr != nil {
		return reqErr
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		if deadline, ok := reqCtx.Deadline(); ok && !time.Now().Before(deadline) {
			return fmt.Errorf("%w: %v", context.DeadlineExceeded, err)
		}
	}
	switch {
	case errors.Is(err, syscall.ENOENT), errors.Is(err, os.ErrNotExist),
		errors.Is(err, syscall.ECONNREFUSED):
		return fmt.Errorf("%w: %w", errHCSocketNotRunning, err)
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM),
		errors.Is(err, os.ErrPermission):
		return fmt.Errorf("%w: %w", errHCSocketPermission, err)
	}
	return fmt.Errorf("%w: %w", errHCSocket, err)
}

// IsSocketNotRunning 判定只读连接失败是否属于“socket 不存在或拒绝连接”，
// 只有这类失败才允许显式启动核心。
func IsSocketNotRunning(err error) bool {
	return errors.Is(err, errHCSocketNotRunning)
}
