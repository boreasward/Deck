package journal

import (
	"errors"
	"testing"
	"time"

	"deck/internal/outline"
)

func TestResumePair(t *testing.T) {
	for _, failure := range []string{"after-today", "after-yesterday", "before-today", "conflict", "next-day", "corrupt"} {
		t.Run(failure, func(t *testing.T) {
			r := fixtureRoot(t)
			today, yesterday := "2026-01-02", "2026-01-01"
			fixtureWrite(t, r.Path, dailyDir+"/"+today+".md", "## Herdr Todos\n- [ ] 今日\n")
			fixtureWrite(t, r.Path, dailyDir+"/"+yesterday+".md", "## Herdr Todos\n- [ ] 昨日\n- [x] 保留\n")
			a, err := r.Read(today)
			if err != nil {
				t.Fatal(err)
			}
			b, err := r.Read(yesterday)
			if err != nil {
				t.Fatal(err)
			}
			guard := Guard{Authorized: true, VaultID: r.VaultID, Day: today, Now: func() time.Time { return time.Date(2026, 1, 2, 12, 0, 0, 0, time.Local) }}
			yd, _ := outline.Parse(b.Raw)
			td, _ := outline.Parse(a.Raw)
			pair, err := outline.Split(yd, td)
			if err != nil {
				t.Fatal(err)
			}
			step := failure
			if failure == "conflict" || failure == "next-day" || failure == "corrupt" {
				step = "after-today"
			}
			r.transferHook = func(got string) error {
				if got == step {
					return errors.New("模拟中断")
				}
				return nil
			}
			if err := r.Move(a, b, pair, guard); err == nil {
				t.Fatal("没有报告中断")
			}
			reopened, err := OpenRoot(r.Path)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			pending, err := reopened.Inspect()
			if err != nil || len(pending) != 1 {
				t.Fatalf("恢复记录 %v %v", pending, err)
			}
			id := pending[0].Manifest.ID
			if failure == "before-today" {
				gotA, _ := reopened.Read(today)
				gotB, _ := reopened.Read(yesterday)
				if !gotA.Same(a) || !gotB.Same(b) {
					t.Fatal("尚未开始的批次改变日记")
				}
			}
			guard.BatchID = id
			if failure == "conflict" {
				fixtureWrite(t, r.Path, a.Rel, "外部版本")
			}
			if failure == "next-day" {
				guard.Now = func() time.Time { return time.Date(2026, 1, 3, 12, 0, 0, 0, time.Local) }
			}
			if failure == "corrupt" {
				fixtureWrite(t, r.BackupPath(id), "today.before", "受损")
			}
			if err := reopened.Resume(id, guard); failure == "conflict" || failure == "next-day" || failure == "corrupt" {
				if err == nil {
					t.Fatal("冲突批次被继续执行")
				}
				got, _ := reopened.Read(yesterday)
				if !got.Same(b) {
					t.Fatal("冲突导致昨日改写")
				}
				return
			} else if err != nil {
				t.Fatal(err)
			}
			gotA, _ := reopened.Read(today)
			gotB, _ := reopened.Read(yesterday)
			if string(gotA.Raw) != string(pair.Today) || string(gotB.Raw) != string(pair.Yesterday) {
				t.Fatalf("恢复结果 %q / %q", gotA.Raw, gotB.Raw)
			}
			pending, err = reopened.Inspect()
			if err != nil || len(pending) != 0 {
				t.Fatalf("仍未决 %v %v", pending, err)
			}
		})
	}
}
