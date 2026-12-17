package localdb

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"deck/internal/probe"
)

func sampleCatalog(kind string, refreshed int64) probe.Catalog {
	return probe.Catalog{
		Kind:         kind,
		Executable:   "/isolated/bin/" + kind,
		Version:      "1.2.3",
		Models:       []string{"provider-a/shared", "provider-b/shared"},
		DefaultModel: "provider-b/shared",
		Source:       "pi --list-models",
		Complete:     true,
		RefreshedAt:  refreshed,
	}
}

func TestCatalogWriteReadAndReopen(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)

	got, ok, err := db.ReadCatalog(ctx, "pi")
	if err != nil || ok {
		t.Fatalf("空库 ReadCatalog = %+v ok=%v err=%v, want zero,false,nil", got, ok, err)
	}
	if got.Kind != "" || len(got.Models) != 0 {
		t.Fatalf("空库 catalog = %+v", got)
	}

	first := sampleCatalog("pi", 1766000000)
	if err := db.WriteCatalog(ctx, first); err != nil {
		t.Fatalf("WriteCatalog: %v", err)
	}
	got, ok, err = db.ReadCatalog(ctx, "pi")
	if err != nil || !ok {
		t.Fatalf("ReadCatalog ok=%v err=%v", ok, err)
	}
	if got.Kind != first.Kind || got.Executable != first.Executable || got.Version != first.Version ||
		!slices.Equal(got.Models, first.Models) || got.DefaultModel != first.DefaultModel ||
		got.Source != first.Source || got.Complete != first.Complete || got.RefreshedAt != first.RefreshedAt {
		t.Fatalf("ReadCatalog = %+v, want %+v", got, first)
	}

	// 另一运行时互不影响。
	if _, ok, err := db.ReadCatalog(ctx, "claude"); err != nil || ok {
		t.Fatalf("其他 kind = ok=%v err=%v", ok, err)
	}
	second := probe.Catalog{
		Kind:        "claude",
		Executable:  "/isolated/bin/claude",
		Version:     "2.0.0",
		Source:      "claude settings",
		Complete:    false,
		RefreshedAt: 1766000100,
	}
	if err := db.WriteCatalog(ctx, second); err != nil {
		t.Fatalf("WriteCatalog claude: %v", err)
	}
	got, ok, err = db.ReadCatalog(ctx, "claude")
	if err != nil || !ok {
		t.Fatalf("ReadCatalog claude ok=%v err=%v", ok, err)
	}
	if got.Models == nil || len(got.Models) != 0 || got.DefaultModel != "" || got.Complete {
		t.Fatalf("部分清单 = %+v", got)
	}
	if got.Kind != second.Kind || got.Executable != second.Executable || got.Version != second.Version ||
		got.Source != second.Source || got.RefreshedAt != second.RefreshedAt {
		t.Fatalf("部分清单字段 = %+v, want %+v", got, second)
	}

	// 同一 kind 覆盖更新，不产生重复行。
	updated := sampleCatalog("pi", 1766000200)
	updated.Version = "1.2.4"
	updated.Complete = false
	updated.DefaultModel = ""
	updated.Models = nil
	if err := db.WriteCatalog(ctx, updated); err != nil {
		t.Fatalf("覆盖 WriteCatalog: %v", err)
	}
	got, ok, err = db.ReadCatalog(ctx, "pi")
	if err != nil || !ok {
		t.Fatalf("覆盖后 ok=%v err=%v", ok, err)
	}
	if got.Version != "1.2.4" || got.Complete || got.DefaultModel != "" || len(got.Models) != 0 || got.RefreshedAt != 1766000200 {
		t.Fatalf("覆盖后 = %+v", got)
	}
	raw := rawOpen(t, Path(dir), "ro")
	var count int
	if err := raw.QueryRow(`SELECT count(*) FROM runtime_cache WHERE kind='pi'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	if count != 1 {
		t.Fatalf("pi 缓存行数 = %d", count)
	}

	// Close/重开后缓存仍在。
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db2, err := Open(ctx, dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer db2.Close()
	got, ok, err = db2.ReadCatalog(ctx, "pi")
	if err != nil || !ok {
		t.Fatalf("重开后 pi ok=%v err=%v", ok, err)
	}
	if got.Version != "1.2.4" || got.Complete || got.RefreshedAt != 1766000200 {
		t.Fatalf("重开后 pi = %+v", got)
	}
	got, ok, err = db2.ReadCatalog(ctx, "claude")
	if err != nil || !ok || got.Source != "claude settings" || got.Complete || got.RefreshedAt != 1766000100 {
		t.Fatalf("重开后 claude = %+v ok=%v err=%v", got, ok, err)
	}
}

func TestCatalogLockedFailureKeepsPrevious(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	first := sampleCatalog("pi", 1766001000)
	if err := db.WriteCatalog(ctx, first); err != nil {
		t.Fatalf("WriteCatalog: %v", err)
	}
	release := lockDatabase(t, Path(dir))
	failed := sampleCatalog("pi", 1766002000)
	failed.Version = "9.9.9"
	start := time.Now()
	err := db.WriteCatalog(ctx, failed)
	if err == nil {
		release()
		t.Fatal("锁定期间 WriteCatalog 应失败")
	}
	if time.Since(start) > 3*time.Second {
		release()
		t.Fatalf("锁定写入等待过久: %v", time.Since(start))
	}
	release()
	got, ok, err := db.ReadCatalog(ctx, "pi")
	if err != nil || !ok || got.Version != first.Version || got.RefreshedAt != first.RefreshedAt {
		t.Fatalf("失败写入改变了缓存: %+v ok=%v err=%v", got, ok, err)
	}
}

func TestCatalogClosedAndCorruptRow(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.ReadCatalog(ctx, "pi"); err == nil {
		t.Fatal("关闭后 ReadCatalog 应失败")
	}
	if err := db.WriteCatalog(ctx, sampleCatalog("pi", 1)); err == nil {
		t.Fatal("关闭后 WriteCatalog 应失败")
	}
	db2, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	raw := rawOpen(t, Path(dir), "rw")
	mustExec(t, raw, `INSERT INTO runtime_cache(kind, executable, version, models_json, default_model, source, complete, refreshed_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)`, "corrupt", "/x", "1", "{bad", "", "", 0, 1)
	mustExec(t, raw, `INSERT INTO runtime_cache(kind, executable, version, models_json, default_model, source, complete, refreshed_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)`, "null-models", "/x", "1", "null", "", "", 0, 1)
	raw.Close()
	if _, _, err := db2.ReadCatalog(ctx, "corrupt"); err == nil {
		t.Fatal("损坏的 models_json 应报告错误")
	}
	got, ok, err := db2.ReadCatalog(ctx, "null-models")
	if err != nil || !ok || len(got.Models) != 0 {
		t.Fatalf("null models_json = %+v ok=%v err=%v", got, ok, err)
	}
}

func TestCatalogConcurrentKinds(t *testing.T) {
	ctx := context.Background()
	db, _ := openTestDB(t)
	const rounds = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, 2*rounds)
	for _, kind := range []string{"pi", "claude"} {
		wg.Add(1)
		go func(kind string) {
			defer wg.Done()
			<-start
			for i := 0; i < rounds; i++ {
				c := sampleCatalog(kind, int64(1000+i))
				c.Version = kind + "-v"
				if err := db.WriteCatalog(ctx, c); err != nil {
					errs <- err
					return
				}
				if _, ok, err := db.ReadCatalog(ctx, kind); err != nil {
					errs <- err
					return
				} else if !ok {
					errs <- ErrClosed
					return
				}
			}
		}(kind)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("并发读写缓存: %v", err)
	}
	for _, kind := range []string{"pi", "claude"} {
		got, ok, err := db.ReadCatalog(ctx, kind)
		if err != nil || !ok || got.Kind != kind || !slices.Equal(got.Models, []string{"provider-a/shared", "provider-b/shared"}) {
			t.Fatalf("并发后 %s = %+v ok=%v err=%v", kind, got, ok, err)
		}
	}
}
