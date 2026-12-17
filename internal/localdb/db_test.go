package localdb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

const testAppID = 0x4445434b

func rawOpen(t *testing.T, path, mode string) *sql.DB {
	t.Helper()
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	u.RawQuery = "mode=" + mode + "&_pragma=busy_timeout(1000)"
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatalf("sql.Open(%s): %v", path, err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		t.Fatalf("Ping(%s): %v", path, err)
	}
	return db
}

func mustExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("Exec %q: %v", query, err)
	}
}

func assertDeckSchema(t *testing.T, path string) {
	t.Helper()
	raw := rawOpen(t, path, "ro")
	defer raw.Close()
	var appID, version int
	if err := raw.QueryRow("PRAGMA application_id").Scan(&appID); err != nil {
		t.Fatal(err)
	}
	if err := raw.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if appID != testAppID || version != 1 {
		t.Fatalf("application_id=0x%x user_version=%d, want 0x%x 1", appID, version, testAppID)
	}
	rows, err := raw.Query(`SELECT type, name FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var objects []string
	for rows.Next() {
		var typ, name string
		if err := rows.Scan(&typ, &name); err != nil {
			t.Fatal(err)
		}
		objects = append(objects, typ+":"+name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	wantObjects := []string{"table:day_prefs", "table:runtime_cache"}
	if !reflect.DeepEqual(objects, wantObjects) {
		t.Fatalf("用户对象 = %v, want %v", objects, wantObjects)
	}
	wantCols := map[string][]string{
		"day_prefs": {
			"vault_hash TEXT 1 1", "day TEXT 1 2", "folded_json TEXT 1 0",
			"expanded INTEGER 1 0", "ignored INTEGER 1 0",
		},
		"runtime_cache": {
			"kind TEXT 1 1", "executable TEXT 1 0", "version TEXT 1 0",
			"models_json TEXT 1 0", "default_model TEXT 1 0", "source TEXT 1 0",
			"complete INTEGER 1 0", "refreshed_at INTEGER 1 0",
		},
	}
	for table, want := range wantCols {
		info, err := raw.Query("PRAGMA table_info(" + table + ")")
		if err != nil {
			t.Fatal(err)
		}
		var cols []string
		for info.Next() {
			var cid, notNull, pk int
			var name, typ string
			var dflt sql.NullString
			if err := info.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
				t.Fatal(err)
			}
			cols = append(cols, fmt.Sprintf("%s %s %d %d", name, typ, notNull, pk))
		}
		if err := info.Err(); err != nil {
			t.Fatal(err)
		}
		info.Close()
		if !reflect.DeepEqual(cols, want) {
			t.Fatalf("%s 列 = %v, want %v", table, cols, want)
		}
	}
}

func createValidDeck(t *testing.T, dir string) string {
	t.Helper()
	db, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatalf("Open(%s): %v", dir, err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return Path(dir)
}

func dirSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		info, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				t.Fatal(err)
			}
			out[e.Name()] = "link:" + target
		case info.IsDir():
			out[e.Name()] = "dir:" + info.Mode().Perm().String()
		default:
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			out[e.Name()] = fmt.Sprintf("file:%v:%d:%x", info.Mode().Perm(), info.Size(), sha256.Sum256(data))
		}
	}
	return out
}

func expectRejected(t *testing.T, dir string, want error) {
	t.Helper()
	before := dirSnapshot(t, dir)
	_, err := Open(context.Background(), dir)
	if err == nil {
		t.Fatalf("Open 应拒绝 %s", dir)
	}
	if !errors.Is(err, want) {
		t.Fatalf("Open 错误 = %v, 期望 %v", err, want)
	}
	after := dirSnapshot(t, dir)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("拒绝后目录内容变化:\nbefore=%v\nafter=%v", before, after)
	}
}

func TestOpenCreateAndReopen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if got, want := Path(dir), filepath.Join(dir, "deck.db"); got != want {
		t.Fatalf("Path = %q, want %q", got, want)
	}
	db, err := Open(ctx, dir)
	if err != nil {
		t.Fatalf("Open fresh: %v", err)
	}
	path := Path(dir)
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("数据库模式 = %v, want regular 0600", info.Mode())
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "deck.db" {
		t.Fatalf("新建后目录残留: %v", entries)
	}
	assertDeckSchema(t, path)

	raw := rawOpen(t, path, "ro")
	var folded string
	if err := raw.QueryRow("SELECT folded_json FROM day_prefs WHERE vault_hash='h1' AND day='2026-12-17'").Scan(&folded); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("空表查询 = %v, want ErrNoRows", err)
	}
	raw.Close()
	raw = rawOpen(t, path, "rw")
	mustExec(t, raw, `INSERT INTO day_prefs(vault_hash, day, folded_json, expanded, ignored) VALUES(?, ?, ?, ?, ?)`,
		"h1", "2026-12-17", `["a"]`, 1, 0)
	raw.Close()

	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("第二次 Close: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	db2, err := Open(ctx, dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	raw = rawOpen(t, path, "ro")
	if err := raw.QueryRow("SELECT folded_json FROM day_prefs WHERE vault_hash='h1' AND day='2026-12-17'").Scan(&folded); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	if folded != `["a"]` {
		t.Fatalf("重开后 folded_json = %q", folded)
	}
	assertDeckSchema(t, path)
	if err := db2.Close(); err != nil {
		t.Fatalf("Close reopen: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("重新打开合法数据库改变了文件内容")
	}

	t.Run("existing valid empty database", func(t *testing.T) {
		emptyDir := t.TempDir()
		emptyPath := Path(emptyDir)
		seed := rawOpen(t, emptyPath, "rwc")
		mustExec(t, seed, "CREATE TABLE seed(x)")
		mustExec(t, seed, "DROP TABLE seed")
		seed.Close()
		check := rawOpen(t, emptyPath, "ro")
		var appID, version, count int
		if err := check.QueryRow("PRAGMA application_id").Scan(&appID); err != nil {
			t.Fatal(err)
		}
		if err := check.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
			t.Fatal(err)
		}
		if err := check.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name NOT LIKE 'sqlite_%'`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		check.Close()
		if appID != 0 || version != 0 || count != 0 {
			t.Fatalf("夹具不是合法空库: appID=%d version=%d objects=%d", appID, version, count)
		}
		got, err := Open(ctx, emptyDir)
		if err != nil {
			t.Fatalf("Open legal empty: %v", err)
		}
		if err := got.Close(); err != nil {
			t.Fatal(err)
		}
		assertDeckSchema(t, emptyPath)
		if entries, err := os.ReadDir(emptyDir); err != nil || len(entries) != 1 || entries[0].Name() != "deck.db" {
			t.Fatalf("初始化空库后目录残留: %v, err=%v", entries, err)
		}
	})
}

func TestOpenConcurrent(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"missing", "existing-empty"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			if mode == "existing-empty" {
				seed := rawOpen(t, Path(dir), "rwc")
				mustExec(t, seed, "CREATE TABLE seed(x)")
				mustExec(t, seed, "DROP TABLE seed")
				seed.Close()
			}
			const n = 8
			start := make(chan struct{})
			var wg sync.WaitGroup
			var mu sync.Mutex
			var errs []error
			for i := 0; i < n; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					db, err := Open(ctx, dir)
					if err != nil {
						mu.Lock()
						errs = append(errs, err)
						mu.Unlock()
						return
					}
					if err := db.Close(); err != nil {
						mu.Lock()
						errs = append(errs, err)
						mu.Unlock()
					}
				}()
			}
			close(start)
			wg.Wait()
			if len(errs) > 0 {
				t.Fatalf("并发 Open 失败: %v", errs)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0].Name() != "deck.db" {
				t.Fatalf("并发首启残留文件: %v", entries)
			}
			assertDeckSchema(t, Path(dir))
		})
	}
}

func TestOpenMissingInReadOnlyDir(t *testing.T) {
	ctx := context.Background()
	t.Run("existing read-only directory", func(t *testing.T) {
		dir := t.TempDir()
		sentinel := filepath.Join(dir, "keep.txt")
		if err := os.WriteFile(sentinel, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := dirSnapshot(t, dir)
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(dir, 0o700) })
		_, err := Open(ctx, dir)
		if err == nil {
			t.Fatal("只读目录缺失 deck.db 时 Open 应失败")
		}
		if !errors.Is(err, ErrReadOnly) {
			t.Fatalf("Open 错误 = %v, 期望 %v", err, ErrReadOnly)
		}
		after := dirSnapshot(t, dir)
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("只读目录内容变化:\nbefore=%v\nafter=%v", before, after)
		}
		if _, err := os.Lstat(Path(dir)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("只读目录不应生成 deck.db: %v", err)
		}
	})

	t.Run("missing directory under read-only parent", func(t *testing.T) {
		parent := t.TempDir()
		sentinel := filepath.Join(parent, "keep.txt")
		if err := os.WriteFile(sentinel, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := dirSnapshot(t, parent)
		if err := os.Chmod(parent, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(parent, 0o700) })
		dir := filepath.Join(parent, "newdesk")
		_, err := Open(ctx, dir)
		if err == nil {
			t.Fatal("只读父目录下创建缺失数据库应失败")
		}
		if !errors.Is(err, ErrReadOnly) {
			t.Fatalf("Open 错误 = %v, 期望 %v", err, ErrReadOnly)
		}
		after := dirSnapshot(t, parent)
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("只读父目录内容变化:\nbefore=%v\nafter=%v", before, after)
		}
		if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("只读父目录不应创建目录: %v", err)
		}
	})
}

func TestOpenRejectsForeignOrDamaged(t *testing.T) {
	ctx := context.Background()

	t.Run("directory", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(Path(dir), 0o700); err != nil {
			t.Fatal(err)
		}
		expectRejected(t, dir, ErrDir)
	})

	t.Run("symlink", func(t *testing.T) {
		targetDir := t.TempDir()
		target := createValidDeck(t, targetDir)
		targetBefore, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		if err := os.Symlink(target, Path(dir)); err != nil {
			t.Fatal(err)
		}
		expectRejected(t, dir, ErrSymlink)
		targetAfter, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(targetBefore, targetAfter) {
			t.Fatal("拒绝软链时改动了目标文件")
		}
	})

	t.Run("zero-byte", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(Path(dir), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		expectRejected(t, dir, ErrEmpty)
	})

	t.Run("not-sqlite", func(t *testing.T) {
		dir := t.TempDir()
		data := bytes.Repeat([]byte("this is not a sqlite file "), 200)
		if err := os.WriteFile(Path(dir), data, 0o600); err != nil {
			t.Fatal(err)
		}
		expectRejected(t, dir, ErrNotSQLite)
	})

	t.Run("corrupt-page", func(t *testing.T) {
		dir := t.TempDir()
		path := createValidDeck(t, dir)
		raw := rawOpen(t, path, "rw")
		for i := 0; i < 200; i++ {
			mustExec(t, raw, `INSERT INTO day_prefs(vault_hash, day, folded_json, expanded, ignored) VALUES(?, ?, ?, ?, ?)`,
				fmt.Sprintf("h%d", i), "2026-12-17", strings.Repeat("x", 400), 0, 0)
		}
		raw.Close()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(data) <= 8192 {
			t.Fatalf("测试数据库太小，无法构造损坏页: %d", len(data))
		}
		for i := 4096; i < 8192; i++ {
			data[i] = 0xff
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		expectRejected(t, dir, ErrCorrupt)
	})

	t.Run("foreign-table", func(t *testing.T) {
		dir := t.TempDir()
		raw := rawOpen(t, Path(dir), "rwc")
		mustExec(t, raw, `CREATE TABLE notes(id INTEGER PRIMARY KEY, body TEXT)`)
		mustExec(t, raw, `INSERT INTO notes(body) VALUES('keep')`)
		raw.Close()
		expectRejected(t, dir, ErrForeign)
	})

	t.Run("foreign-application-id", func(t *testing.T) {
		dir := t.TempDir()
		raw := rawOpen(t, Path(dir), "rwc")
		mustExec(t, raw, `CREATE TABLE notes(id INTEGER PRIMARY KEY)`)
		mustExec(t, raw, fmt.Sprintf("PRAGMA application_id = %d", 12345))
		raw.Close()
		expectRejected(t, dir, ErrForeign)
	})

	t.Run("version-too-high", func(t *testing.T) {
		dir := t.TempDir()
		path := createValidDeck(t, dir)
		raw := rawOpen(t, path, "rw")
		mustExec(t, raw, "PRAGMA user_version = 2")
		raw.Close()
		expectRejected(t, dir, ErrVersion)
	})

	t.Run("deck-app-id-wrong-schema", func(t *testing.T) {
		dir := t.TempDir()
		raw := rawOpen(t, Path(dir), "rwc")
		mustExec(t, raw, "CREATE TABLE other(x)")
		mustExec(t, raw, fmt.Sprintf("PRAGMA application_id = %d", testAppID))
		mustExec(t, raw, "PRAGMA user_version = 1")
		raw.Close()
		expectRejected(t, dir, ErrForeign)
	})

	t.Run("empty-app-id-with-version", func(t *testing.T) {
		dir := t.TempDir()
		raw := rawOpen(t, Path(dir), "rwc")
		mustExec(t, raw, "CREATE TABLE seed(x)")
		mustExec(t, raw, "DROP TABLE seed")
		mustExec(t, raw, "PRAGMA user_version = 1")
		raw.Close()
		expectRejected(t, dir, ErrForeign)
	})

	t.Run("deck-schema-extra-column", func(t *testing.T) {
		dir := t.TempDir()
		path := createValidDeck(t, dir)
		raw := rawOpen(t, path, "rw")
		mustExec(t, raw, "ALTER TABLE day_prefs ADD COLUMN extra TEXT")
		raw.Close()
		expectRejected(t, dir, ErrForeign)
	})

	t.Run("deck-schema-missing-table", func(t *testing.T) {
		dir := t.TempDir()
		path := createValidDeck(t, dir)
		raw := rawOpen(t, path, "rw")
		mustExec(t, raw, "DROP TABLE runtime_cache")
		raw.Close()
		expectRejected(t, dir, ErrForeign)
	})

	t.Run("locked", func(t *testing.T) {
		dir := t.TempDir()
		path := createValidDeck(t, dir)
		lock := rawOpen(t, path, "rw")
		conn, err := lock.Conn(ctx)
		if err != nil {
			lock.Close()
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(ctx, "BEGIN EXCLUSIVE"); err != nil {
			conn.Close()
			lock.Close()
			t.Fatalf("BEGIN EXCLUSIVE: %v", err)
		}
		t.Cleanup(func() {
			conn.ExecContext(context.Background(), "ROLLBACK")
			conn.Close()
			lock.Close()
		})
		before := dirSnapshot(t, dir)
		start := time.Now()
		_, err = Open(ctx, dir)
		if err == nil {
			t.Fatal("Open 应拒绝锁定数据库")
		}
		if !errors.Is(err, ErrLocked) {
			t.Fatalf("Open 锁定错误 = %v, 期望 %v", err, ErrLocked)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("锁定返回过慢: %v", elapsed)
		}
		after := dirSnapshot(t, dir)
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("锁定拒绝改动了目录: before=%v after=%v", before, after)
		}
	})

	t.Run("read-only", func(t *testing.T) {
		dir := t.TempDir()
		path := createValidDeck(t, dir)
		if err := os.Chmod(path, 0o444); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(path, 0o600) })
		expectRejected(t, dir, ErrReadOnly)
	})

	t.Run("read-only-parent-dir", func(t *testing.T) {
		dir := t.TempDir()
		createValidDeck(t, dir)
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(dir, 0o700) })
		expectRejected(t, dir, ErrReadOnly)
	})

	t.Run("read-only-parent-dir-empty", func(t *testing.T) {
		dir := t.TempDir()
		seed := rawOpen(t, Path(dir), "rwc")
		mustExec(t, seed, "CREATE TABLE seed(x)")
		mustExec(t, seed, "DROP TABLE seed")
		seed.Close()
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(dir, 0o700) })
		expectRejected(t, dir, ErrReadOnly)
	})
}

func TestOpenEscapedPath(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	dir := filepath.Join(base, "临时 库?#")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := Open(ctx, dir)
	if err != nil {
		t.Fatalf("Open escaped path: %v", err)
	}
	path := Path(dir)
	if path != filepath.Join(dir, "deck.db") {
		t.Fatalf("Path = %q", path)
	}
	if info, err := os.Lstat(path); err != nil {
		t.Fatal(err)
	} else if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("模式 = %v", info.Mode())
	}
	if entries, err := os.ReadDir(base); err != nil || len(entries) != 1 || entries[0].Name() != "临时 库?#" {
		t.Fatalf("父目录出现错误路径文件: %v, err=%v", entries, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != "deck.db" {
		t.Fatalf("目录残留: %v, err=%v", entries, err)
	}
	assertDeckSchema(t, path)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db2, err := Open(ctx, dir)
	if err != nil {
		t.Fatalf("reopen escaped path: %v", err)
	}
	if err := db2.Close(); err != nil {
		t.Fatal(err)
	}
	raw := rawOpen(t, path, "ro")
	var n int
	if err := raw.QueryRow("SELECT count(*) FROM day_prefs").Scan(&n); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	if n != 0 {
		t.Fatalf("新库 day_prefs 行数 = %d", n)
	}
}
