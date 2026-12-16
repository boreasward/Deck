package journal

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Snapshot identifies a journal by date, file identity and complete content.
type Snapshot struct {
	Day, Rel   string
	Exists     bool
	Raw        []byte
	Digest     [32]byte
	Dev, Inode uint64
	mode       uint32
}

func (s Snapshot) Same(other Snapshot) bool {
	return s.Day == other.Day && s.Rel == other.Rel && s.Exists == other.Exists && s.Dev == other.Dev && s.Inode == other.Inode && bytes.Equal(s.Raw, other.Raw)
}

func journalName(day string) (string, error) {
	if _, err := time.Parse("2006-01-02", day); err != nil {
		return "", fmt.Errorf("无效日记日期 %q", day)
	}
	return day + ".md", nil
}

func (r *Root) Read(day string) (Snapshot, error) {
	dir, err := walkDirs(r.dir, dailyDir, false)
	if err != nil {
		return Snapshot{}, err
	}
	defer dir.Close()
	return readAt(dir, day)
}

func readAt(dir *os.File, day string) (Snapshot, error) {
	name, err := journalName(day)
	if err != nil {
		return Snapshot{}, err
	}
	s := Snapshot{Day: day, Rel: dailyDir + "/" + name}
	f, err := openBounded(dir, name, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if errors.Is(err, unix.ENOENT) {
		return s, nil
	}
	if err != nil {
		return Snapshot{}, err
	}
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return Snapshot{}, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 {
		return Snapshot{}, fmt.Errorf("%s 须为单链接普通文件", s.Rel)
	}
	s.Raw, err = io.ReadAll(f)
	if err != nil {
		return Snapshot{}, err
	}
	s.Exists, s.Dev, s.Inode, s.mode = true, uint64(st.Dev), uint64(st.Ino), uint32(st.Mode)&0777
	s.Digest = sha256.Sum256(s.Raw)
	return s, nil
}

func walkDirs(parent *os.File, path string, create bool) (*os.File, error) {
	if parent == nil {
		return nil, errors.New("笔记库未打开")
	}
	current, err := openBounded(parent, ".", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	for _, name := range strings.Split(path, "/") {
		if name == "" || name == "." || name == ".." {
			current.Close()
			return nil, fmt.Errorf("无效目录 %q", path)
		}
		next, err := openBounded(current, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if create && errors.Is(err, unix.ENOENT) {
			err = unix.Mkdirat(int(current.Fd()), name, 0700)
			if err == nil {
				err = current.Sync()
			}
			if err == nil || errors.Is(err, unix.EEXIST) {
				next, err = openBounded(current, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
			}
		}
		current.Close()
		if err != nil {
			return nil, err
		}
		current = next
	}
	return current, nil
}

func (r *Root) withVaultLock(fn func(*os.File) error) error {
	dir, err := walkDirs(r.dir, backupDirName, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	// Advisory lock on the directory handle coordinates separate Deck instances.
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return fmt.Errorf("笔记库写入锁不可用: %w", err)
	}
	defer unix.Flock(int(dir.Fd()), unix.LOCK_UN)
	return fn(dir)
}

type Manifest struct {
	ID               string
	VaultID          VaultID
	Today, Yesterday string
	Before, After    [2][32]byte
	Phase            string
}

func openReadFile(dir *os.File, name string) ([]byte, error) {
	f, err := openBounded(dir, name, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s 须为普通文件", name)
	}
	return io.ReadAll(f)
}

func stagedFile(dir *os.File, name string, data []byte, mode os.FileMode) error {
	f, err := openBounded(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, mode)
	if err != nil {
		return err
	}
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func runCheckpoint(hook func(string) error, name string) error {
	if hook == nil {
		return nil
	}
	return hook(name)
}

func randomName() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// prepareBatch prepares a batch under the vault lock; Move uses prepareIn
// when the lock is already held.
func (r *Root) prepareBatch(a, b Snapshot, today, yesterday []byte, hook func(string) error) (Manifest, error) {
	var m Manifest
	err := r.withVaultLock(func(dir *os.File) error {
		var inner error
		m, inner = r.prepareIn(dir, a, b, today, yesterday, hook)
		return inner
	})
	return m, err
}

func (r *Root) prepareIn(dir *os.File, a, b Snapshot, today, yesterday []byte, hook func(string) error) (Manifest, error) {
	for _, s := range []Snapshot{a, b} {
		current, err := r.Read(s.Day)
		if err != nil {
			return Manifest{}, err
		}
		if !s.Exists || !s.Same(current) {
			return Manifest{}, fmt.Errorf("%s 日记已变更", s.Day)
		}
	}
	m := Manifest{ID: randomName(), VaultID: r.VaultID, Today: a.Day, Yesterday: b.Day, Phase: "prepared", Before: [2][32]byte{a.Digest, b.Digest}, After: [2][32]byte{sha256.Sum256(today), sha256.Sum256(yesterday)}}
	if err := unix.Mkdirat(int(dir.Fd()), m.ID, 0700); err != nil {
		return Manifest{}, err
	}
	batch, err := walkDirs(dir, m.ID, false)
	if err != nil {
		return Manifest{}, err
	}
	defer batch.Close()
	names := []string{"today.before", "yesterday.before", "today.after", "yesterday.after"}
	for i, data := range [][]byte{a.Raw, b.Raw, today, yesterday} {
		name := names[i]
		if err := runCheckpoint(hook, name); err != nil {
			return Manifest{}, err
		}
		if err := stagedFile(batch, name, data, 0600); err != nil {
			return Manifest{}, err
		}
		if err := runCheckpoint(hook, name+".verify"); err != nil {
			return Manifest{}, err
		}
		got, err := openReadFile(batch, name)
		if err != nil || !bytes.Equal(got, data) {
			return Manifest{}, fmt.Errorf("备份 %s 回读不符: %v", name, err)
		}
	}
	if err := batch.Sync(); err != nil {
		return Manifest{}, err
	}
	if err := runCheckpoint(hook, "manifest.json"); err != nil {
		return Manifest{}, err
	}
	if err := saveManifest(batch, m); err != nil {
		return Manifest{}, err
	}
	return m, dir.Sync()
}

func saveManifest(dir *os.File, m Manifest) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	temp := "manifest-" + randomName() + ".tmp"
	if err := stagedFile(dir, temp, data, 0600); err != nil {
		return err
	}
	if err := unix.Renameat(int(dir.Fd()), temp, int(dir.Fd()), "manifest.json"); err != nil {
		return err
	}
	return dir.Sync()
}

func (r *Root) manifests() ([]Manifest, error) {
	dir, err := walkDirs(r.dir, backupDirName, false)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return r.manifestsAt(dir)
}

func (r *Root) manifestsAt(dir *os.File) ([]Manifest, error) {
	dir, err := openBounded(dir, ".", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var result []Manifest
	for _, entry := range entries {
		id := entry.Name()
		if len(id) != 32 {
			continue
		}
		if _, err := hex.DecodeString(id); err != nil {
			continue
		}
		batch, err := walkDirs(dir, id, false)
		if err != nil {
			return nil, err
		}
		data, err := openReadFile(batch, "manifest.json")
		batch.Close()
		if errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var m Manifest
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, fmt.Errorf("批次 %s 的记录无效: %w", id, err)
		}
		if m.ID != id || m.VaultID != r.VaultID {
			return nil, fmt.Errorf("批次 %s 的库身份不符", id)
		}
		if _, err := journalName(m.Today); err != nil {
			return nil, err
		}
		if _, err := journalName(m.Yesterday); err != nil {
			return nil, err
		}
		result = append(result, m)
	}
	return result, nil
}

func (r *Root) BackupPath(id string) string { return filepath.Join(r.Path, backupDirName, id) }
