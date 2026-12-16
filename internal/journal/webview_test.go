package journal

import (
	"deck/internal/outline"
	"errors"
	"os"
	"testing"
	"time"
)

func TestInspectReadOnlyDoesNotCreateBackupDirectory(t *testing.T) {
	r := fixtureRoot(t)
	if _, err := r.Inspect(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(r.BackupPath("")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("只读检查创建了备份目录 %v", err)
	}
}

func TestCorruptionStopsEachBatchWrite(t *testing.T) {
	for _, stage := range []string{"before-today", "before-yesterday", "resume"} {
		for _, file := range []string{"today.before", "yesterday.before", "today.after", "yesterday.after"} {
			t.Run(stage+"/"+file, func(t *testing.T) {
				r := fixtureRoot(t)
				const today, yesterday = "2026-12-16", "2026-12-15"
				fixtureWrite(t, r.Path, dailyDir+"/"+today+".md", "## Herdr Todos\n")
				fixtureWrite(t, r.Path, dailyDir+"/"+yesterday+".md", "## Herdr Todos\n- [ ] 迁移\n")
				a, _ := r.Read(today)
				b, _ := r.Read(yesterday)
				pair := outline.Pair{Today: b.Raw, Yesterday: a.Raw}
				g := Guard{Authorized: true, VaultID: r.VaultID, Day: today, Now: func() time.Time { return time.Date(2026, 12, 16, 12, 0, 0, 0, time.Local) }}
				var batch string
				var before, other Snapshot
				inject := func(step string) error {
					if step == stage || stage == "resume" && step == "before-yesterday" {
						before, _ = r.Read(today)
						other, _ = r.Read(yesterday)
						fixtureWrite(t, batch, file, "受损")
					}
					return nil
				}
				r.SetTransferHook(inject)
				if stage == "resume" {
					r.SetTransferHook(func(step string) error {
						if step == "after-today" {
							return errors.New("中断")
						}
						return nil
					})
				}
				err := r.MoveWithProgress(a, b, pair, g, func(_ string, path string) {
					if path != "" {
						batch = path
					}
				})
				if stage == "resume" {
					pending, inspectErr := r.Inspect()
					if err == nil || inspectErr != nil || len(pending) != 1 || pending[0].Action != "clean" {
						t.Fatal(err, inspectErr, pending)
					}
					g.BatchID = pending[0].Manifest.ID
					r.SetTransferHook(inject)
					err = r.Resolve(g.BatchID, "clean", &pending[0], g)
				}
				gotA, _ := r.Read(today)
				gotB, _ := r.Read(yesterday)
				if !before.Exists || !other.Same(b) || err == nil || !gotA.Same(before) || !gotB.Same(other) {
					t.Fatalf("备份损坏后仍写入或未报错 %v，今天 %q，昨天 %q", err, gotA.Raw, gotB.Raw)
				}
				pending, err := r.Inspect()
				if err != nil || len(pending) != 1 || pending[0].Action != "manual" {
					t.Fatal("未保留人工核对", pending, err)
				}
			})
		}
	}
}

func TestResumeDoesNotReplaceCompletedFile(t *testing.T) {
	r := fixtureRoot(t)
	today, yesterday := "2026-12-16", "2026-12-15"
	fixtureWrite(t, r.Path, dailyDir+"/"+today+".md", "## Herdr Todos\n")
	fixtureWrite(t, r.Path, dailyDir+"/"+yesterday+".md", "## Herdr Todos\n- [ ] 昨天\n")
	a, _ := r.Read(today)
	b, _ := r.Read(yesterday)
	g := Guard{Authorized: true, VaultID: r.VaultID, Day: today, Now: func() time.Time { return time.Date(2026, 12, 16, 12, 0, 0, 0, time.Local) }}
	r.SetTransferHook(func(step string) error {
		if step == "before-yesterday" {
			return errors.New("中断")
		}
		return nil
	})
	if err := r.Move(a, b, outline.Pair{Today: b.Raw, Yesterday: a.Raw}, g); err == nil {
		t.Fatal("应中断")
	}
	r.SetTransferHook(nil)
	current, _ := r.Read(today)
	pending, err := r.Inspect()
	if err != nil || len(pending) != 1 {
		t.Fatalf("%v %v", pending, err)
	}
	g.BatchID = pending[0].Manifest.ID
	if err := r.Resume(g.BatchID, g); err != nil {
		t.Fatal(err)
	}
	after, _ := r.Read(today)
	if !after.Same(current) {
		t.Fatal("恢复改写了已经写完的今天")
	}
}
