// Package agents 是只读的 hc 客户端与轮询：解析 Agent 身份、实际运行时与
// 状态，不展示或记录屏幕、参数和对话。
package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"deck/internal/probe"
)

// Agent 是一个终端里的 Agent 展示行。
type Agent struct {
	Address    string // 完整终端地址（含机器前缀）
	Name       string
	Runtime    string // 实际运行时；缺失为未知
	Cwd        string
	StatusText string // 工作中/等待处理/异常/空闲/本轮结束/状态未知
	LifeText   string // 存活/已退出/未知
}

// Snapshot 是一次完整清单。Stale 表示这份清单来自断线前，不再实时。
type Snapshot struct {
	Agents      []Agent
	Connected   bool
	Stale       bool
	ErrorReason string
}

// Client 执行指定绝对路径的 hc；启用 ReadOnlySocket 后清单读取改走核心的
// Unix socket（只读 terminal.list），不通过会隐式启动核心的 CLI。
type Client struct {
	HCPath   string
	host     *probe.Host
	clock    serviceClock
	readOnly bool
}

// New 建立客户端。
func New(hcPath string) *Client { return &Client{HCPath: hcPath} }

// NewWithHost 使用受隔离的 probe.Host 执行 hc；所有命令经 Host.Run 限时运行，
// 工作目录为用户主目录，不读取用户 shell 配置。
func NewWithHost(hcPath string, host probe.Host) *Client {
	h := host
	return &Client{HCPath: hcPath, host: &h}
}

// ReadOnlySocket 启用 Unix socket 只读模式：快照与状态检查只发送 terminal.list
// 查询，不调用会隐式启动核心的 hc CLI；只有显式启动时才执行 server start。
func (c *Client) ReadOnlySocket() *Client {
	if c == nil {
		return nil
	}
	c.readOnly = true
	return c
}

// run 执行固定参数并应用调用方给出的时限；错误保留归类信息、不泄露输出。
func (c *Client) run(ctx context.Context, args ...string) ([]byte, error) {
	if c == nil || c.HCPath == "" {
		return nil, errHCPath
	}
	if c.host != nil {
		out, err := c.host.Run(ctx, c.HCPath, args...)
		if err != nil {
			return out, normalizeRunError(ctx, err)
		}
		return out, nil
	}
	cmd := exec.CommandContext(ctx, c.HCPath, args...)
	cmd.WaitDelay = 200 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return out, normalizeRunError(ctx, err)
	}
	return out, nil
}

// normalizeRunError 把上下文超时/取消归一为可分类错误，同时保留底层分类。
func normalizeRunError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		if errors.Is(ctxErr, context.DeadlineExceeded) {
			return fmt.Errorf("%w: %w", context.DeadlineExceeded, err)
		}
		return ctxErr
	}
	return err
}

// runError 区分调用方取消与内部时限；操作名前缀只用于文案定位。
func runError(op string, parent, reqCtx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if parentErr := parent.Err(); parentErr != nil && errors.Is(parentErr, context.Canceled) {
		return parentErr
	}
	if errors.Is(reqCtx.Err(), context.DeadlineExceeded) && !errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("%w: %w", context.DeadlineExceeded, err)
	}
	return fmt.Errorf("%s: %w", op, err)
}

type hcTerminal struct {
	Address string `json:"address"`
	Name    string `json:"name"`
	Agent   string `json:"agent"`
	Cwd     string `json:"cwd"`
	Status  string `json:"status"`
	State   string `json:"state"`
}

type hcListing struct {
	Terminals []hcTerminal `json:"terminals"`
	Machines  []any        `json:"machines"`
}

// statusText 把 hc 状态映射为展示文案。
func statusText(status string) string {
	switch status {
	case "working":
		return "工作中"
	case "blocked":
		return "等待处理"
	case "error":
		return "异常"
	case "idle":
		return "空闲"
	case "done":
		return "本轮结束"
	default:
		return "状态未知"
	}
}

// lifeText 只用 state 映射存活情况。
func lifeText(state string) string {
	switch state {
	case "live":
		return "存活"
	case "finished":
		return "已退出"
	default:
		return "未知"
	}
}

// isAgent 判定一个终端是否可算 Agent：明确状态报告、已知 Agent 程序或
// 明确的 agent 模板均可作身份依据；普通 shell（zsh/sh）不混入。
func isAgent(t hcTerminal) bool {
	agent := strings.TrimSpace(t.Agent)
	switch strings.ToLower(agent) {
	case "", "zsh", "sh", "bash", "fish":
		// 仅有进程名且身份不明：不混入。
		return strings.TrimSpace(t.Status) != ""
	}
	return true
}

// Snapshot 读取完整清单：默认执行 hc ls --all --json，只读 socket 模式发送
// terminal.list JSON-RPC；两者均限时 1.5 秒并映射为同一展示结构。
func (c *Client) Snapshot(ctx context.Context) (Snapshot, error) {
	if c == nil {
		return Snapshot{}, errHCPath
	}
	if c.readOnly {
		return c.snapshotSocket(ctx)
	}
	if c.HCPath == "" {
		return Snapshot{}, errHCPath
	}
	reqCtx, cancel := context.WithTimeout(ctx, lsTimeout)
	defer cancel()
	out, err := c.run(reqCtx, "ls", "--all", "--json")
	if err != nil {
		return Snapshot{}, runError("hc ls", ctx, reqCtx, err)
	}
	var listing hcListing
	if err := json.Unmarshal(out, &listing); err != nil {
		return Snapshot{}, fmt.Errorf("%w: %v", errHCOutput, err)
	}
	return buildSnapshot(listing.Terminals), nil
}

// buildSnapshot 把 CLI 或 socket 归一后的终端列表转成展示快照。
func buildSnapshot(terminals []hcTerminal) Snapshot {
	snap := Snapshot{Connected: true}
	for _, t := range terminals {
		if !isAgent(t) {
			continue
		}
		runtime := strings.TrimSpace(t.Agent)
		if runtime == "" {
			runtime = "未知"
		}
		snap.Agents = append(snap.Agents, Agent{
			Address:    t.Address,
			Name:       t.Name,
			Runtime:    runtime,
			Cwd:        t.Cwd,
			StatusText: statusText(t.Status),
			LifeText:   lifeText(t.State),
		})
	}
	return snap
}

// 可分类的失败：路径、输出、服务状态与只读 socket。
var errHCPath = errors.New("hc path")
var errHCOutput = errors.New("hc output")
var errHCUnknown = errors.New("hc service state unknown")
var errHCService = errors.New("hc service error")
var errHCSocket = errors.New("hc socket")
var errHCSocketNotRunning = errors.New("hc socket not running")
var errHCSocketPermission = errors.New("hc socket permission")
