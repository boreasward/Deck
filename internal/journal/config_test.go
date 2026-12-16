package journal

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fixtureVault(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{".obsidian", dailyDir, "templates"} {
		if err := os.MkdirAll(filepath.Join(dir, p), 0700); err != nil {
			t.Fatal(err)
		}
	}
	fixtureWrite(t, dir, ".obsidian/daily-notes.json", `{"folder":"01-journal/daily","template":"templates/daily"}`)
	fixtureWrite(t, dir, "templates/daily.md", "# {{date:YYYY-MM-DD}} {{date:GGGG-[W]WW}}\n")
	return dir
}

func fixtureWrite(t *testing.T, dir, path, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestVaultConfig(t *testing.T) {
	dir := fixtureVault(t)
	root, err := OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	config, err := root.Validate()
	if err != nil {
		t.Fatal(err)
	}
	if got := config.Render(time.Date(2021, 1, 1, 18, 0, 0, 0, time.Local)); string(got) != "# 2021-01-01 2020-W53\n" {
		t.Errorf("render %q", got)
	}
	for _, tc := range []struct {
		name, template, format string
		ok                     bool
	}{
		{"extension", "templates/daily.md", `,"format":"YYYY-MM-DD"`, true},
		{"empty-format", "templates/daily", `,"format":""`, true},
		{"null-format", "templates/daily", `,"format":null`, true},
		{"bad-format", "templates/daily", `,"format":"MM-DD"`, false},
		{"outside", "../daily", "", false},
		{"absolute", "/templates/daily", "", false},
		{"missing", "templates/missing", "", false},
		{"ambiguous", "01-journal/daily/2021-01-01", "", false},
		{"symlink", "templates/link", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixtureWrite(t, dir, ".obsidian/daily-notes.json", fmt.Sprintf(`{"folder":"01-journal/daily","template":%q%s}`, tc.template, tc.format))
			if tc.name == "symlink" {
				if err := os.Symlink("daily.md", filepath.Join(dir, "templates/link.md")); err != nil {
					t.Fatal(err)
				}
			}
			_, err := root.Validate()
			if (err == nil) != tc.ok {
				t.Fatalf("Validate = %v", err)
			}
		})
	}
	fixtureWrite(t, dir, ".obsidian/daily-notes.json", `{"folder":"01-journal/daily","template":"templates/daily"}`)
	for _, invalid := range []string{"   \n", "{{date:unknown}}"} {
		fixtureWrite(t, dir, "templates/daily.md", invalid)
		if _, err := root.Validate(); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".tmp-backup")); !os.IsNotExist(err) {
		t.Errorf("validation touched backup: %v", err)
	}
}
