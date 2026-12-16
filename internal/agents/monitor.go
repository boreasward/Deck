package agents

import (
	"context"
	"errors"
	"time"
)

// Frame 是一次轮询的结果：新清单或失败原因。旧清单在断线帧中标为非实时。
type Frame struct {
	Snapshot    *Snapshot // 成功时为最新清单；失败时携带 Stale 的旧清单或为 nil
	ErrorReason string
}

// Monitor 按固定周期重新拉取完整清单，整轮限时；自启动至首次配置 hc 前
// 不发查询。
type Monitor struct {
	client   *Client
	interval time.Duration
	publish  func(Frame)
}

// NewMonitor 建立轮询器。
func NewMonitor(client *Client, interval time.Duration, publish func(Frame)) *Monitor {
	return &Monitor{client: client, interval: interval, publish: publish}
}

// Run 启动即查，然后按周期轮询；ctx 取消即退出。
func (m *Monitor) Run(ctx context.Context) {
	if m == nil || m.client == nil || m.publish == nil {
		return
	}
	var last *Snapshot
	poll := func() {
		reqCtx, cancel := context.WithTimeout(ctx, m.interval)
		snap, err := m.client.Snapshot(reqCtx)
		cancel()
		switch {
		case err == nil:
			last = &snap
			m.publish(Frame{Snapshot: last})
		default:
			if last != nil {
				stale := *last
				stale.Stale = true
				last = &stale
			}
			m.publish(Frame{Snapshot: last, ErrorReason: errText(err)})
		}
	}
	poll()
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			poll()
		}
	}
}

// errText 把轮询失败分类为可提示的文案。
func errText(err error) string {
	switch {
	case errors.Is(err, errHCPath):
		return "hc 路径无效"
	case errors.Is(err, errHCOutput):
		return "hc 输出无效"
	default:
		return "Herdr 不可达：" + err.Error()
	}
}
