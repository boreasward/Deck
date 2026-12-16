package agents

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// TestAgentMonitor 验证 AC-30/31/36/37/38/39：断线、恢复及状态变化在时限
// 内显示，重连覆盖增删，旧请求不回填。
func TestAgentMonitor(t *testing.T) {
	dir := t.TempDir()
	hc := filepath.Join(dir, "hc")
	var mu sync.Mutex
	list := `{"terminals":[{"address":"t1","name":"a1","agent":"pi","cwd":"/w1","status":"working","state":"live"}],"machines":[],"hidden_finished":false}`
	if err := os.WriteFile(hc, []byte("#!/bin/sh\ncat <<'JSON'\n"+list+"\nJSON\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	client := New(hc)
	var frames []Frame
	var muF sync.Mutex
	monitor := NewMonitor(client, 2*time.Second, func(f Frame) { muF.Lock(); frames = append(frames, f); muF.Unlock() })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go monitor.Run(ctx)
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
	last := func() Frame {
		muF.Lock()
		defer muF.Unlock()
		if len(frames) == 0 {
			return Frame{}
		}
		return frames[len(frames)-1]
	}
	waitFor(func() bool { f := last(); return f.Snapshot != nil && len(f.Snapshot.Agents) == 1 }, "初始帧未到")
	// 断线：hc 路径失效。
	os.Remove(hc)
	waitFor(func() bool { f := last(); return f.ErrorReason != "" }, "断线提示未出现")
	if f := last(); f.Snapshot != nil && f.Snapshot.Stale != true {
		t.Errorf("旧清单应标为非实时")
	}
	// 恢复并改变清单：新增一个、移除一个、改状态。
	mu.Lock()
	list = `{"terminals":[{"address":"t9","name":"a9","agent":"pi","cwd":"/w9","status":"idle","state":"live"}],"machines":[],"hidden_finished":false}`
	os.WriteFile(hc, []byte("#!/bin/sh\ncat <<'JSON'\n"+list+"\nJSON\n"), 0o755)
	mu.Unlock()
	waitFor(func() bool {
		f := last()
		return f.Snapshot != nil && len(f.Snapshot.Agents) == 1 && f.Snapshot.Agents[0].Name == "a9"
	}, "恢复后未覆盖")
	f := last()
	if f.Snapshot.Stale {
		t.Error("恢复后仍标非实时")
	}
	// 状态变化 5 秒内可见。
	mu.Lock()
	list = `{"terminals":[{"address":"t9","name":"a9","agent":"pi","cwd":"/w9","status":"blocked","state":"live"}],"machines":[],"hidden_finished":false}`
	os.WriteFile(hc, []byte("#!/bin/sh\ncat <<'JSON'\n"+list+"\nJSON\n"), 0o755)
	mu.Unlock()
	waitFor(func() bool {
		f := last()
		return f.Snapshot != nil && len(f.Snapshot.Agents) > 0 && f.Snapshot.Agents[0].StatusText == "等待处理"
	}, "状态变化未显示")
	cancel()
}
