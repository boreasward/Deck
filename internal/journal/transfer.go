package journal

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"time"

	"deck/internal/outline"

	"golang.org/x/sys/unix"
)

// Recovery describes an unfinished batch found on disk.
type Recovery struct {
	Manifest         Manifest
	Today, Yesterday Snapshot
}

// hookAt runs the test hook, then the real checkpoint.
func (r *Root) hookAt(name string) error {
	if r.transferHook != nil {
		if err := r.transferHook(name); err != nil {
			return err
		}
	}
	return nil
}

// Move executes a confirmed migration: prepare backups, write today, then
// yesterday, verifying between steps. Any failure leaves the batch pending.
func (r *Root) Move(a, b Snapshot, pair outline.Pair, guard Guard) error {
	return r.withVaultLock(func(lock *os.File) error {
		m, err := r.prepareIn(lock, a, b, pair.Today, pair.Yesterday, r.hookAt)
		if err != nil {
			return err
		}
		if err := r.hookAt("before-today"); err != nil {
			return err
		}
		g := guard
		g.BatchID = m.ID
		g.Now = guard.nowOr(r.now)
		if err := r.applyBatch(m, a, b, pair, g); err != nil {
			return err
		}
		// 两篇都写完并核对：结案，删除未决记录。lock 已指向备份根目录。
		a2, err := r.Read(m.Today)
		if err != nil {
			return err
		}
		b2, err := r.Read(m.Yesterday)
		if err != nil {
			return err
		}
		if !bytes.Equal(a2.Raw, pair.Today) || !bytes.Equal(b2.Raw, pair.Yesterday) {
			return errors.New("迁移后内容与预期不符，批次保持未决")
		}
		batch, err := walkDirs(lock, m.ID, false)
		if err != nil {
			return err
		}
		defer batch.Close()
		return unixRemoveAll(batch, "manifest.json")
	})
}

func (g Guard) nowOr(def func() time.Time) func() time.Time {
	if g.Now != nil {
		return g.Now
	}
	return def
}

// applyBatch writes both files according to the manifest and current bytes.
func (r *Root) applyBatch(m Manifest, a, b Snapshot, pair outline.Pair, guard Guard) error {
	err := r.step(m, a, b, pair, guard, 0, "today", pair.Today)
	if err != nil {
		return err
	}
	return r.step(m, a, b, pair, guard, 1, "yesterday", pair.Yesterday)
}

// step performs one conditional write with manifest phase tracking.
func (r *Root) step(m Manifest, a, b Snapshot, _ outline.Pair, guard Guard, index int, name string, data []byte) error {
	if err := r.hookAt("after-" + name); err != nil {
		return err
	}
	target := a
	if index == 1 {
		target = b
	}
	current, err := r.Read(target.Day)
	if err != nil {
		return err
	}
	var expected []byte
	switch index {
	case 0:
		if current.Exists && !current.Same(a) {
			return fmt.Errorf("%s 已变更", a.Day)
		}
		expected = a.Raw
	case 1:
		if current.Exists && !current.Same(b) {
			return fmt.Errorf("%s 已变更", b.Day)
		}
		expected = b.Raw
	}
	g := guard
	g.Day = target.Day
	g.Rel = target.Rel
	g.Expected = expected
	if err := r.hookAt("before-" + name); err != nil {
		return err
	}
	return r.commit(g, data, true)
}

// Inspect lists unfinished batches and decides the missing action by bytes.
func (r *Root) Inspect() ([]Recovery, error) {
	var result []Recovery
	err := r.withVaultLock(func(dir *os.File) error {
		ms, err := r.manifests()
		if err != nil {
			return err
		}
		for _, m := range ms {
			today, err := r.Read(m.Today)
			if err != nil {
				return err
			}
			yesterday, err := r.Read(m.Yesterday)
			if err != nil {
				return err
			}
			result = append(result, Recovery{Manifest: m, Today: today, Yesterday: yesterday})
		}
		return nil
	})
	return result, err
}

// Resume finishes a pending batch after explicit user confirmation. It
// re-checks authorization, dates and both snapshots inside the lock.
func (r *Root) Resume(id string, guard Guard) error {
	return r.withVaultLock(func(_ *os.File) error {
		ms, err := r.manifests()
		if err != nil {
			return err
		}
		var m *Manifest
		for i := range ms {
			if ms[i].ID == id {
				m = &ms[i]
			}
		}
		if m == nil {
			return fmt.Errorf("没有未决批次 %s", id)
		}
		if !guard.Authorized {
			return errors.New("尚未获得 Deck 写入授权")
		}
		if guard.VaultID != r.VaultID {
			return errors.New("笔记库身份不符")
		}
		if guard.BatchID != id {
			return errors.New("恢复批次号不符")
		}
		if day := guard.nowOr(r.now)().Format("2006-01-02"); day != m.Today && day != m.Yesterday {
			return fmt.Errorf("批次 %s 已跨日，请人工核对", id)
		}
		a, err := r.Read(m.Today)
		if err != nil {
			return err
		}
		b, err := r.Read(m.Yesterday)
		if err != nil {
			return err
		}
		dir, err := walkDirs(r.dir, backupDirName+"/"+id, false)
		if err != nil {
			return err
		}
		defer dir.Close()
		before := make([][]byte, 2)
		for i, name := range []string{"today.before", "yesterday.before"} {
			data, err := openReadFile(dir, name)
			if err != nil {
				return fmt.Errorf("备份受损: %w", err)
			}
			before[i] = data
		}
		// 已完成的写入使日记与备份不同：与预期结果一致时视为已写入，
		// 否则才是人工核对的现场。
		after := make([][]byte, 2)
		for i, name := range []string{"today.after", "yesterday.after"} {
			data, err := openReadFile(dir, name)
			if err != nil {
				return fmt.Errorf("预期结果受损: %w", err)
			}
			after[i] = data
		}
		expected := [2][]byte{after[0], after[1]}
		for i, snap := range []*Snapshot{&a, &b} {
			if snap.Exists && !bytes.Equal(snap.Raw, before[i]) && !bytes.Equal(snap.Raw, expected[i]) {
				return errors.New("日记与备份不符，请人工核对")
			}
		}
		pair := outline.Pair{Today: after[0], Yesterday: after[1]}
		if err := r.applyBatch(*m, a, b, pair, guard); err != nil {
			return err
		}
		// Final verification against the expected bytes.
		a2, err := r.Read(m.Today)
		if err != nil {
			return err
		}
		b2, err := r.Read(m.Yesterday)
		if err != nil {
			return err
		}
		if !bytes.Equal(a2.Raw, after[0]) || !bytes.Equal(b2.Raw, after[1]) {
			return errors.New("恢复后内容与预期不符")
		}
		batch, err := walkDirs(r.dir, backupDirName+"/"+id, false)
		if err != nil {
			return err
		}
		defer batch.Close()
		return unixRemoveAll(batch, "manifest.json")
	})
}

func unixRemoveAll(dir *os.File, name string) error { return unix.Unlinkat(int(dir.Fd()), name, 0) }
