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

// Client 执行指定绝对路径的 hc。
type Client struct {
	HCPath string
}

// New 建立客户端。
func New(hcPath string) *Client { return &Client{HCPath: hcPath} }

type hcTerminal struct {
	Address string `json:"address"`
	Name    string `json:"name"`
	Agent   string `json:"agent"`
	Cwd     string `json:"cwd"`
	Status  string `json:"status"`
	State   string `json:"state"`
}

type hcListing struct {
	Terminals      []hcTerminal `json:"terminals"`
	Machines       []any        `json:"machines"`
	HiddenFinished bool         `json:"hidden_finished"`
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

// Snapshot 执行 hc ls --all --json 并解析展示字段。
func (c *Client) Snapshot(ctx context.Context) (Snapshot, error) {
	if c == nil || c.HCPath == "" {
		return Snapshot{}, errHCPath
	}
	cmd := exec.CommandContext(ctx, c.HCPath, "ls", "--all", "--json")
	// 超时只结束 hc 本身；它派生的子进程若仍占着输出管道，最多再等这一小段。
	cmd.WaitDelay = 200 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return Snapshot{}, fmt.Errorf("hc ls: %w", err)
	}
	var listing hcListing
	if err := json.Unmarshal(out, &listing); err != nil {
		return Snapshot{}, fmt.Errorf("%w: %v", errHCOutput, err)
	}
	snap := Snapshot{Connected: true}
	for _, t := range listing.Terminals {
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
	return snap, nil
}

// 可分类的失败：路径与输出。
var errHCPath = errors.New("hc path")
var errHCOutput = errors.New("hc output")
