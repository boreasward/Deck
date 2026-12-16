package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deck/internal/outline"
)

func setupSession(t *testing.T) (*Session, string) {
	t.Helper()
	dir := fixtureVaults(t, 1)[0]
	s := NewSession()
	if err := s.Switch(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	s.Authorize()
	return s, dir
}

func readState(t *testing.T, s *Session) TodayState {
	t.Helper()
	state, err := s.OpenToday()
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestSubmitEdits(t *testing.T) {
	s, dir := setupSession(t)
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	s.clock = func() time.Time { return now }
	base := readState(t, s)
	doc, _ := outline.Parse(base.Today.Raw)
	add := outline.Op{Type: outline.OpAdd, Title: "甲", Kind: outline.KindTask, Version: doc.Version}
	if err := s.Apply(add, base); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(add, base); !errors.Is(err, ErrConflict) {
		t.Fatalf("旧基准 %v", err)
	}
	initial := readState(t, s)
	for _, clear := range []bool{false, true} {
		if clear {
			if err := s.Complete([]int{1}, initial); err != nil {
				t.Fatal(err)
			}
			initial = readState(t, s)
		}
		if err := s.Delete([]int{1}, clear, initial); err != nil {
			t.Fatal(err)
		}
		if err := s.Undo(); err != nil {
			t.Fatal(err)
		}
		restored := readState(t, s)
		if string(restored.Today.Raw) != string(initial.Today.Raw) {
			t.Fatalf("撤销内容 %q", restored.Today.Raw)
		}
		initial = restored
	}
	if err := s.Delete([]int{1}, false, initial); err != nil {
		t.Fatal(err)
	}
	now = now.Add(10 * time.Second)
	if err := s.Undo(); err == nil {
		t.Fatal("超时后撤销")
	}
	external := []byte("## Herdr Todos\n- [ ] 外部\n")
	if err := os.WriteFile(filepath.Join(dir, base.Today.Rel), external, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(add, base); !errors.Is(err, ErrConflict) {
		t.Fatalf("外改后的旧提交 %v", err)
	}
	latest := readState(t, s)
	if string(latest.Today.Raw) != string(external) {
		t.Fatal("外部内容丢失")
	}
	s.Revoke()
	if err := s.Delete([]int{1}, false, latest); err == nil {
		t.Fatal("无授权删除")
	}
}

// type aliases for tests
func osWriteFile(path, data string) error    { return os.WriteFile(path, []byte(data), 0o600) }
func osReadFile(path string) ([]byte, error) { return os.ReadFile(path) }
func stringsContains(s, sub string) bool     { return strings.Contains(s, sub) }
func stringsCount(s, sub string) int         { return strings.Count(s, sub) }
func timeNow() time.Time                     { return time.Now() }
