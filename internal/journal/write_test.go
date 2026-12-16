package journal

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func fixtureRoot(t *testing.T) *Root {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{dailyDir, ".obsidian", "templates"} {
		if err := os.MkdirAll(filepath.Join(dir, p), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	fixtureWrite(t, dir, ".obsidian/daily-notes.json", `{"folder":"01-journal/daily","template":"templates/daily"}`)
	fixtureWrite(t, dir, "templates/daily.md", "模板\n")
	root, err := OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}

// TestGuardedWrite 验证 AC-20/21/22/33：无授权、切日、换目录、同名抢建、
// 旧原文均拒写；提交后回读内容一致。
func TestGuardedWrite(t *testing.T) {
	root := fixtureRoot(t)
	dir := root.Path
	day := filepath.Join(dir, dailyDir, "2026-01-02.md")
	original := "## Herdr Todos\n- [ ] 旧\n"
	fixtureWrite(t, dir, "01-journal/daily/2026-01-02.md", original)
	next := []byte("## Herdr Todos\n- [x] 新\n")

	guard := root.Guard("01-journal/daily/2026-01-02.md", "2026-01-02")
	guard.Authorized = true
	guard.Expected = []byte(original)
	if err := root.Commit(guard, next); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if got, err := os.ReadFile(day); err != nil || !bytes.Equal(got, next) {
		t.Fatalf("回读 = %q, err = %v", got, err)
	}

	mustFail := func(name string, mutate func(*Guard)) {
		t.Run(name, func(t *testing.T) {
			g := root.Guard("01-journal/daily/2026-01-02.md", "2026-01-02")
			g.Authorized = true
			g.Expected = next
			mutate(&g)
			if err := root.Commit(g, []byte("x")); err == nil {
				t.Fatal("写入被接受")
			}
		})
	}
	mustFail("无授权", func(g *Guard) { g.Authorized = false })
	mustFail("换日", func(g *Guard) { g.Day = "2026-01-03" })
	mustFail("换目录", func(g *Guard) {
		vid := g.VaultID
		vid.Path = filepath.Join(filepath.Dir(dir), "other")
		g.VaultID = vid
	})
	mustFail("旧原文", func(g *Guard) { g.Expected = []byte("不匹配的原文") })
	if err := root.Commit(root.Guard("../escape.md", "2026-01-02"), next); err == nil {
		t.Fatal("越界路径被接受")
	}
	if err := root.Commit(root.Guard("templates/daily.md", "2026-01-02"), next); err == nil {
		t.Fatal("模板路径被接受")
	}

	// 新文件：同名抢建（外部先建）后 EXCL 发布失败，现场保留。
	fresh := root.Guard("01-journal/daily/2026-01-05.md", "2026-01-05")
	fresh.Authorized = true
	if err := root.Commit(fresh, []byte("## Herdr Todos\n- [ ] 五日\n")); err != nil {
		t.Fatalf("新建: %v", err)
	}
	again := root.Guard("01-journal/daily/2026-01-05.md", "2026-01-05")
	again.Authorized = true
	again.Expected = nil
	if err := root.Commit(again, []byte("覆盖")); err == nil {
		t.Fatal("同名抢建被接受")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, dailyDir, "2026-01-05.md")); string(got) != "## Herdr Todos\n- [ ] 五日\n" {
		t.Errorf("抢建覆盖了现场: %q", got)
	}
}
