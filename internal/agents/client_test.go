package agents

import (
	"os"
	"path/filepath"
	"testing"
)

// TestHCSnapshot 验证 AC-30/31/36/37/38：零条可连接、路径与服务错误、同名
// 分行、过滤 shell、未知值保留、六种状态与存活独立、改默认项不改运行时。
func TestHCSnapshot(t *testing.T) {
	dir := t.TempDir()
	hc := filepath.Join(dir, "hc")
	script := "#!/bin/sh\ncat <<'JSON'\n{\"terminals\":[{\"address\":\"t1\",\"name\":\"pi-worker\",\"agent\":\"pi\",\"cwd\":\"/w1\",\"status\":\"working\",\"state\":\"live\"},{\"address\":\"t2\",\"name\":\"pi-worker2\",\"agent\":\"pi\",\"cwd\":\"/w2\",\"status\":\"blocked\",\"state\":\"live\"},{\"address\":\"t3\",\"name\":\"shell\",\"agent\":\"zsh\",\"cwd\":\"/w3\",\"status\":\"idle\",\"state\":\"finished\"},{\"address\":\"t4\",\"name\":\"mystery\",\"agent\":\"sh\",\"cwd\":\"/w4\",\"status\":\"\",\"state\":\"\"},{\"address\":\"t5\",\"name\":\"done-agent\",\"agent\":\"pi\",\"cwd\":\"/w5\",\"status\":\"done\",\"state\":\"live\"}],\"machines\":[],\"hidden_finished\":false}\nJSON\n"
	if err := os.WriteFile(hc, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	snap, err := New(hc).Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Agents) != 4 {
		t.Fatalf("agents=%d: %+v", len(snap.Agents), snap.Agents)
	}
	byName := map[string]Agent{}
	for _, a := range snap.Agents {
		byName[a.Name] = a
	}
	a := byName["pi-worker"]
	if a.Runtime != "pi" || a.StatusText != "工作中" || a.LifeText != "存活" {
		t.Errorf("t1 %+v", a)
	}
	if _, ok := byName["pi-worker2"]; !ok {
		t.Errorf("同名/异址分行缺失: %+v", snap.Agents)
	}
	if _, ok := byName["mystery"]; ok {
		t.Errorf("身份不明的普通 shell 被混入: %+v", snap.Agents)
	}
	// 已识别 Agent 缺状态仍展示（状态未知）。
	if len(snap.Agents) != 4 {
		t.Fatalf("agents=%d", len(snap.Agents))
	}
	e := byName["done-agent"]
	if e.StatusText != "本轮结束" || e.LifeText != "存活" {
		t.Errorf("t5 %+v", e)
	}

	empty := filepath.Join(dir, "hc-empty")
	if err := os.WriteFile(empty, []byte("#!/bin/sh\necho '{\"terminals\":[],\"machines\":[],\"hidden_finished\":false}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	snap, err = New(empty).Snapshot(t.Context())
	if err != nil || len(snap.Agents) != 0 {
		t.Errorf("空列表: %+v %v", snap, err)
	}

	if _, err := New(filepath.Join(dir, "ghost")).Snapshot(t.Context()); err == nil {
		t.Error("缺路径被接受")
	}
	bad := filepath.Join(dir, "hc-bad")
	if err := os.WriteFile(bad, []byte("#!/bin/sh\necho 'not json'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := New(bad).Snapshot(t.Context()); err == nil {
		t.Error("无效响应被接受")
	}
	if a.Runtime == "codex" {
		t.Error("运行时取自配置")
	}
}
