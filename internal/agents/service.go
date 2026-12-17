package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ServiceState 是对 hc 核心服务状态的判定。
//
// 契约核实（hc 0.1.23，官方源 herdrdev/herdr-core v0.1.23）：
//   - cli.rs 的 `hc server status --json` 在 Unix（platform::unix::status_may_start_core()
//     返回 true）走 connect_or_start：核心已停止时 hc 自己会把它启动，成功输出
//     StatusResult JSON（core 对象含非空 id、name）并以 0 退出；Windows 不自动
//     启动但同样只返回 kind=unavailable。
//   - StatusResult 的 schema 要求 core 为非空 CoreInfo，不存在“明确停服”的状态
//     响应。
//
// 因此只读 socket 模式下以 terminal.list 成功为 Running；CLI 模式下只有带有效
// core 对象的退出 0 响应才判为 Running，其余一律归入 Unknown，绝不据此调用
// Start。生产装配使用 ReadOnlySocket，CLI 模式供模拟测试与兼容路径使用。
type ServiceState int

const (
	Unknown ServiceState = iota
	Running
)

func (s ServiceState) String() string {
	switch s {
	case Running:
		return "running"
	default:
		return "unknown"
	}
}

const (
	statusTimeout      = 3 * time.Second
	startTimeout       = 5 * time.Second
	lsTimeout          = 1500 * time.Millisecond
	verifyTimeout      = 5 * time.Second
	verifyPollInterval = 100 * time.Millisecond
)

// startRetryDelays 是启动失败后的退避间隔：首次尝试后最多另试三次。
var startRetryDelays = []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second}

// serviceClock 让测试用可推进的虚拟时钟验证退避和连接等待。
type serviceClock interface {
	Now() time.Time
	Sleep(ctx context.Context, d time.Duration) error
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

func (realClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Status 判定核心服务状态：只读 socket 模式仅询问 terminal.list，不调用 hc；
// CLI 模式执行 hc server status --json 并归类服务状态，限时 3 秒。
func (c *Client) Status(ctx context.Context) (ServiceState, error) {
	if c == nil {
		return Unknown, errHCPath
	}
	if c.readOnly {
		if _, err := c.Snapshot(ctx); err != nil {
			return Unknown, err
		}
		return Running, nil
	}
	if c.HCPath == "" {
		return Unknown, errHCPath
	}
	reqCtx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	out, err := c.run(reqCtx, "server", "status", "--json")
	if err != nil {
		return Unknown, runError("hc status", ctx, reqCtx, err)
	}
	var envelope struct {
		Core json.RawMessage `json:"core"`
	}
	if err := json.Unmarshal(out, &envelope); err != nil {
		return Unknown, fmt.Errorf("%w: %v", errHCOutput, err)
	}
	var core struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if len(envelope.Core) == 0 || json.Unmarshal(envelope.Core, &core) != nil ||
		strings.TrimSpace(core.ID) == "" || strings.TrimSpace(core.Name) == "" {
		return Unknown, fmt.Errorf("%w: 缺少运行中的 core", errHCUnknown)
	}
	return Running, nil
}

// Start 执行官方幂等的 hc server start --json 启动核心（运行中时直接成功返回）。
// 命令限时 5 秒；连接结果由 Ensure 在启动命令结束后另行验证。
func (c *Client) Start(ctx context.Context) error {
	if c == nil || c.HCPath == "" {
		return errHCPath
	}
	reqCtx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	if _, err := c.run(reqCtx, "server", "start", "--json"); err != nil {
		return runError("hc server start", ctx, reqCtx, err)
	}
	return nil
}

// Ensure 确认 Herdr 可用并完成必要的显式启动：
//   - 只读 socket 模式：先只读 terminal.list，成功直接复用；仅当 socket 不存在
//     或拒绝连接时才调用幂等 server start 并在启动后重新验证；权限、超时、
//     无效响应、服务错误等一律不触发启动。失败按 2s/5s/15s 有限退避重试。
//   - CLI 模式（模拟测试与兼容路径）：直接调用 server start，再以只读 ls 验证。
//
// 调用方负责按路径合并并发启动、在退出或切换 hc 时取消 ctx，以及此后的周期轮询。
func (c *Client) Ensure(ctx context.Context) error {
	if c == nil {
		return errHCPath
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.readOnly {
		return c.ensureSocket(ctx)
	}
	if c.HCPath == "" {
		return errHCPath
	}
	return c.ensureCLI(ctx)
}

func (c *Client) ensureCLI(ctx context.Context) error {
	var lastErr error
	for attempt := 0; attempt <= len(startRetryDelays); attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		startErr := c.Start(ctx)
		if err := ctx.Err(); err != nil {
			return err
		}
		verifyErr := c.waitForList(ctx)
		if verifyErr == nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if startErr != nil {
			lastErr = startErr
		} else {
			lastErr = verifyErr
		}
		if attempt == len(startRetryDelays) {
			break
		}
		if err := c.sleep(ctx, startRetryDelays[attempt]); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return err
		}
	}
	if lastErr == nil {
		lastErr = errHCUnknown
	}
	return fmt.Errorf("Herdr 启动失败：%w", lastErr)
}

func (c *Client) ensureSocket(ctx context.Context) error {
	var lastErr error
	for attempt := 0; attempt <= len(startRetryDelays); attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := c.Snapshot(ctx)
		if err == nil {
			return nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if !IsSocketNotRunning(err) {
			return err
		}
		startErr := c.Start(ctx)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		verifyErr := c.waitForListSocket(ctx)
		if verifyErr == nil {
			return nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if !IsSocketNotRunning(verifyErr) {
			return verifyErr
		}
		if startErr != nil {
			lastErr = startErr
		} else {
			lastErr = verifyErr
		}
		if attempt == len(startRetryDelays) {
			break
		}
		if err := c.sleep(ctx, startRetryDelays[attempt]); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return err
		}
	}
	if lastErr == nil {
		lastErr = errHCSocketNotRunning
	}
	return fmt.Errorf("Herdr 启动失败：%w", lastErr)
}

// waitForList 在启动命令结束后最多等待 5 秒验证只读列表成功，覆盖其他
// 进程已抢先启动核心的情形。
func (c *Client) waitForList(ctx context.Context) error {
	clock := c.clockOrReal()
	deadline := clock.Now().Add(verifyTimeout)
	var lastErr error
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := c.Snapshot(ctx); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		now := clock.Now()
		if !now.Before(deadline) {
			if lastErr == nil {
				lastErr = errHCUnknown
			}
			return lastErr
		}
		wait := verifyPollInterval
		if remain := deadline.Sub(now); remain < wait {
			wait = remain
		}
		if err := clock.Sleep(ctx, wait); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return err
		}
	}
}

// waitForListSocket 与 waitForList 类似，但仅对“未运行”类失败继续轮询；
// 权限、超时、无效响应等未知错误立即返回，避免错误地再次启动。
func (c *Client) waitForListSocket(ctx context.Context) error {
	clock := c.clockOrReal()
	deadline := clock.Now().Add(verifyTimeout)
	var lastErr error
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := c.Snapshot(ctx); err == nil {
			return nil
		} else {
			lastErr = err
			if !IsSocketNotRunning(err) {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		now := clock.Now()
		if !now.Before(deadline) {
			return lastErr
		}
		wait := verifyPollInterval
		if remain := deadline.Sub(now); remain < wait {
			wait = remain
		}
		if err := clock.Sleep(ctx, wait); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return err
		}
	}
}

func (c *Client) clockOrReal() serviceClock {
	if c != nil && c.clock != nil {
		return c.clock
	}
	return realClock{}
}

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	return c.clockOrReal().Sleep(ctx, d)
}
