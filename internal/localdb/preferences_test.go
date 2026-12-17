package localdb

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"
)

func openTestDB(t *testing.T) (*DB, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db, dir
}

func lockDatabase(t *testing.T, path string) func() {
	t.Helper()
	ctx := context.Background()
	raw := rawOpen(t, path, "rw")
	conn, err := raw.Conn(ctx)
	if err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, "BEGIN EXCLUSIVE"); err != nil {
		conn.Close()
		raw.Close()
		t.Fatalf("BEGIN EXCLUSIVE: %v", err)
	}
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		conn.ExecContext(context.Background(), "ROLLBACK")
		conn.Close()
		raw.Close()
	}
	t.Cleanup(release)
	return release
}

func TestPrefsReadPatchAndIsolation(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	const hash = "hash-a"
	const day = "2026-12-17"

	got, ok, err := db.ReadPrefs(ctx, hash, day)
	if err != nil || ok {
		t.Fatalf("空库 ReadPrefs = %+v ok=%v err=%v, want zero,false,nil", got, ok, err)
	}
	if len(got.Folded) != 0 || got.Expanded || got.Ignored {
		t.Fatalf("空库 ReadPrefs = %+v", got)
	}

	folded := []string{"keep", "group"}
	expanded := true
	ignored := false
	if err := db.PatchPrefs(ctx, hash, day, Patch{Folded: &folded, Expanded: &expanded, Ignored: &ignored}); err != nil {
		t.Fatalf("PatchPrefs: %v", err)
	}
	got, ok, err = db.ReadPrefs(ctx, hash, day)
	if err != nil || !ok {
		t.Fatalf("ReadPrefs ok=%v err=%v", ok, err)
	}
	if !slices.Equal(got.Folded, []string{"keep", "group"}) || !got.Expanded || got.Ignored {
		t.Fatalf("ReadPrefs = %+v", got)
	}

	// 按库与日期隔离。
	if _, ok, err := db.ReadPrefs(ctx, hash, "2026-12-18"); err != nil || ok {
		t.Fatalf("次日 = ok=%v err=%v, want 未找到", ok, err)
	}
	if _, ok, err := db.ReadPrefs(ctx, "hash-b", day); err != nil || ok {
		t.Fatalf("其他库 = ok=%v err=%v, want 未找到", ok, err)
	}
	onlyIgnored := true
	if err := db.PatchPrefs(ctx, hash, "2026-12-18", Patch{Ignored: &onlyIgnored}); err != nil {
		t.Fatalf("PatchPrefs missing row: %v", err)
	}
	next, ok, err := db.ReadPrefs(ctx, hash, "2026-12-18")
	if err != nil || !ok || len(next.Folded) != 0 || next.Expanded || !next.Ignored {
		t.Fatalf("次日偏好 = %+v ok=%v err=%v", next, ok, err)
	}

	// 逐字段更新保留显式 false、空列表和未修改字段。
	empty := []string{}
	expanded = false
	if err := db.PatchPrefs(ctx, hash, day, Patch{Folded: &empty, Expanded: &expanded}); err != nil {
		t.Fatalf("PatchPrefs partial: %v", err)
	}
	got, ok, err = db.ReadPrefs(ctx, hash, day)
	if err != nil || !ok {
		t.Fatalf("ReadPrefs after partial ok=%v err=%v", ok, err)
	}
	if got.Folded == nil || len(got.Folded) != 0 || got.Expanded || got.Ignored {
		t.Fatalf("部分更新结果 = %+v", got)
	}
	raw := rawOpen(t, Path(dir), "ro")
	var foldedJSON string
	var expandedInt, ignoredInt int
	if err := raw.QueryRow(`SELECT folded_json, expanded, ignored FROM day_prefs WHERE vault_hash=? AND day=?`, hash, day).
		Scan(&foldedJSON, &expandedInt, &ignoredInt); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	if foldedJSON != "[]" || expandedInt != 0 || ignoredInt != 0 {
		t.Fatalf("原始行 = %q %d %d, want [] 0 0", foldedJSON, expandedInt, ignoredInt)
	}
	if err := db.PatchPrefs(ctx, hash, day, Patch{}); err != nil {
		t.Fatalf("空 PatchPrefs: %v", err)
	}
	if err := db.PatchPrefs(ctx, "hash-empty", day, Patch{}); err != nil {
		t.Fatalf("缺失行空 PatchPrefs: %v", err)
	}
	if _, ok, err := db.ReadPrefs(ctx, "hash-empty", day); err != nil || ok {
		t.Fatalf("空补丁不应插入行: ok=%v err=%v", ok, err)
	}
	if err := db.PatchPrefs(ctx, hash, day, Patch{Ignored: &onlyIgnored}); err != nil {
		t.Fatalf("PatchPrefs ignored: %v", err)
	}
	got, _, err = db.ReadPrefs(ctx, hash, day)
	if err != nil || len(got.Folded) != 0 || got.Expanded || !got.Ignored {
		t.Fatalf("更新 ignored 后 = %+v, err=%v", got, err)
	}

	// 重开数据库后偏好仍在。
	persistFolded := []string{"x", "y"}
	yes := true
	if err := db.PatchPrefs(ctx, "hash-persist", day, Patch{Folded: &persistFolded, Expanded: &yes, Ignored: &yes}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db2, err := Open(ctx, dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer db2.Close()
	got, ok, err = db2.ReadPrefs(ctx, "hash-persist", day)
	if err != nil || !ok || !slices.Equal(got.Folded, []string{"x", "y"}) || !got.Expanded || !got.Ignored {
		t.Fatalf("重开后偏好 = %+v ok=%v err=%v", got, ok, err)
	}
}

func TestPrefsImportOnlyMissing(t *testing.T) {
	ctx := context.Background()
	db, _ := openTestDB(t)
	const hash = "hash-import"
	const day = "2026-12-17"

	original := Prefs{Folded: []string{"legacy"}, Expanded: true, Ignored: true}
	if err := db.ImportPrefs(ctx, hash, day, original); err != nil {
		t.Fatalf("ImportPrefs: %v", err)
	}
	got, ok, err := db.ReadPrefs(ctx, hash, day)
	if err != nil || !ok || !slices.Equal(got.Folded, []string{"legacy"}) || !got.Expanded || !got.Ignored {
		t.Fatalf("导入后 = %+v ok=%v err=%v", got, ok, err)
	}

	// 已有行时导入不得覆盖。
	newer := Prefs{Folded: []string{"new"}, Expanded: false, Ignored: false}
	if err := db.ImportPrefs(ctx, hash, day, newer); err != nil {
		t.Fatalf("重复 ImportPrefs: %v", err)
	}
	got, _, err = db.ReadPrefs(ctx, hash, day)
	if err != nil || !slices.Equal(got.Folded, []string{"legacy"}) || !got.Expanded || !got.Ignored {
		t.Fatalf("重复导入覆盖了已有值: %+v err=%v", got, err)
	}

	// 新偏好写入后，旧导入仍不能替换。
	updated := []string{"updated"}
	no := false
	if err := db.PatchPrefs(ctx, hash, day, Patch{Folded: &updated, Ignored: &no}); err != nil {
		t.Fatal(err)
	}
	if err := db.ImportPrefs(ctx, hash, day, Prefs{Folded: []string{"older"}, Expanded: true, Ignored: true}); err != nil {
		t.Fatal(err)
	}
	got, _, err = db.ReadPrefs(ctx, hash, day)
	if err != nil || !slices.Equal(got.Folded, []string{"updated"}) || !got.Expanded || got.Ignored {
		t.Fatalf("导入替换了新值: %+v err=%v", got, err)
	}

	// 缺失的其他键正常插入。
	if err := db.ImportPrefs(ctx, "hash-other", day, Prefs{Folded: []string{"o"}, Ignored: true}); err != nil {
		t.Fatal(err)
	}
	got, ok, err = db.ReadPrefs(ctx, "hash-other", day)
	if err != nil || !ok || !slices.Equal(got.Folded, []string{"o"}) || got.Expanded || !got.Ignored {
		t.Fatalf("其他键导入 = %+v ok=%v err=%v", got, ok, err)
	}
}

func TestPrefsConcurrentImportAndPatch(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	const hash = "hash-concurrent"
	const day = "2026-12-17"

	const n = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			p := Prefs{Folded: []string{string(rune('a' + i))}, Expanded: i%2 == 0, Ignored: i%2 == 1}
			if err := db.ImportPrefs(ctx, hash, day, p); err != nil {
				errs <- err
			}
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("并发 ImportPrefs: %v", err)
	}
	got, ok, err := db.ReadPrefs(ctx, hash, day)
	if err != nil || !ok {
		t.Fatalf("并发导入后 ok=%v err=%v", ok, err)
	}
	if len(got.Folded) != 1 {
		t.Fatalf("并发导入后 folded = %v", got.Folded)
	}
	var count int
	check := rawOpen(t, Path(dir), "ro")
	if err := check.QueryRow(`SELECT count(*) FROM day_prefs WHERE vault_hash=? AND day=?`, hash, day).Scan(&count); err != nil {
		t.Fatal(err)
	}
	check.Close()
	if count != 1 {
		t.Fatalf("并发导入后行数 = %d", count)
	}

	// 针对缺失行的并发字段补丁合并各字段，不相互覆盖。
	f := []string{"keep"}
	ex := true
	ig := true
	start = make(chan struct{})
	errs = make(chan error, 3)
	var patches sync.WaitGroup
	patches.Add(3)
	go func() {
		defer patches.Done()
		<-start
		if err := db.PatchPrefs(ctx, "hash-merge", day, Patch{Folded: &f}); err != nil {
			errs <- err
		}
	}()
	go func() {
		defer patches.Done()
		<-start
		if err := db.PatchPrefs(ctx, "hash-merge", day, Patch{Expanded: &ex}); err != nil {
			errs <- err
		}
	}()
	go func() {
		defer patches.Done()
		<-start
		if err := db.PatchPrefs(ctx, "hash-merge", day, Patch{Ignored: &ig}); err != nil {
			errs <- err
		}
	}()
	close(start)
	patches.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("并发 PatchPrefs: %v", err)
	}
	got, ok, err = db.ReadPrefs(ctx, "hash-merge", day)
	if err != nil || !ok || !slices.Equal(got.Folded, []string{"keep"}) || !got.Expanded || !got.Ignored {
		t.Fatalf("并发字段补丁结果 = %+v ok=%v err=%v", got, ok, err)
	}
}

func TestPrefsToggleIgnoredDuringLockedDB(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	const hash = "hash-lock"
	const day = "2026-12-17"
	yes := true
	if err := db.PatchPrefs(ctx, hash, day, Patch{Ignored: &yes}); err != nil {
		t.Fatal(err)
	}
	release := lockDatabase(t, Path(dir))
	no := false
	start := time.Now()
	err := db.PatchPrefs(ctx, hash, day, Patch{Ignored: &no})
	if err == nil {
		release()
		t.Fatal("锁定期间 PatchPrefs 应失败")
	}
	if time.Since(start) > 3*time.Second {
		release()
		t.Fatalf("锁定写入等待过久: %v", time.Since(start))
	}
	release()
	got, ok, err := db.ReadPrefs(ctx, hash, day)
	if err != nil || !ok || !got.Ignored {
		t.Fatalf("失败写入改变了持久值: %+v ok=%v err=%v", got, ok, err)
	}
	if err := db.PatchPrefs(ctx, hash, day, Patch{Ignored: &no}); err != nil {
		t.Fatalf("解锁后重试: %v", err)
	}
	got, _, err = db.ReadPrefs(ctx, hash, day)
	if err != nil || got.Ignored {
		t.Fatalf("解锁后重试结果 = %+v err=%v", got, err)
	}
}

func TestPrefsClosedDBAndCorruptRow(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.ReadPrefs(ctx, "h", "2026-12-17"); err == nil {
		t.Fatal("关闭后 ReadPrefs 应失败")
	}
	folded := []string{"a"}
	if err := db.PatchPrefs(ctx, "h", "2026-12-17", Patch{Folded: &folded}); err == nil {
		t.Fatal("关闭后 PatchPrefs 应失败")
	}
	if err := db.ImportPrefs(ctx, "h", "2026-12-17", Prefs{Folded: folded}); err == nil {
		t.Fatal("关闭后 ImportPrefs 应失败")
	}

	db2, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	raw := rawOpen(t, Path(dir), "rw")
	mustExec(t, raw, `INSERT INTO day_prefs(vault_hash, day, folded_json, expanded, ignored) VALUES(?, ?, ?, ?, ?)`,
		"corrupt", "2026-12-17", "{bad json", 0, 0)
	mustExec(t, raw, `INSERT INTO day_prefs(vault_hash, day, folded_json, expanded, ignored) VALUES(?, ?, ?, ?, ?)`,
		"null-folded", "2026-12-17", "null", 0, 0)
	raw.Close()
	if _, _, err := db2.ReadPrefs(ctx, "corrupt", "2026-12-17"); err == nil {
		t.Fatal("损坏的 folded_json 应报告错误")
	}
	got, ok, err := db2.ReadPrefs(ctx, "null-folded", "2026-12-17")
	if err != nil || !ok || len(got.Folded) != 0 {
		t.Fatalf("null folded_json = %+v ok=%v err=%v", got, ok, err)
	}
}
