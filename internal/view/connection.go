package view

import (
	"context"
	"fmt"
	"time"

	"deck/internal/agents"
	"deck/internal/settings"
)

// hcTimeout 是一次 hc 连接检查的限时。
const hcTimeout = 5 * time.Second

// CheckAndSaveHC 用输入的路径测试 hc 连接，成功时保存到设置并显示
// 已连接的 Agent 数；失败显示原因，不改变已保存的路径。
func (s *Shell) CheckAndSaveHC(path string) {
	if path == "" {
		s.hcStatus.Set("hc 路径无效")
		return
	}
	s.hcStatus.Set("连接中…")
	uictx := s.captureContext()
	go func() {
		ctx, cancel := context.WithTimeout(s.ctx, hcTimeout)
		snap, err := agents.New(path).Snapshot(ctx)
		cancel()
		if s.ctx.Err() != nil || s.closed.Load() {
			return
		}
		s.post(uictx, func() { s.applyHCResult(path, snap, err) })
	}()
}

// applyHCResult 回填一次 hc 检查结果：失败显示原因且不保存；成功显示
// 已连接与 Agent 数并保存路径，保存失败时附加原因，不吞掉连接结果。
func (s *Shell) applyHCResult(path string, snap agents.Snapshot, err error) {
	if err != nil {
		s.hcStatus.Set("hc 路径无效：" + err.Error())
		return
	}
	count := 0
	if snap.Agents != nil {
		count = len(snap.Agents)
	}
	status := fmt.Sprintf("已连接，%d 个 Agent", count)
	if err := s.updateConfig(func(c *settings.Config) error {
		c.HCPath = path
		return nil
	}); err != nil {
		status += "；未能保存：" + err.Error()
	}
	s.hcStatus.Set(status)
}

// HCStatus 返回 hc 连接状态文案（测试用）。
func (s *Shell) HCStatus() string { return s.hcStatus.Get() }
