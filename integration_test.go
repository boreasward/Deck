package main

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deck/internal/probe"
)

func TestDesktopRetry(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".desk")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "settings.json")
	writeSample(t, file, "{")
	b := newDeck(dir)
	defer b.close()
	if _, err := b.Settings(); err == nil || readSample(t, file) != "{" {
		t.Fatal(err)
	}
	writeSample(t, file, `{"version":2}`)
	if c, err := b.RetrySettings(); err != nil || c.SQLite != filepath.Join(dir, "deck.db") {
		t.Fatal(c, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "deck.db")); err != nil {
		t.Fatal(err)
	}
}
func TestStorageOfflineToday(t *testing.T) {
	dir := t.TempDir()
	v := newVault(t)
	db := filepath.Join(dir, "deck.db")
	writeSample(t, db, "broken")
	b := newDeck(dir)
	defer b.close()
	c, err := b.Save(Change{Type: "path", Key: "vaultPath", Path: v})
	if err != nil || c.DatabaseError == "" {
		t.Fatal(c, err)
	}
	permit(t, b, v)
	d := getDay(t, b)
	if r := submit(t, b, d, Command{Type: "add", Title: "离线计划"}); r.Problem != "" || !strings.Contains(readSample(t, filepath.Join(v, "01-journal/daily", d.Date+".md")), "离线计划") {
		t.Fatal(r)
	}
	if err := b.Preferences(d.Scope, []string{"keep"}, true); err != nil {
		t.Fatal(err)
	}
	if readSample(t, db) != "broken" {
		t.Fatal("损坏文件被修改")
	}
	if err := os.Remove(db); err != nil {
		t.Fatal(err)
	}
	if c, err = b.RetryDatabase(); err != nil || c.DatabaseError != "" {
		t.Fatal(c, err)
	}
	b.close()
	re := newDeck(dir)
	defer re.close()
	d = getDay(t, re)
	if !d.Expanded || len(d.Folded) != 1 || d.Folded[0] != "keep" {
		t.Fatal(d)
	}
}
func TestStorageMergeDirtyFields(t *testing.T) {
	b, v, dir := newDesk(t)
	d := getDay(t, b)
	writeSample(t, dir+d.Yesterday+".md", "## Herdr Todos\n- [ ] hello\n")
	if err := b.Preferences(d.Scope, []string{"keep"}, true); err != nil {
		t.Fatal(err)
	}
	b.close()
	path := filepath.Join(b.dir, "deck.db")
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	writeSample(t, path, "broken")
	re := newDeck(b.dir)
	defer re.close()
	d = getDay(t, re)
	if r := submit(t, re, d, Command{Type: "ignore"}); r.Problem != "" {
		t.Fatal(r)
	}
	if err := os.Rename(path+".bak", path); err != nil {
		t.Fatal(err)
	}
	if _, err := re.RetryDatabase(); err != nil {
		t.Fatal(err)
	}
	d = getDay(t, re)
	if d.Vault != v || !d.Expanded || len(d.Folded) != 1 || len(d.Candidates) != 0 {
		t.Fatal(d)
	}
}
func TestRuntimeRefreshOrder(t *testing.T) {
	b, _, _ := newDesk(t)
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.refreshKind("pi", func(ctx context.Context, kind string) (probe.Catalog, error) {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
			}
			return probe.Catalog{Kind: kind, DefaultModel: "old", Models: []string{"old"}, Complete: true}, nil
		})
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("探测未开始")
	}
	b.refreshKind("pi", func(ctx context.Context, kind string) (probe.Catalog, error) {
		return probe.Catalog{Kind: kind, DefaultModel: "new", Models: []string{"new"}}, nil
	})
	change := Change{Type: "runtimeChoice", RuntimeKey: "builtin:pi", Override: "custom"}
	if _, err := b.Save(change); err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("旧探测卡住")
	}
	c, err := b.Settings()
	if err != nil || len(c.Discovered) == 0 {
		t.Fatal(c, err)
	}
	p := c.Discovered[0]
	if p.DefaultModel != "new" || p.Validity != "unverified" || p.EffectiveModel != "custom" {
		t.Fatal(p)
	}
	b.refreshKind("pi", func(ctx context.Context, kind string) (probe.Catalog, error) {
		return probe.Catalog{Kind: kind, DefaultModel: "new", Models: []string{"new"}, Complete: true}, nil
	})
	c, _ = b.Settings()
	if c.Discovered[0].Validity != "missing" {
		t.Fatal(c)
	}
	b.close()
	re := newDeck(b.dir)
	defer re.close()
	c, _ = re.Settings()
	if !c.Discovered[0].Stale || c.Discovered[0].Override != "custom" {
		t.Fatal(c)
	}
	change.Override = ""
	c, err = re.Save(change)
	if err != nil || c.Discovered[0].EffectiveModel != "new" {
		t.Fatal(c, err)
	}
}
func TestHerdrAuto(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "hc")
	log := filepath.Join(home, "calls")
	writeSample(t, path, `#!/bin/sh
printf '%s\n' "$*" >> calls
exit 2
`)
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "deck-hc-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "test.sock")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			c.SetDeadline(time.Now().Add(2 * time.Second))
			line, _ := bufio.NewReader(c).ReadString('\n')
			if strings.Contains(line, `"method":"terminal.list"`) {
				c.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"terminals":[{"address":"t9","state":"live","status":{"state":"blocked","app":"pi"}}]}}` + "\n"))
			}
			c.Close()
		}
	}()
	host := probe.Host{Home: home, Dirs: []string{home}, Env: []string{"HOME=" + home, "HC_SOCKET=" + sock}}
	b := openDeck(filepath.Join(home, ".desk"), "", host, true)
	defer b.close()
	b.startServices()
	done := make(chan struct{})
	go func() { b.workers.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("未复用隔离服务")
	}
	cfg, _ := b.Settings()
	if cfg.HCManual || cfg.HCPath != path {
		t.Fatal(cfg)
	}
	if _, err := b.Check("hcPath", path+"-missing"); err == nil {
		t.Fatal("无效路径不应通过")
	}
	if _, err := b.Check("hcPath", path); err != nil {
		t.Fatal(err)
	}
	if f := b.Agents(); f.Error != "" || len(f.Agents) != 1 || f.Agents[0].Address != "t9" {
		t.Fatal(f)
	}
	listener.Close()
	if message, err := b.Check("hcPath", path); err != nil || !strings.Contains(message, "未运行") {
		t.Fatal("离线时应允许保存有效的 hc", message, err)
	}
	for range 2 {
		if f := b.Agents(); f.Error == "" || len(f.Agents) != 1 || !f.Agents[0].Stale {
			t.Fatal(f)
		}
	}
	b.close()
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("运行中、停服后和退出时都不应执行 hc", readSample(t, log))
	}
}

func TestRefreshAfterShutdown(t *testing.T) {
	b := newDeck(t.TempDir())
	b.close()
	if _, err := b.RefreshRuntimes(); err != context.Canceled {
		t.Fatalf("refresh after shutdown = %v", err)
	}
}
