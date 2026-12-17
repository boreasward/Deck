package main

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"deck/internal/localdb"
	"deck/internal/probe"
	"deck/internal/settings"
	"deck/internal/workspace"
)

// The test constructor never consults the user's home or starts subprocesses.
func newDeck(dir string) *Deck {
	return openDeck(dir, "", probe.Host{Home: dir, Dirs: []string{dir}, Env: []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}}, false)
}
func newDesktop(home, legacyDir string) *Deck {
	if !filepath.IsAbs(home) {
		return newDeck("")
	}
	return openDeck(filepath.Join(home, ".desk"), legacyDir, desktopHost(home), true)
}
func openDeck(dir, legacyDir string, host probe.Host, auto bool) *Deck {
	b := &Deck{dir: dir, legacyDir: legacyDir, session: workspace.NewSession(), host: host, auto: auto, catalogs: make(map[string]discovery)}
	b.ctx, b.cancel = context.WithCancel(context.Background())
	b.hcQueries, b.cancelQueries = context.WithCancel(b.ctx)
	b.storage.days = make(map[dayKey]*dayPrefs)
	b.storage.catalogErr = make(map[string]error)
	b.initialize()
	return b
}
func (b *Deck) initialize() {
	if !filepath.IsAbs(b.dir) {
		b.startup = errors.New("无法定位设置目录")
		return
	}
	b.store, b.startup = settings.Bootstrap(b.dir, b.legacyDir)
	if b.startup != nil {
		return
	}
	if v := b.store.Get().Vault; v != "" {
		b.vaultErr = b.session.Switch(v)
	}
	ctx, cancel := context.WithTimeout(b.ctx, 2*time.Second)
	defer cancel()
	db, err := localdb.Open(ctx, b.dir)
	if err != nil {
		b.storage.openErr = err
		return
	}
	b.storage.db = db
	for _, kind := range kinds {
		cached, ok, err := db.ReadCatalog(ctx, kind)
		if err != nil {
			b.storage.catalogErr[kind] = err
			continue
		}
		if ok {
			b.catalogs[kind] = discovery{catalog: cached, lastGood: cached, stale: true, cached: true}
		}
	}
}
func (b *Deck) RetrySettings() (Config, error) {
	b.mu.Lock()
	if b.startup == nil {
		defer b.mu.Unlock()
		return b.config(), nil
	}
	if err := b.ctx.Err(); err != nil {
		b.mu.Unlock()
		return Config{}, err
	}
	b.initialize()
	err := b.startup
	b.mu.Unlock()
	if err != nil {
		return Config{}, err
	}
	if b.auto {
		b.startServices()
	}
	return b.Settings()
}
func (b *Deck) startServices() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.startup != nil || b.ctx.Err() != nil {
		return
	}
	b.ensureHCLocked()
	b.workers.Add(1)
	go func() { defer b.workers.Done(); b.refreshAll() }()
}
func (b *Deck) changed() {
	if b.notifySettings != nil && b.ctx.Err() == nil {
		b.notifySettings()
	}
}
func (b *Deck) close() {
	b.cancel()
	// No new service work can start after this lock barrier.
	b.mu.Lock()
	b.session.Close()
	b.mu.Unlock()
	b.workers.Wait()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.storage.db != nil {
		b.storage.db.Close()
		b.storage.db = nil
	}
}
