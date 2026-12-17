package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"time"

	"deck/internal/localdb"
	"deck/internal/workspace"
)

// Deck.mu serializes a day's snapshot with its pending field edits. Database
// re-opening happens outside that lock so the journal stays usable meanwhile.
type dayKey struct{ hash, day string }
type dayPrefs struct {
	vault   string
	err     error
	value   localdb.Prefs
	pending localdb.Patch
}
type preferenceStore struct {
	db         *localdb.DB
	openErr    error
	catalogErr map[string]error
	days       map[dayKey]*dayPrefs
}

func malformedPreference(err error) bool {
	return errors.Is(err, workspace.ErrInvalidPreference) || errors.Is(err, localdb.ErrInvalidFolded)
}

func (s *preferenceStore) problem() string {
	if s.openErr != nil {
		return s.openErr.Error()
	}
	for _, kind := range kinds {
		if err := s.catalogErr[kind]; err != nil {
			return err.Error()
		}
	}
	var message string
	for _, p := range s.days {
		if p.err != nil && !malformedPreference(p.err) && (message == "" || p.err.Error() < message) {
			message = p.err.Error()
		}
	}
	return message
}

func keyFor(vault, date string) dayKey {
	return dayKey{fmt.Sprintf("%x", sha256.Sum256([]byte(vault))), date}
}

func (b *Deck) readPrefs(vault, date string) localdb.Prefs {
	k := keyFor(vault, date)
	if p := b.storage.days[k]; p != nil {
		return p.value
	}
	p := &dayPrefs{vault: vault}
	b.storage.days[k] = p
	ctx, cancel := context.WithTimeout(b.ctx, 500*time.Millisecond)
	defer cancel()
	p.value, p.err = b.loadPrefs(ctx, vault, k)
	if p.err != nil {
		b.changed()
	}
	return p.value
}

// On a read failure the old JSON is only a display fallback. Never import or
// insert until we know whether SQLite already has authoritative values.
func (b *Deck) loadPrefs(ctx context.Context, vault string, k dayKey) (localdb.Prefs, error) {
	db := b.storage.db
	var readErr error
	if db != nil {
		value, ok, err := db.ReadPrefs(ctx, k.hash, k.day)
		if ok {
			return value, err
		}
		readErr = err
	}
	legacy, err := workspace.ReadLegacyPreferences(b.legacyDir, vault, k.day)
	if err != nil && readErr != nil {
		return localdb.Prefs{}, readErr
	}
	if err != nil {
		return localdb.Prefs{}, err
	}
	if legacy == nil {
		return localdb.Prefs{}, readErr
	}
	value := localdb.Prefs{Folded: legacy.Folded(), Expanded: legacy.CompletedExpanded(), Ignored: legacy.Ignored(k.day)}
	if db == nil || readErr != nil {
		return value, readErr
	}
	if err = db.ImportPrefs(ctx, k.hash, k.day, value); err != nil {
		return value, err
	}
	actual, _, err := db.ReadPrefs(ctx, k.hash, k.day)
	if err != nil {
		return value, err
	}
	return actual, nil
}

func (p *dayPrefs) apply(change localdb.Patch) {
	if change.Folded != nil {
		v := slices.Clone(*change.Folded)
		p.pending.Folded = &v
		p.value.Folded = v
	}
	if change.Expanded != nil {
		p.pending.Expanded = change.Expanded
		p.value.Expanded = *change.Expanded
	}
	if change.Ignored != nil {
		p.pending.Ignored = change.Ignored
		p.value.Ignored = *change.Ignored
	}
}

func (b *Deck) flushPrefs(ctx context.Context, k dayKey, p *dayPrefs, reload bool) error {
	if reload {
		value, err := b.loadPrefs(ctx, p.vault, k)
		if err != nil {
			// Only an explicit edit can supersede a malformed record. Never
			// treat an inaccessible or locked source as an empty preference.
			if !malformedPreference(err) || p.pending == (localdb.Patch{}) {
				return err
			}
			if errors.Is(err, localdb.ErrInvalidFolded) && p.pending.Folded == nil {
				folded := []string{}
				p.pending.Folded = &folded
			}
		}
		p.value = value
		p.apply(p.pending)
	}
	if p.pending == (localdb.Patch{}) {
		return nil
	}
	if err := b.storage.db.PatchPrefs(ctx, k.hash, k.day, p.pending); err != nil {
		return err
	}
	p.pending = localdb.Patch{}
	return nil
}

func (b *Deck) patchPrefs(day Day, patch localdb.Patch) {
	k := keyFor(day.Vault, day.Date)
	p := b.storage.days[k]
	p.apply(patch)
	if b.storage.db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(b.ctx, 500*time.Millisecond)
	defer cancel()
	previous := b.storage.problem()
	p.err = b.flushPrefs(ctx, k, p, p.err != nil)
	if previous != b.storage.problem() {
		b.changed()
	}
}

func (b *Deck) RetryDatabase() (Config, error) {
	b.mu.Lock()
	err := b.startup
	b.mu.Unlock()
	if err != nil {
		return Config{}, err
	}
	ctx, cancel := context.WithTimeout(b.ctx, 3*time.Second)
	defer cancel()
	db, err := localdb.Open(ctx, b.dir)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.storage.openErr = err
	if err != nil {
		b.changed()
		return b.config(), err
	}
	if err = b.ctx.Err(); err != nil {
		db.Close()
		return Config{}, err
	}
	old := b.storage.db
	b.storage.db = db
	if old != nil {
		old.Close()
	}
	for k, p := range b.storage.days {
		if p.pending == (localdb.Patch{}) && p.err == nil {
			delete(b.storage.days, k)
			continue
		}
		p.err = b.flushPrefs(ctx, k, p, true)
	}
	for _, kind := range kinds {
		result := b.catalogs[kind]
		if result.lastGood.Kind != "" && !result.cached {
			b.storage.catalogErr[kind] = db.WriteCatalog(ctx, result.lastGood)
			continue
		}
		cached, ok, err := db.ReadCatalog(ctx, kind)
		b.storage.catalogErr[kind] = err
		if ok && err == nil {
			result.catalog, result.lastGood = cached, cached
			result.stale, result.cached = true, true
			b.catalogs[kind] = result
		}
	}
	b.changed()
	return b.config(), nil
}
