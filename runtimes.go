package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"deck/internal/probe"
	"deck/internal/settings"
)

var kinds = []string{"pi", "claude"}

type RuntimeInfo struct {
	Key            string   `json:"key"`
	Kind           string   `json:"kind"`
	Executable     string   `json:"executable"`
	Version        string   `json:"version"`
	Models         []string `json:"models"`
	DefaultModel   string   `json:"defaultModel"`
	Source         string   `json:"source"`
	Complete       bool     `json:"complete"`
	RefreshedAt    int64    `json:"refreshedAt"`
	Enabled        bool     `json:"enabled"`
	Override       string   `json:"override"`
	EffectiveModel string   `json:"effectiveModel"`
	Validity       string   `json:"validity"`
	Stale          bool     `json:"stale"`
	Error          string   `json:"error"`
}
type discovery struct {
	seq      uint64
	catalog  probe.Catalog
	lastGood probe.Catalog
	err      string
	stale    bool
	cached   bool // lastGood came from disk, not this session
}

func (b *Deck) runtimeInfo(cfg settings.Config) []RuntimeInfo {
	out := []RuntimeInfo{}
	for _, kind := range kinds {
		d := b.catalogs[kind]
		c := d.catalog
		add := func(key, executable, override string, enabled bool) {
			v := RuntimeInfo{Key: key, Kind: kind, Executable: executable, Version: c.Version, Models: append([]string{}, c.Models...), DefaultModel: c.DefaultModel, Source: c.Source, Complete: c.Complete, RefreshedAt: c.RefreshedAt, Enabled: enabled, Override: override, EffectiveModel: override, Validity: "unverified", Stale: d.stale, Error: d.err}
			if override == "" {
				v.EffectiveModel = c.DefaultModel
			}
			if !v.Stale && d.err == "" && v.EffectiveModel != "" {
				if slices.Contains(c.Models, v.EffectiveModel) {
					v.Validity = "known"
				} else if c.Complete {
					v.Validity = "missing"
				}
			}
			out = append(out, v)
		}
		matched := false
		for _, r := range cfg.Runtimes {
			if r.Kind == kind {
				matched = true
				add(r.ID, r.Executable, r.Override, r.Enabled)
			}
		}
		if !matched {
			choice := cfg.Builtin[kind]
			add(settings.BuiltinKey(kind), c.Executable, choice.Override, !choice.Disabled)
		}
	}
	return out
}
func (b *Deck) changeRuntime(cfg *settings.Config, c Change) error {
	switch c.Type {
	case "runtimes":
		for i := range c.Runtimes {
			r := &c.Runtimes[i]
			r.Kind = ""
			r.Override = ""
			for _, old := range cfg.Runtimes {
				if r.ID == old.ID && r.Executable == old.Executable && old.Kind != "" {
					r.Kind = old.Kind
					r.Override = old.Override
					r.Models = nil
					r.DefaultModel = ""
					break
				}
			}
		}
		cfg.Runtimes = c.Runtimes
		cfg.Default = c.DefaultID
		for kind, d := range b.catalogs {
			if !d.stale && d.err == "" {
				cfg.Associate(map[string]string{kind: d.catalog.Executable})
			}
		}
	case "defaultRuntime":
		cfg.Default = c.DefaultID
	case "runtimeChoice", "runtimeEnabled":
		for _, info := range b.runtimeInfo(*cfg) {
			if info.Key != c.RuntimeKey {
				continue
			}
			override := strings.TrimSpace(c.Override)
			if c.Type == "runtimeChoice" && override != "" && info.Complete && !info.Stale && info.Error == "" && !slices.Contains(info.Models, override) {
				return errors.New("模型不在当前可用列表中")
			}
			if c.RuntimeKey == settings.BuiltinKey(info.Kind) {
				if cfg.Builtin == nil {
					cfg.Builtin = map[string]settings.BuiltinChoice{}
				}
				v := cfg.Builtin[info.Kind]
				if c.Type == "runtimeChoice" {
					v.Override = override
				} else {
					v.Disabled = !c.Value
				}
				cfg.Builtin[info.Kind] = v
				return nil
			}
			for i := range cfg.Runtimes {
				r := &cfg.Runtimes[i]
				if r.ID == c.RuntimeKey {
					if c.Type == "runtimeChoice" {
						r.Override = override
					} else {
						r.Enabled = c.Value
					}
					return nil
				}
			}
		}
		return errors.New("运行时已变更，请重新读取")
	default:
		return errors.New("未知设置操作")
	}
	return nil
}
func (b *Deck) RefreshRuntimes() (Config, error) {
	b.mu.Lock()
	err := b.startup
	if err == nil {
		err = b.ctx.Err()
	}
	if err != nil {
		b.mu.Unlock()
		return Config{}, err
	}
	b.workers.Add(1)
	b.mu.Unlock()
	defer b.workers.Done()
	return b.refreshAll()
}

func (b *Deck) refreshAll() (Config, error) {
	var wg sync.WaitGroup
	for _, kind := range kinds {
		wg.Go(func() { b.refreshKind(kind, b.host.Discover) })
	}
	wg.Wait()
	return b.Settings()
}
func (b *Deck) refreshKind(kind string, run func(context.Context, string) (probe.Catalog, error)) {
	b.mu.Lock()
	if b.ctx.Err() != nil {
		b.mu.Unlock()
		return
	}
	d := b.catalogs[kind]
	d.seq++
	b.catalogs[kind] = d
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(b.ctx, 9*time.Second)
	defer cancel()
	fresh, err := run(ctx, kind)
	b.mu.Lock()
	if b.ctx.Err() != nil || d.seq != b.catalogs[kind].seq {
		b.mu.Unlock()
		return
	}
	if err != nil {
		d.err = err.Error()
		d.stale = d.lastGood.Kind != ""
		if !d.stale {
			d.catalog = fresh
		} else {
			d.catalog = d.lastGood
			d.catalog.Models = slices.Clone(d.lastGood.Models)
			for _, m := range fresh.Models {
				if !slices.Contains(d.catalog.Models, m) {
					d.catalog.Models = append(d.catalog.Models, m)
				}
			}
		}
	} else {
		if fresh.RefreshedAt == 0 {
			fresh.RefreshedAt = time.Now().Unix()
		}
		d.catalog = fresh
		d.lastGood = fresh
		d.cached = false
		d.err = ""
		d.stale = false
		cfg := b.store.Get()
		if cfg.Associate(map[string]string{kind: fresh.Executable}) {
			if e := b.store.Replace(cfg); e != nil {
				d.err = e.Error()
			}
		}
		if db := b.storage.db; db != nil {
			b.storage.catalogErr[kind] = db.WriteCatalog(ctx, fresh)
		}
	}
	b.catalogs[kind] = d
	b.mu.Unlock()
	b.changed()
}
