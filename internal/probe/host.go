package probe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Host 描述一次本机程序查找与执行的环境：用户主目录、候选目录和子进程环境。
// 所有方法使用值接收者，测试可直接构造 Host 指定隔离目录，不访问宿主机程序。
type Host struct {
	Home string
	Dirs []string
	Env  []string
}

const (
	hostVersionTimeout = 3 * time.Second
	hostWaitDelay      = 200 * time.Millisecond
	maxCommandOutput   = 2 * 1024 * 1024
	maxVersionOutput   = 8 * 1024
)

// standardBinDirs 是 Finder 启动时补齐的标准可执行目录。
var standardBinDirs = []string{
	"/opt/homebrew/bin",
	"/usr/local/bin",
	"/usr/bin",
	"/bin",
	"/usr/sbin",
	"/sbin",
}

// 查找与执行失败分类。
var (
	// ErrBadFormat 表示命令输出或本机配置格式无法识别。
	ErrBadFormat = errors.New("输出格式无法识别")
	// ErrUnknownKind 表示请求了不支持的运行时类型。
	ErrUnknownKind = errors.New("不支持的运行时")
	// ErrNoHome 表示未提供可用的用户主目录。
	ErrNoHome = errors.New("无法确定用户主目录")
	// ErrUnknownProgram 表示请求的不是内置程序名。
	ErrUnknownProgram = errors.New("未知程序名")
)

// NewHost 从进程环境构造 Host：取环境 PATH 中的绝对目录，依次追加
// ~/.local/bin、/opt/homebrew/bin、/usr/local/bin 及系统标准目录并去重；
// 子进程环境保留原条目，PATH 替换为这组目录。
func NewHost(home string, env []string) Host {
	dirs := buildSearchDirs(home, envValue(env, "PATH"))
	kept := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && k == "PATH" {
			continue
		}
		kept = append(kept, kv)
	}
	kept = append(kept, "PATH="+strings.Join(dirs, string(os.PathListSeparator)))
	return Host{Home: home, Dirs: dirs, Env: kept}
}

// Resolve 返回 name 或 explicit 指向的稳定可执行入口。explicit 非空时只接受
// 绝对路径且不回落自动发现；否则只在内置名与隔离目录中查找。
func (h Host) Resolve(name, explicit string) (string, error) {
	if explicit != "" {
		if !filepath.IsAbs(explicit) {
			return "", fmt.Errorf("%w: %s", ErrProbeNotAbs, explicit)
		}
		if err := checkExecutableFile(explicit); err != nil {
			return "", err
		}
		return explicit, nil
	}
	if !isBuiltinName(name) {
		return "", fmt.Errorf("%w: %s", ErrUnknownProgram, name)
	}
	var notExec, missing error
	for _, dir := range h.searchDirs() {
		candidate := filepath.Join(dir, name)
		err := checkExecutableFile(candidate)
		if err == nil {
			return candidate, nil
		}
		switch {
		case errors.Is(err, ErrNotExecutable):
			if notExec == nil {
				notExec = err
			}
		case errors.Is(err, ErrMissing):
			if missing == nil {
				missing = err
			}
		}
	}
	if notExec != nil {
		return "", notExec
	}
	if missing != nil {
		return "", missing
	}
	return "", fmt.Errorf("%w: %s", ErrMissing, name)
}

// Run 执行绝对路径 path 和固定参数，工作目录为用户主目录。非零退出时仍返回
// 受限 stdout 与带退出码的分类错误；超时、输出超限与启动失败不泄露原始输出。
func (h Host) Run(ctx context.Context, path string, args ...string) ([]byte, error) {
	if err := checkExecutableFile(path); err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	buf := &limitedBuffer{limit: maxCommandOutput, onExceed: cancel}
	cmd := exec.CommandContext(runCtx, path, args...)
	// 超时只结束程序本身；它派生的子进程若仍占着输出管道，最多再等这一小段。
	cmd.WaitDelay = hostWaitDelay
	cmd.Stdout = buf
	cmd.Stderr = io.Discard
	cmd.Env = h.childEnv()
	if h.Home != "" {
		cmd.Dir = h.Home
	}
	err := cmd.Run()
	if buf.overLimit() {
		return nil, fmt.Errorf("%w", ErrLimitExceeded)
	}
	out := buf.bytes()
	if ctxErr := ctx.Err(); ctxErr != nil {
		if errors.Is(ctxErr, context.DeadlineExceeded) {
			return out, fmt.Errorf("%w: %w", ErrTimeout, context.DeadlineExceeded)
		}
		return out, fmt.Errorf("命令已取消: %w", ctxErr)
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return out, fmt.Errorf("%w（退出码 %d）: %w", ErrExitFailed, exitErr.ExitCode(), exitErr)
		}
		if errors.Is(err, exec.ErrWaitDelay) {
			return out, fmt.Errorf("%w: %w", ErrTimeout, exec.ErrWaitDelay)
		}
		// 启动失败（解释器缺失、权限变化等）不携带原始输出或参数。
		return out, fmt.Errorf("%w", ErrNotExecutable)
	}
	return out, nil
}

// Version 以 3 秒时限执行 path --version 并解析版本号。
func (h Host) Version(ctx context.Context, path string) (Version, error) {
	if !filepath.IsAbs(path) {
		return Version{}, fmt.Errorf("%w: %s", ErrProbeNotAbs, path)
	}
	cctx, cancel := context.WithTimeout(ctx, hostVersionTimeout)
	defer cancel()
	out, err := h.Run(cctx, path, "--version")
	if err != nil {
		return Version{Path: path}, err
	}
	version, err := parseVersionText(out)
	if err != nil {
		return Version{Path: path}, err
	}
	return Version{Path: path, Version: version}, nil
}

// ExitCode 返回错误链中非零退出的退出码；没有时返回 -1。
func ExitCode(err error) int {
	if err == nil {
		return -1
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	var coded interface{ ExitCode() int }
	if errors.As(err, &coded) {
		return coded.ExitCode()
	}
	return -1
}

func parseVersionText(out []byte) (string, error) {
	if len(out) > maxVersionOutput {
		return "", fmt.Errorf("%w", ErrLimitExceeded)
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return "", fmt.Errorf("%w", ErrEmptyResult)
	}
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	version := text
	if fields := strings.Fields(text); len(fields) > 1 {
		for j := len(fields) - 1; j >= 0; j-- {
			if strings.ContainsAny(fields[j], "0123456789") {
				version = fields[j]
				break
			}
		}
	}
	return version, nil
}

func isBuiltinName(name string) bool {
	switch name {
	case "pi", "claude", "hc":
		return true
	}
	return false
}

func checkExecutableFile(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%w: %s", ErrProbeNotAbs, path)
	}
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: %s", ErrMissing, path)
		}
		return fmt.Errorf("检查 %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		// 允许软链，但以目标是否为可执行普通文件为准。
		info, err = os.Stat(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("%w: %s（软链目标缺失）", ErrMissing, path)
			}
			return fmt.Errorf("检查 %s: %w", path, err)
		}
	}
	if info.IsDir() {
		return fmt.Errorf("%w: %s 是目录", ErrNotExecutable, path)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: %s 不是普通文件", ErrNotExecutable, path)
	}
	if info.Mode()&0o111 == 0 {
		return fmt.Errorf("%w: %s", ErrNotExecutable, path)
	}
	return nil
}

// searchDirs 返回过滤、去重后的候选目录。手建 Host 指定了 Dirs 时只使用这些
// 目录；否则由 Home 与 Env 的 PATH 推导，绝不读取宿主进程环境。
func (h Host) searchDirs() []string {
	if len(h.Dirs) > 0 {
		return absoluteUnique(h.Dirs)
	}
	return buildSearchDirs(h.Home, envValue(h.Env, "PATH"))
}

func buildSearchDirs(home, pathValue string) []string {
	dirs := make([]string, 0, 8)
	for _, entry := range strings.Split(pathValue, string(os.PathListSeparator)) {
		if entry == "" || !filepath.IsAbs(entry) {
			continue
		}
		dirs = appendUniqueDir(dirs, filepath.Clean(entry))
	}
	if home != "" && filepath.IsAbs(home) {
		dirs = appendUniqueDir(dirs, filepath.Join(home, ".local", "bin"))
	}
	for _, dir := range standardBinDirs {
		dirs = appendUniqueDir(dirs, dir)
	}
	return dirs
}

func absoluteUnique(dirs []string) []string {
	out := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		out = appendUniqueDir(out, filepath.Clean(dir))
	}
	return out
}

func appendUniqueDir(dirs []string, dir string) []string {
	for _, existing := range dirs {
		if existing == dir {
			return dirs
		}
	}
	return append(dirs, dir)
}

func envValue(env []string, key string) string {
	value := ""
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok && k == key {
			value = v
		}
	}
	return value
}

func (h Host) getenv(key string) string { return envValue(h.Env, key) }

func (h Host) childEnv() []string {
	env := make([]string, 0, len(h.Env)+2)
	hasHome := false
	for _, kv := range h.Env {
		k, _, ok := strings.Cut(kv, "=")
		if ok && k == "PATH" {
			continue
		}
		if ok && k == "HOME" {
			hasHome = true
		}
		env = append(env, kv)
	}
	env = append(env, "PATH="+strings.Join(h.searchDirs(), string(os.PathListSeparator)))
	if !hasHome && h.Home != "" {
		env = append(env, "HOME="+h.Home)
	}
	return env
}

// limitedBuffer 收集受限输出；超限后标记并触发取消，使子进程尽快结束。
type limitedBuffer struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	limit    int
	exceeded bool
	onExceed func()
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	if b.exceeded {
		b.mu.Unlock()
		return len(p), nil
	}
	remaining := b.limit - b.buf.Len()
	if len(p) > remaining {
		if remaining > 0 {
			b.buf.Write(p[:remaining])
		}
		b.exceeded = true
		b.mu.Unlock()
		if b.onExceed != nil {
			b.onExceed()
		}
		return len(p), nil
	}
	b.buf.Write(p)
	b.mu.Unlock()
	return len(p), nil
}

func (b *limitedBuffer) overLimit() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.exceeded
}

func (b *limitedBuffer) bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]byte, b.buf.Len())
	copy(out, b.buf.Bytes())
	return out
}
