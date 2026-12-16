package journal

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"time"

	"deck/internal/outline"

	"golang.org/x/sys/unix"
)

// Recovery describes an unfinished batch found on disk.
type Recovery struct {
	Manifest           Manifest
	Today, Yesterday   Snapshot
	Action, Reason     string
	Original, Expected [2][]byte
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
	return r.MoveWithProgress(a, b, pair, guard, nil)
}

// MoveWithProgress reports the actual batch path only after both backups have been verified.
func (r *Root) MoveWithProgress(a, b Snapshot, pair outline.Pair, guard Guard, progress func(string, string)) error {
	if !guard.Authorized || guard.VaultID != r.VaultID {
		return errors.New("未授权当前笔记库")
	}
	if progress == nil {
		progress = func(string, string) {}
	}
	return r.withVaultLock(func(lock *os.File) error {
		pending, err := r.manifestsAt(lock)
		if err != nil {
			return err
		}
		for _, m := range pending {
			if m.Today == a.Day || m.Today == b.Day || m.Yesterday == a.Day || m.Yesterday == b.Day {
				return errors.New("相关日期已有未决批次")
			}
		}
		progress("正在核验两份备份", "")
		m, err := r.prepareIn(lock, a, b, pair.Today, pair.Yesterday, r.hookAt)
		if err != nil {
			return err
		}
		progress("正在写入今天", r.BackupPath(m.ID))
		g := guard
		g.BatchID = m.ID
		g.Now = guard.nowOr(r.now)
		if err := r.step(m, a, b, pair, g, 0, "today", pair.Today); err != nil {
			return err
		}
		progress("正在清理昨天", "")
		if err := r.step(m, a, b, pair, g, 1, "yesterday", pair.Yesterday); err != nil {
			return err
		}
		progress("正在核对两篇日记", "")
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
		if err := r.verifyBatch(m); err != nil {
			return err
		}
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
func (r *Root) step(m Manifest, a, b Snapshot, pair outline.Pair, guard Guard, index int, name string, data []byte) error {
	target := a
	if index == 1 {
		target = b
	}
	if bytes.Equal(target.Raw, data) && target.Exists {
		return nil
	}
	if err := r.hookAt("before-" + name); err != nil {
		return err
	}
	if guard.Now != nil && guard.Now().Format("2006-01-02") != m.Today {
		return errors.New("批次已跨日，请人工核对")
	}
	// A change in either journal invalidates the pair, even between writes.
	if index == 0 {
		cur, err := r.Read(b.Day)
		if err != nil {
			return err
		}
		if !cur.Same(b) {
			return errors.New("昨日日记已变更")
		}
	} else {
		cur, err := r.Read(a.Day)
		if err != nil {
			return err
		}
		if !cur.Exists || !bytes.Equal(cur.Raw, pair.Today) {
			return errors.New("今日日记已变更")
		}
	}
	// 进度回调或中断恢复后，准备时的校验已不能代表当前磁盘内容。
	if err := r.verifyBatch(m); err != nil {
		return err
	}
	guard.Day = target.Day
	guard.Rel = target.Rel
	guard.Expected = target.Raw
	guard.Snapshot = &target
	if err := r.commit(guard, data, true); err != nil {
		return err
	}
	return r.hookAt("after-" + name)
}

// Inspect lists unfinished batches and decides the missing action by bytes.
func (r *Root) Inspect() ([]Recovery, error) {
	dir, err := walkDirs(r.dir, backupDirName, false)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	ms, err := r.manifestsAt(dir)
	if err != nil {
		return nil, err
	}
	var pending []Recovery
	for _, m := range ms {
		rec, err := r.describe(dir, m)
		if err != nil {
			return nil, err
		}
		pending = append(pending, rec)
	}
	return pending, nil
}

// readVerifiedFiles 只把通过核验的内容交给核对页，损坏一份仍能查看其余文件。
func (rec *Recovery) readVerifiedFiles(dir *os.File) error {
	m := rec.Manifest
	batch, err := walkDirs(dir, m.ID, false)
	if err != nil {
		return fmt.Errorf("无法读取备份目录，请人工核对：%w", err)
	}
	defer batch.Close()
	var damaged []string
	read := func(name string, digest [32]byte) []byte {
		data, err := openReadFile(batch, name)
		if err != nil || sha256.Sum256(data) != digest {
			damaged = append(damaged, name)
			return nil
		}
		return data
	}
	for i, prefix := range []string{"today", "yesterday"} {
		rec.Original[i] = read(prefix+".before", m.Before[i])
		rec.Expected[i] = read(prefix+".after", m.After[i])
	}
	if len(damaged) > 0 {
		return fmt.Errorf("备份或预期结果受损，请人工核对 %v", damaged)
	}
	return nil
}

func (r *Root) verifyBatch(m Manifest) error {
	dir, err := walkDirs(r.dir, backupDirName, false)
	if err != nil {
		return fmt.Errorf("无法读取备份目录，请人工核对：%w", err)
	}
	defer dir.Close()
	rec := Recovery{Manifest: m}
	return rec.readVerifiedFiles(dir)
}

func (r *Root) describe(dir *os.File, m Manifest) (Recovery, error) {
	rec := Recovery{Manifest: m, Action: "manual", Reason: "原文已有变化，请人工核对"}
	a, err := r.Read(m.Today)
	if err != nil {
		return rec, err
	}
	b, err := r.Read(m.Yesterday)
	if err != nil {
		return rec, err
	}
	rec.Today = a
	rec.Yesterday = b
	if err := rec.readVerifiedFiles(dir); err != nil {
		rec.Reason = err.Error()
		return rec, nil
	}
	if !a.Exists || !b.Exists {
		return rec, nil
	}
	switch {
	case a.Digest == m.After[0] && b.Digest == m.After[1]:
		rec.Action = "finish"
		rec.Reason = "两篇均符合预期，可以结案。"
	case a.Digest == m.Before[0] && b.Digest == m.Before[1]:
		rec.Action = "cancel"
		rec.Reason = "两篇均为原文，可以取消本次迁移。"
	case a.Digest == m.After[0] && b.Digest == m.Before[1]:
		rec.Action = "clean"
		rec.Reason = "今天已写入，昨天尚未清理。"
	}
	return rec, nil
}

func (r *Root) Resume(id string, g Guard) error { return r.Resolve(id, "", nil, g) }

// Resolve validates the reviewed snapshots again under the vault lock. Empty action
// keeps the original resumable API for the native view.
func (r *Root) Resolve(id, action string, reviewed *Recovery, g Guard) error {
	if !g.Authorized || g.VaultID != r.VaultID || g.BatchID != id {
		return errors.New("未授权当前库或批次不符")
	}
	return r.withVaultLock(func(dir *os.File) error {
		ms, err := r.manifestsAt(dir)
		if err != nil {
			return err
		}
		for _, m := range ms {
			if m.ID != id {
				continue
			}
			rec, err := r.describe(dir, m)
			if err != nil {
				return err
			}
			if g.nowOr(r.now)().Format("2006-01-02") != m.Today {
				rec.Action = "manual"
				rec.Reason = "批次已跨日，请人工核对"
			}
			if action != "" && (reviewed == nil || reviewed.Manifest != m || !reviewed.Today.Same(rec.Today) || !reviewed.Yesterday.Same(rec.Yesterday) || action != rec.Action) {
				return errors.New("批次已变更，请重新核对")
			}
			if rec.Action == "manual" && action != "manual" {
				return errors.New(rec.Reason)
			}
			batch, err := walkDirs(dir, id, false)
			if err != nil {
				return err
			}
			defer batch.Close()
			if action == "manual" || action == "cancel" {
				// Keep the original record and all four files for later manual inspection.
				if err := unix.Renameat(int(batch.Fd()), "manifest.json", int(batch.Fd()), action+".json"); err != nil {
					return err
				}
				return batch.Sync()
			}
			pair := outline.Pair{Today: rec.Expected[0], Yesterday: rec.Expected[1]}
			if err := r.applyBatch(m, rec.Today, rec.Yesterday, pair, g); err != nil {
				return err
			}
			a, err := r.Read(m.Today)
			if err != nil {
				return err
			}
			b, err := r.Read(m.Yesterday)
			if err != nil {
				return err
			}
			if !a.Exists || !b.Exists || a.Digest != m.After[0] || b.Digest != m.After[1] {
				return errors.New("恢复后内容与预期不符")
			}
			if err := r.verifyBatch(m); err != nil {
				return err
			}
			return unixRemoveAll(batch, "manifest.json")
		}
		return fmt.Errorf("没有未决批次 %s", id)
	})
}

func unixRemoveAll(dir *os.File, name string) error { return unix.Unlinkat(int(dir.Fd()), name, 0) }
