package main

import (
	"context"
	"deck/internal/agents"
)

// The desktop always polls the socket. Legacy bridge tests use an isolated
// command fixture without starting any background services.
func (b *Deck) hcClient(path string) *agents.Client {
	client := agents.NewWithHost(path, b.host)
	if b.auto {
		return client.ReadOnlySocket()
	}
	return client
}

func (b *Deck) hcSnapshot(ctx context.Context, path string) (agents.Snapshot, error) {
	if b.auto {
		if _, err := b.host.Resolve("hc", path); err != nil {
			return agents.Snapshot{}, err
		}
	}
	return b.hcClient(path).Snapshot(ctx)
}

func (b *Deck) effectiveHC(manual string) string {
	if manual != "" {
		return manual
	}
	return b.hcPath
}

// Called with Deck.mu. The old process may still finish, but its epoch is gone.
func (b *Deck) resetHCLocked() {
	if b.hcCancel != nil {
		b.hcCancel()
		b.hcCancel = nil
	}
	b.cancelQueries()
	b.hcQueries, b.cancelQueries = context.WithCancel(b.ctx)
	b.hcEpoch++
	b.hcPath = ""
	b.cache = Frame{}
	b.hcStarting = false
	b.hcError = ""
}
func (b *Deck) ensureHCLocked() {
	if b.hcStarting || b.ctx.Err() != nil {
		return
	}
	path, err := b.host.Resolve("hc", b.store.Get().HCPath)
	if err != nil {
		b.hcError = err.Error()
		return
	}
	b.hcPath = path
	b.hcStarting = true
	b.hcError = ""
	ctx, cancel := context.WithCancel(b.ctx)
	b.hcCancel = cancel
	epoch := b.hcEpoch
	b.workers.Add(1)
	go func() {
		defer b.workers.Done()
		defer cancel()
		err := b.hcClient(path).Ensure(ctx)
		b.mu.Lock()
		if epoch != b.hcEpoch || ctx.Err() != nil {
			b.mu.Unlock()
			return
		}
		b.hcStarting = false
		b.hcCancel = nil
		if err != nil {
			b.hcError = agents.Describe(err)
		}
		b.mu.Unlock()
		b.changed()
	}()
}
func (b *Deck) RetryHerdr() (Frame, error) {
	b.mu.Lock()
	if b.startup != nil {
		err := b.startup
		b.mu.Unlock()
		return Frame{}, err
	}
	b.ensureHCLocked()
	b.mu.Unlock()
	return b.Agents(), nil
}
