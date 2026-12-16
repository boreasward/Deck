package view

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deck/internal/settings"
	"deck/internal/workspace"
)

// TestSaveFailureKeepsResult 验证 AC-31/32/34 的保存失败呈现（R8 伴随）：
// 设置存储未接入（保存失败）时，hc 连接成功、笔记库校验通过、SQLite 可用
// 的业务结果仍应显示，并附加保存失败原因，而不是被保存错误整个取代。
func TestSaveFailureKeepsResult(t *testing.T) {
	sh := NewShell(settings.Config{})
	// 不调用 AttachStore：updateConfig 返回「设置存储未接入」，模拟保存失败。
	s := workspace.NewSession()
	sh.AttachSession(s)
	t.Cleanup(sh.Close)

	// hc：连接成功但保存失败——显示已连接与 Agent 数，附保存原因。
	hc := filepath.Join(t.TempDir(), "hc.sh")
	if err := os.WriteFile(hc, []byte("#!/bin/sh\nprintf '{\"terminals\":[],\"machines\":[]}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	sh.CheckAndSaveHC(hc)
	// 无窗口上下文时回填排队到 pendingPosts；轮询等待后台探针完成。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && sh.pendingCount() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	sh.DrainPosts()
	status := sh.HCStatus()
	if !strings.Contains(status, "已连接，0 个 Agent") {
		t.Errorf("保存失败时丢失连接结果: %q", status)
	}
	if !strings.Contains(status, "未能保存") {
		t.Errorf("未提示保存失败: %q", status)
	}
	if store := sh.Config().HCPath; store == hc {
		t.Errorf("保存失败却已写入配置: %q", store)
	}

	// 笔记库：校验通过但保存失败——显示校验通过，附保存原因。
	vault := testVault(t)
	sh.ApplyVault(vault)
	status = sh.VaultStatus()
	if !strings.Contains(status, "校验通过") || !strings.Contains(status, vault) {
		t.Errorf("保存失败时丢失校验结果: %q", status)
	}
	if !strings.Contains(status, "未能保存") {
		t.Errorf("未提示保存失败: %q", status)
	}

	// SQLite：检查可用但保存失败——返回 nil（非检查失败），显示可用并附保存原因。
	db := filepath.Join(t.TempDir(), "deck.db")
	if err := sh.CheckAndSaveSQLite(db, true); err != nil {
		t.Fatalf("检查可用时不应报错: %v", err)
	}
	status = sh.SQLiteStatus()
	if !strings.Contains(status, "可用："+db) {
		t.Errorf("保存失败时丢失可用结果: %q", status)
	}
	if !strings.Contains(status, "未能保存") {
		t.Errorf("未提示保存失败: %q", status)
	}
}
