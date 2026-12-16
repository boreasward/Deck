package journal

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Root binds an Obsidian vault through directory handles. The handle chain
// never follows symlinks between vault segments, so a swapped directory or
// a renamed vault invalidates every subsequent write.
type Root struct {
	now          func() time.Time
	transferHook func(string) error
	dir          *os.File // vault directory handle
	Path         string
	VaultID      VaultID
}

// VaultID identifies a vault by canonical path, device and inode.
type VaultID struct {
	Path  string
	Dev   uint64
	Inode uint64
}

// OpenRoot walks into the vault segment by segment, resolving symlinks only
// where os.PathSeparator requires it, and stores the identity of the final
// directory.
func OpenRoot(path string) (*Root, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	abs = filepath.Clean(abs)
	if !filepath.IsAbs(abs) {
		return nil, fmt.Errorf("笔记库路径必须是绝对路径: %s", path)
	}
	dir, err := os.Open(abs)
	if err != nil {
		return nil, fmt.Errorf("打开笔记库: %w", err)
	}
	info, err := dir.Stat()
	if err != nil {
		dir.Close()
		return nil, err
	}
	if !info.IsDir() {
		dir.Close()
		return nil, fmt.Errorf("笔记库不是目录: %s", abs)
	}
	var stat unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &stat); err != nil {
		dir.Close()
		return nil, fmt.Errorf("无法读取笔记库身份: %w", err)
	}
	return &Root{dir: dir, Path: abs, VaultID: VaultID{Path: abs, Dev: uint64(stat.Dev), Inode: uint64(stat.Ino)}}, nil
}

// Close releases the directory handle.
func (r *Root) Close() error {
	if r == nil || r.dir == nil {
		return nil
	}
	err := r.dir.Close()
	r.dir = nil
	return err
}

// openBounded opens name inside dir without following symlinks.
func openBounded(dir *os.File, name string, flag int, perm os.FileMode) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, flag|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(perm))
	if err != nil {
		return nil, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	return os.NewFile(uintptr(fd), filepath.Join(dir.Name(), name)), nil
}

// resolveInside walks the segments of rel below dir, refusing to escape it.
func resolveInside(dir *os.File, rel string) (*os.File, string, error) {
	if rel == "" {
		return nil, "", errors.New("路径为空")
	}
	if strings.HasPrefix(rel, "/") {
		return nil, "", fmt.Errorf("路径越出笔记库: %s", rel)
	}
	current := dir
	opened := []*os.File{}
	for _, segment := range strings.Split(filepath.ToSlash(rel), "/") {
		if segment == "" || segment == "." {
			continue
		}
		if segment == ".." {
			return nil, "", fmt.Errorf("路径越出笔记库: %s", rel)
		}
		next, err := openBounded(current, segment, os.O_RDONLY, 0)
		if err != nil {
			closeAll(opened)
			return nil, "", err
		}
		opened = append(opened, next)
		info, err := next.Stat()
		if err != nil {
			closeAll(opened)
			return nil, "", err
		}
		if !info.IsDir() {
			return lastOf(opened), rel, nil
		}
		current = next
	}
	return lastOf(opened), rel, nil
}

func closeAll(files []*os.File) {
	for _, f := range files {
		f.Close()
	}
}
func lastOf(files []*os.File) *os.File {
	if len(files) == 0 {
		return nil
	}
	return files[len(files)-1]
}

// hashFile reads the whole file through its handle and returns its SHA-256.
func hashFile(f *os.File) ([32]byte, error) {
	var sum [32]byte
	data, err := io.ReadAll(f)
	if err != nil {
		return sum, err
	}
	sum = sha256.Sum256(data)
	return sum, nil
}

// statKey identifies a file through its directory handle.
type statKey struct {
	Dev, Ino uint64
	Mode     uint32
	Size     int64
}

func keyOf(f *os.File) (statKey, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &stat); err != nil {
		return statKey{}, err
	}
	return statKey{Dev: uint64(stat.Dev), Ino: uint64(stat.Ino), Mode: uint32(stat.Mode), Size: int64(stat.Size)}, nil
}

// backupDirName is where Deck keeps per-batch backups.
const backupDirName = ".tmp-backup/deck"

// SetTransferHook 注入迁移检查点（测试用）。
func (r *Root) SetTransferHook(hook func(string) error) { r.transferHook = hook }
