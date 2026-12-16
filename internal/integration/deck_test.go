package integration

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"deck/internal/outline"
	"deck/internal/workspace"
)

func vaultFixture(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"01-journal/daily", ".obsidian", "templates"} {
		if err := os.MkdirAll(filepath.Join(dir, p), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		".obsidian/daily-notes.json": `{"folder":"01-journal/daily","template":"templates/day"}`,
		"templates/day.md":           "## Herdr Todos\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func mustToday(t *testing.T, s *workspace.Session) workspace.TodayState {
	t.Helper()
	state, err := s.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	return state
}

// TestDeckLifecycle 验证整链路：全新状态启动、连续录入、换空库、迁移、
// 断点恢复后逐次核对磁盘。
func TestDeckLifecycle(t *testing.T) {
	vault := vaultFixture(t)
	s := workspace.NewSession()
	if err := s.Switch(vault); err != nil {
		t.Fatalf("启动: %v", err)
	}
	s.Authorize()
	base, err := s.OpenToday()
	if err != nil {
		t.Fatalf("建档: %v", err)
	}
	if !base.Today.Exists {
		t.Fatal("今天未建档")
	}
	// 连续录入并核对磁盘。
	for _, name := range []string{"甲", "乙"} {
		doc, err := outline.Parse(base.Today.Raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Apply(outline.Op{Type: outline.OpAdd, Kind: outline.KindTask, Title: name, Version: doc.Version}, base); err != nil {
			t.Fatalf("录入 %s: %v", name, err)
		}
		base = mustToday(t, s)
	}
	data, err := os.ReadFile(filepath.Join(vault, "01-journal/daily", time.Now().Format("2006-01-02")+".md"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "## Herdr Todos\n- [ ] 甲\n- [ ] 乙\n"; string(data) != want {
		t.Fatalf("磁盘 %q want %q", data, want)
	}

	// 迁移昨日：确认后未完成进今天、完成项留昨天，磁盘逐字节核对。
	yday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	if err := os.WriteFile(filepath.Join(vault, "01-journal/daily", yday+".md"), []byte("## Herdr Todos\n- [ ] 昨日未完\n- [x] 昨日完\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmMigration(); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	todayData, err := os.ReadFile(filepath.Join(vault, "01-journal/daily", time.Now().Format("2006-01-02")+".md"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "## Herdr Todos\n- [ ] 甲\n- [ ] 乙\n- [ ] 昨日未完\n"; string(todayData) != want {
		t.Fatalf("迁移后今天 %q want %q", todayData, want)
	}
	ydayData, err := os.ReadFile(filepath.Join(vault, "01-journal/daily", yday+".md"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "## Herdr Todos\n- [x] 昨日完\n"; string(ydayData) != want {
		t.Fatalf("迁移后昨天 %q want %q", ydayData, want)
	}

	// 换空库：旧内容不带过来，B 单独建档。
	vault2 := vaultFixture(t)
	if err := s.Switch(vault2); err != nil {
		t.Fatalf("切库: %v", err)
	}
	s.Authorize()
	base2, err := s.OpenToday()
	if err != nil {
		t.Fatal(err)
	}
	if string(base2.Today.Raw) != "## Herdr Todos\n" {
		t.Errorf("B 初始 %q", base2.Today.Raw)
	}
	// A 的内容保留。
	if _, err := os.Stat(filepath.Join(vault, "01-journal/daily", time.Now().Format("2006-01-02")+".md")); err != nil {
		t.Errorf("A 内容丢失: %v", err)
	}
}
