package journal

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Guard 是一次条件写入的全部前置条件：授权、库身份、目标日期与期望原文。
// put 逐项核对，任何一项不符都拒绝写入。
type Guard struct {
	Snapshot   *Snapshot
	Now        func() time.Time
	BatchID    string
	Authorized bool    // Deck 已获该库的写入授权
	VaultID    VaultID // 授权绑定的库身份
	Rel        string  // 库内相对路径
	Day        string  // 目标日期 YYYY-MM-DD
	Expected   []byte  // 期望的当前原文；nil 表示文件应当不存在
}

// Guard 预填一次写入的库身份与路径；调用方再补充授权与期望原文。
func (r *Root) Guard(rel, day string) Guard {
	return Guard{VaultID: r.VaultID, Rel: rel, Day: day}
}

// allowedDayRe 校验目标日期格式。
var allowedDayRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// guardErr 是条件写入拒绝的原因。
type guardErr struct {
	line   int
	reason string
}

func (e guardErr) Error() string { return fmt.Sprintf("第 %d 行：%s", e.line, e.reason) }

// Commit 把 next 写入 Guard 绑定的目标：核对授权、库身份、日期与路径归属，
// 重读目标并与 Expected 逐字节比对后原子替换。昨日仅由已确认的迁移写入。
func (r *Root) Commit(g Guard, next []byte) error {
	if !g.Authorized {
		return errors.New("尚未获得 Deck 写入授权")
	}
	return r.withVaultLock(func(dir *os.File) error {
		records, err := r.manifestsAt(dir)
		if err != nil {
			return err
		}
		for _, m := range records {
			if m.Today == g.Day || m.Yesterday == g.Day {
				return fmt.Errorf("批次 %s 待恢复", m.ID)
			}
		}
		if g.Now != nil && g.Now().Format("2006-01-02") != g.Day {
			return errors.New("日记日期已变更")
		}
		return r.commit(g, next, false)
	})
}

// commit 是条件写实现；migration=true 时允许写昨日（仅迁移/恢复路径使用）。
func (r *Root) commit(g Guard, next []byte, _ bool) error {
	if r == nil || r.dir == nil {
		return errors.New("笔记库未打开")
	}
	if !g.Authorized {
		return errors.New("尚未获得 Deck 写入授权")
	}
	if !allowedDayRe.MatchString(g.Day) {
		return fmt.Errorf("目标日期 %q 无效", g.Day)
	}
	if g.VaultID != r.VaultID {
		return errors.New("笔记库身份已变更，请重新校验")
	}
	if strings.HasPrefix(filepath.ToSlash(g.Rel), "/") || strings.Contains(g.Rel, "..") {
		return fmt.Errorf("写入路径越出笔记库: %s", g.Rel)
	}
	if g.Rel != dailyDir+"/"+g.Day+".md" {
		return fmt.Errorf("写入目标 %s 不在日记目录", g.Rel)
	}
	_ = r.now
	if filepath.Base(g.Rel) != g.Day+".md" {
		return fmt.Errorf("写入目标 %s 与日期 %s 不符", g.Rel, g.Day)
	}
	// 写前确认目录仍指向相同身份。
	var stat unix.Stat_t
	if err := unix.Fstat(int(r.dir.Fd()), &stat); err != nil {
		return fmt.Errorf("笔记库目录不可用: %w", err)
	}
	if uint64(stat.Dev) != g.VaultID.Dev || uint64(stat.Ino) != g.VaultID.Inode {
		return errors.New("笔记库目录已被替换")
	}
	return r.put(g, next)
}

// put 执行条件写：同目录独占临时文件，写完同步并回读，再原子发布。
func (r *Root) put(g Guard, next []byte) error {
	seg, err := walkDirs(r.dir, dailyDir, false)
	if err != nil {
		return fmt.Errorf("日记目录不可用: %w", err)
	}
	if seg == nil {
		return errors.New("日记目录不存在")
	}
	defer seg.Close()
	segKey, err := keyOf(seg)
	if err != nil {
		return err
	}

	name := filepath.Base(g.Rel)
	if g.Snapshot != nil {
		current, err := readAt(seg, g.Day)
		if err != nil {
			return err
		}
		if !current.Same(*g.Snapshot) {
			return errors.New("日记身份或内容已变更")
		}
	}
	// 读取当前内容核对期望原文。
	var current []byte
	tf, err := openBounded(seg, name, os.O_RDONLY, 0)
	switch {
	case err == nil:
		current, err = io.ReadAll(tf)
		tf.Close()
		if err != nil {
			return err
		}
	case errors.Is(err, unix.ENOENT):
		current = nil
	default:
		return err
	}
	if g.Expected == nil && current != nil {
		return errors.New("同名文件已存在，拒绝覆盖")
	}
	if g.Expected != nil {
		if current == nil {
			return errors.New("目标文件已消失")
		}
		if !bytes.Equal(current, g.Expected) {
			return errors.New("原文已变更，拒绝基于旧内容写入")
		}
	}

	tmpName := ".deck-tmp-" + g.Day + "-" + randomName()
	tf, err = openBounded(seg, tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("建临时文件: %w", err)
	}
	if _, err := tf.Write(next); err != nil {
		tf.Close()
		cleanupTemp(seg, tmpName)
		return err
	}
	if err := tf.Sync(); err != nil {
		tf.Close()
		cleanupTemp(seg, tmpName)
		return err
	}
	tf.Close()

	// 临近发布再核对目录身份（目录内容变化不算身份变化）。
	if k, err := keyOf(seg); err != nil || k.Dev != segKey.Dev || k.Ino != segKey.Ino {
		cleanupTemp(seg, tmpName)
		return errors.New("目录身份已变更")
	}
	var current2 []byte
	tf2, err := openBounded(seg, name, os.O_RDONLY, 0)
	switch {
	case err == nil:
		current2, _ = io.ReadAll(tf2)
		tf2.Close()
	case errors.Is(err, unix.ENOENT):
		current2 = nil
	default:
		cleanupTemp(seg, tmpName)
		return err
	}
	if g.Expected == nil && current2 != nil {
		cleanupTemp(seg, tmpName)
		return errors.New("发布前发现同名文件")
	}
	if g.Expected != nil && !bytes.Equal(current2, g.Expected) {
		cleanupTemp(seg, tmpName)
		return errors.New("发布前原文已变更")
	}

	if g.Expected == nil {
		// 新文件：RENAME_EXCL 原子发布。
		if err := unix.RenameatxNp(int(seg.Fd()), tmpName, int(seg.Fd()), name, unix.RENAME_EXCL); err != nil {
			cleanupTemp(seg, tmpName)
			if errors.Is(err, unix.EEXIST) {
				return errors.New("同名文件已存在")
			}
			return fmt.Errorf("发布新文件: %w", err)
		}
	} else {
		// 已有文件：RENAME_SWAP 交换并保留被替换文件。
		if err := unix.RenameatxNp(int(seg.Fd()), tmpName, int(seg.Fd()), name, unix.RENAME_SWAP); err != nil {
			cleanupTemp(seg, tmpName)
			return fmt.Errorf("交换发布: %w", err)
		}
		if err := syncDir(seg); err != nil {
			return err
		}
	}
	// 重开目标核验。
	vf, err := openBounded(seg, name, os.O_RDONLY, 0)
	if err != nil {
		return fmt.Errorf("发布后回读: %w", err)
	}
	defer vf.Close()
	got, err := io.ReadAll(vf)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, next) {
		return errors.New("发布后内容不符")
	}
	if err := syncDir(seg); err != nil {
		return err
	}
	return nil
}

func cleanupTemp(seg *os.File, name string) {
	_ = seg.Chmod(0o755)
	_ = unix.Unlinkat(int(seg.Fd()), name, 0)
	_ = seg.Chmod(0o700)
}

func syncDir(d *os.File) error { return d.Sync() }
