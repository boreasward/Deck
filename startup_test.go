package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBridgeVaultReopen(t *testing.T) {
	b, _, _ := newDesk(t)
	v := newVault(t)
	if _, err := b.Save(Change{Type: "path", Key: "vaultPath", Path: v}); err != nil {
		t.Fatal(err)
	}
	permit(t, b, v)
	b.close()
	reopened := newDeck(b.dir)
	defer reopened.close()
	c, err := reopened.Settings()
	if err != nil || c.Vault != v || c.Authorized {
		t.Fatal(c, err)
	}
	if entries, err := os.ReadDir(filepath.Join(v, "01-journal/daily")); err != nil || len(entries) != 0 {
		t.Fatal("启动写了日记", err)
	}
}
func TestBridgeVaultIdentity(t *testing.T) {
	b, v, _ := newDesk(t)
	permit(t, b, v)
	change := Change{Type: "path", Key: "vaultPath", Path: v}
	if c, err := b.Save(change); err != nil || !c.Authorized {
		t.Fatal("重选同一库丢失许可", c, err)
	}
	if err := os.Rename(v, v+"-old"); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(v + "-old")
	if err := os.Rename(newVault(t), v); err != nil {
		t.Fatal(err)
	}
	if c, err := b.Save(change); err != nil || c.Authorized {
		t.Fatal("错误继承许可", c, err)
	}
}
func TestBridgeVaultSaveRollback(t *testing.T) {
	b, v, _ := newDesk(t)
	permit(t, b, v)
	if err := os.Rename(b.dir, b.dir+"-old"); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(b.dir + "-old")
	writeSample(t, b.dir, "unwritable")
	if _, err := b.Save(Change{Type: "path", Key: "vaultPath", Path: newVault(t)}); err == nil {
		t.Fatal("写失败未报告")
	}
	if c, err := b.Settings(); err != nil || c.Vault != v || !c.Authorized {
		t.Fatal(c, err)
	}
}
func TestBridgeFixedDatabase(t *testing.T) {
	b, _, _ := newDesk(t)
	c, err := b.Settings()
	if err != nil || c.SQLite != filepath.Join(b.dir, "deck.db") {
		t.Fatal(c, err)
	}
	bad := filepath.Join(t.TempDir(), "outside.db")
	if _, err := b.Check("sqlitePath", bad); err == nil {
		t.Fatal("允许创建外部数据库")
	}
	if _, err := b.Save(Change{Type: "path", Key: "sqlitePath", Path: bad}); err == nil {
		t.Fatal("允许切换外部数据库")
	}
	if _, err := os.Stat(bad); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
