package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func fixtureVaults(t *testing.T, count int) []string {
	t.Helper()
	var out []string
	for i := 1; i <= count; i++ {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{"01-journal/daily", ".obsidian", "templates"} {
			if err := os.MkdirAll(filepath.Join(dir, p), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		fixtureWrite(t, dir, ".obsidian/daily-notes.json", `{"folder":"01-journal/daily","template":"templates/daily"}`)
		fixtureWrite(t, dir, "templates/daily.md", "\n## Herdr Todos\n")
		out = append(out, dir)
	}
	return out
}

func fixtureWrite(t *testing.T, dir, path, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestSwitchVault 验证 AC-33：授权 A 后切到 B，旧队列、授权失效，B 单独
// 授权；失效路径不影响另两项。
func TestSwitchVault(t *testing.T) {
	vaults := fixtureVaults(t, 2)
	s := NewSession()
	if err := s.Switch(vaults[0]); err != nil {
		t.Fatal(err)
	}
	s.Authorize()
	if !s.Authorized {
		t.Fatal("授权未生效")
	}
	if err := s.Switch(vaults[1]); err != nil {
		t.Fatal(err)
	}
	if s.Authorized {
		t.Error("切库后旧授权未失效")
	}
	if s.root.Path != vaults[1] {
		t.Errorf("当前库 = %s", s.root.Path)
	}
	// 旧队列命令失效：无授权拒绝。
	if _, err := s.Submit(Op{Type: "add", Title: "旧"}); err == nil {
		t.Error("旧命令被接受")
	}
	s.Authorize()
	if err := s.Switch("/nonexistent"); err == nil {
		t.Fatal("无效路径被接受")
	}
	if s.root.Path != vaults[1] || !s.Authorized {
		t.Error("失败切换改变了会话状态")
	}
	if _, err := s.Submit(Op{Type: "add", Title: "新"}); err != nil {
		t.Errorf("B 提交失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vaults[1], "01-journal/daily", s.Today()+".md")); err != nil {
		t.Errorf("B 未建档: %v", err)
	}
}
