package agents

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestHCSnapshotTimeoutBoundsLingeringChild 验证 AC-31：hc 超时后，即使它派生
// 的子进程仍占着输出管道，读取也在时限附近结束，界面才能按时显示超时。
func TestHCSnapshotTimeoutBoundsLingeringChild(t *testing.T) {
	hc := filepath.Join(t.TempDir(), "hc")
	if err := os.WriteFile(hc, []byte("#!/bin/sh\nsleep 8\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	start := time.Now()
	if _, err := New(hc).Snapshot(ctx); err == nil {
		t.Fatal("超时后应返回失败")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("超时后仍在等待 hc 的子进程：%s", elapsed)
	}
}
