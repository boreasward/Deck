package view

import (
	"os"
	"path/filepath"
	"testing"

	"deck/internal/settings"
	"deck/internal/workspace"
	"github.com/egoist/mygo/ui"
)

func testVault(t *testing.T) string {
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
	for name, body := range map[string]string{".obsidian/daily-notes.json": `{"folder":"01-journal/daily","template":"templates/day"}`, "templates/day.md": "## Herdr Todos\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func newShellWithToday(t *testing.T) (*Shell, *workspace.Session) {
	t.Helper()
	s := workspace.NewSession()
	if err := s.Switch(testVault(t)); err != nil {
		t.Fatal(err)
	}
	s.Authorize()
	sh := NewShell(settings.Config{})
	sh.AttachSession(s)
	t.Cleanup(sh.Close)
	return sh, s
}

func TestTodayRows(t *testing.T) {
	sh, s := newShellWithToday(t)
	tt := ui.NewTester(sh.Body, 960, 640)
	defer tt.Close()
	if err := tt.Focus("新增条目"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"甲", "乙"} {
		tt.Type(name)
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if !tt.HasText(name) {
			t.Fatalf("录入 %q 后 %q", name, tt.Texts())
		}
		if !tt.Focused("新增条目") {
			t.Fatal("提交丢失输入焦点")
		}
	}
	tt.Type("临时")
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyEnter)
	state, err := s.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	if string(state.Today.Raw) != "## Herdr Todos\n- [ ] 甲\n- [ ] 乙\n" {
		t.Fatalf("日记内容 %q", state.Today.Raw)
	}
}
