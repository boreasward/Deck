package journal

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareBatch(t *testing.T) {
	for _, failure := range []string{"", "yesterday.before", "today.before.verify", "manifest.json"} {
		t.Run("prepare/"+failure, func(t *testing.T) {
			r := fixtureRoot(t)
			today, yesterday := "2026-01-02", "2026-01-01"
			fixtureWrite(t, r.Path, dailyDir+"/"+today+".md", "今日原文")
			fixtureWrite(t, r.Path, dailyDir+"/"+yesterday+".md", "昨日原文")
			a, err := r.Read(today)
			if err != nil {
				t.Fatal(err)
			}
			b, err := r.Read(yesterday)
			if err != nil {
				t.Fatal(err)
			}
			checkpoint := func(step string) error {
				if step == failure {
					return errors.New("注入失败")
				}
				return nil
			}
			m, err := r.prepareBatch(a, b, []byte("今日新内容"), []byte("昨日新内容"), checkpoint)
			if (err != nil) != (failure != "") {
				t.Fatalf("prepare = %v", err)
			}
			for _, s := range []Snapshot{a, b} {
				got, err := os.ReadFile(filepath.Join(r.Path, s.Rel))
				if err != nil || string(got) != string(s.Raw) {
					t.Fatalf("备份阶段改变日记 %q %v", got, err)
				}
			}
			reopened, err := OpenRoot(r.Path)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			ms, err := reopened.manifests()
			if err != nil {
				t.Fatal(err)
			}
			if failure != "" {
				if len(ms) != 0 {
					t.Fatal("失败备份成为未决批次")
				}
				return
			}
			if len(ms) != 1 || ms[0].ID != m.ID {
				t.Fatalf("未决记录 %v", ms)
			}
			for name, want := range map[string]string{"today.before": "今日原文", "yesterday.before": "昨日原文", "today.after": "今日新内容", "yesterday.after": "昨日新内容"} {
				got, err := os.ReadFile(filepath.Join(r.Path, backupDirName, m.ID, name))
				if err != nil || string(got) != want {
					t.Errorf("%s: %q %v", name, got, err)
				}
			}
		})
	}
}
