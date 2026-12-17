package main

import (
	"context"
	"database/sql"
	"deck/internal/localdb"
	"deck/internal/probe"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func lockDatabase(t *testing.T, dir, mode string) func() {
	t.Helper()
	db, err := sql.Open("sqlite", localdb.Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("BEGIN " + mode); err != nil {
		t.Fatal(err)
	}
	return func() {
		if _, err := db.Exec("ROLLBACK"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStorageFirstReadLocked(t *testing.T) {
	for _, mode := range []string{"EXCLUSIVE", "IMMEDIATE"} {
		t.Run(mode, func(t *testing.T) {
			b := newDeck(t.TempDir())
			defer b.close()
			b.legacyDir = t.TempDir()
			day := Day{Vault: newVault(t), Date: "2026-12-17"}
			k := keyFor(day.Vault, day.Date)
			file := filepath.Join(b.legacyDir, "preferences", k.hash, k.day+".json")
			if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			writeSample(t, file, `{"folded":["keep"],"completedExpanded":true}`)
			unlock := lockDatabase(t, b.dir, mode)
			initial := b.readPrefs(day.Vault, day.Date)
			if b.config().DatabaseError == "" {
				t.Fatal("未注入锁定故障")
			}
			unlock()
			ignored := true
			b.patchPrefs(day, localdb.Patch{Ignored: &ignored})
			p, ok, err := b.storage.db.ReadPrefs(t.Context(), k.hash, k.day)
			if !initial.Expanded || !ok || err != nil || !p.Expanded || !p.Ignored || len(p.Folded) != 1 || p.Folded[0] != "keep" || b.config().DatabaseError != "" {
				t.Fatal(initial, p, err, b.config().DatabaseError)
			}
		})
	}
}

func TestStorageIndependentFailures(t *testing.T) {
	b := newDeck(t.TempDir())
	defer b.close()
	first, second := Day{Vault: newVault(t), Date: "2026-12-16"}, Day{Vault: newVault(t), Date: "2026-12-17"}
	for _, day := range []Day{first, second} {
		b.readPrefs(day.Vault, day.Date)
	}
	refresh := func() {
		b.refreshKind("pi", func(context.Context, string) (probe.Catalog, error) {
			return probe.Catalog{Kind: "pi", Models: []string{"demo"}}, nil
		})
	}
	unlock := lockDatabase(t, b.dir, "IMMEDIATE")
	v := true
	for _, day := range []Day{first, second} {
		b.patchPrefs(day, localdb.Patch{Expanded: &v})
	}
	refresh()
	unlock()
	for _, day := range []Day{first, second} {
		b.patchPrefs(day, localdb.Patch{})
		if b.config().DatabaseError == "" {
			t.Fatal("模型缓存仍未写入")
		}
	}
	refresh()
	if err := b.config().DatabaseError; err != "" {
		t.Fatal(err)
	}
}

func TestStorageLegacyOffline(t *testing.T) {
	dir := t.TempDir()
	legacy := t.TempDir()
	v := newVault(t)
	key := keyFor(v, "2026-12-17")
	file := filepath.Join(legacy, "preferences", key.hash, key.day+".json")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	const original = `{"folded":["keep"],"completedExpanded":true}`
	writeSample(t, file, original)
	db := filepath.Join(dir, "deck.db")
	writeSample(t, db, "bad")
	b := openDeck(dir, legacy, probe.Host{}, false)
	defer b.close()
	b.session.SetClock(func() time.Time { return time.Date(2026, 12, 17, 9, 0, 0, 0, time.Local) })
	if _, err := b.Save(Change{Type: "path", Key: "vaultPath", Path: v}); err != nil {
		t.Fatal(err)
	}
	writeSample(t, filepath.Join(v, "01-journal/daily/2026-12-16.md"), "## Herdr Todos\n- [ ] item\n")
	if r := submit(t, b, getDay(t, b), Command{Type: "ignore"}); r.Problem != "" {
		t.Fatal(r)
	}
	if err := os.Remove(db); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RetryDatabase(); err != nil {
		t.Fatal(err)
	}
	d := getDay(t, b)
	if len(d.Candidates) != 0 || !d.Expanded || len(d.Folded) != 1 || d.Folded[0] != "keep" || readSample(t, file) != original {
		t.Fatal(d)
	}
}
func TestStorageLastGoodCatalog(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "deck.db")
	writeSample(t, path, "bad")
	b := newDeck(dir)
	defer b.close()
	b.refreshKind("pi", func(context.Context, string) (probe.Catalog, error) {
		return probe.Catalog{Kind: "pi", Models: []string{"a"}, DefaultModel: "a", Complete: true}, nil
	})
	b.refreshKind("pi", func(context.Context, string) (probe.Catalog, error) {
		return probe.Catalog{Kind: "pi", Models: []string{"b"}}, errors.New("离线")
	})
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RetryDatabase(); err != nil {
		t.Fatal(err)
	}
	b.close()
	re := newDeck(dir)
	defer re.close()
	c, err := re.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if p := c.Discovered[0]; !p.Stale || p.DefaultModel != "a" || len(p.Models) != 1 || p.Models[0] != "a" {
		t.Fatal(p)
	}
}

func TestStorageMalformedPreference(t *testing.T) {
	for _, source := range []string{"legacy", "sqlite"} {
		t.Run(source, func(t *testing.T) {
			dir := t.TempDir()
			b := newDeck(dir)
			defer b.close()
			b.legacyDir = t.TempDir()
			v := newVault(t)
			b.session.SetClock(func() time.Time { return time.Date(2026, 12, 17, 9, 0, 0, 0, time.Local) })
			if _, err := b.Save(Change{Type: "path", Key: "vaultPath", Path: v}); err != nil {
				t.Fatal(err)
			}
			k := keyFor(v, "2026-12-17")
			file := filepath.Join(b.legacyDir, "preferences", k.hash, k.day+".json")
			if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			writeSample(t, file, "{")
			if source == "sqlite" {
				db, err := sql.Open("sqlite", localdb.Path(dir))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if _, err := db.Exec(`INSERT INTO day_prefs(vault_hash,day,folded_json,expanded,ignored) VALUES(?,?,'{',0,1)`, k.hash, k.day); err != nil {
					t.Fatal(err)
				}
			}
			day := getDay(t, b)
			if day.PreferenceWarning == "" || b.config().DatabaseError != "" {
				t.Fatal(day.PreferenceWarning, b.config().DatabaseError)
			}
			if err := b.Preferences(day.Scope, nil, true); err != nil {
				t.Fatal(err)
			}
			b.close()
			re := newDeck(dir)
			defer re.close()
			p, ok, err := re.storage.db.ReadPrefs(t.Context(), k.hash, k.day)
			if err != nil || !ok || !p.Expanded || p.Ignored != (source == "sqlite") || readSample(t, file) != "{" {
				t.Fatal(p, ok, err)
			}
		})
	}
}
