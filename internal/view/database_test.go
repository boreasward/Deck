package view

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"deck/internal/probe"
	"deck/internal/settings"
)

// TestDatabasePath 验证 AC-34/AC-35：新库重开可用，拒绝不可写目录、
// 失效旧路径和伪库，坏文件散列不变。
func TestDatabasePath(t *testing.T) {
	dir := t.TempDir()
	store, _ := settings.Open(dir)
	if err := store.Replace(settings.Config{Version: 1, Runtimes: []settings.Runtime{}}); err != nil {
		t.Fatal(err)
	}
	sh := NewShell(store.Get())
	sh.AttachStore(store)

	tt := ui.NewTester(sh.Body, 960, 640)
	sh.Page.Set(PageSettings)
	tt.Frame()

	// 初始无数据库路径。
	if sh.Config().SQLite != "" {
		t.Fatalf("初始 SQLite = %q, want 空", sh.Config().SQLite)
	}

	// 主动创建新库：可写目录下独占创建，初始化后重开验证。
	newDB := filepath.Join(dir, "deck.db")
	if err := sh.CheckAndSaveSQLite(newDB, true); err != nil {
		t.Fatalf("创建新库: %v", err)
	}
	if got := sh.Config().SQLite; got != newDB {
		t.Errorf("保存的 SQLite = %q, want %q", got, newDB)
	}
	// 文件存在且为合法 SQLite（重开只读检查通过）。
	if err := probe.CheckSQLite(t.Context(), newDB, false); err != nil {
		t.Errorf("新库复查: %v", err)
	}

	// 设置页显示可用状态。
	tt.Frame()
	if !tt.HasText("可用") {
		t.Errorf("设置页未显示数据库可用: %q", tt.Texts())
	}

	// 不可写目录拒绝。
	roDir := filepath.Join(dir, "ro")
	if err := os.Mkdir(roDir, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := sh.CheckAndSaveSQLite(filepath.Join(roDir, "x.db"), true); err == nil {
		t.Error("不可写目录被接受")
	}
	if got := sh.Config().SQLite; got != newDB {
		t.Errorf("失败检查改变了保存值: %q", got)
	}

	// 失效旧路径：文件被移走后复查报不存在，设置保留但标注失效。
	if err := os.Remove(newDB); err != nil {
		t.Fatal(err)
	}
	if err := probe.CheckSQLite(t.Context(), newDB, false); err == nil || !probe.IsSQLiteMissing(err) {
		t.Errorf("移走后复查 err = %v, want missing", err)
	}

	// 伪库（非 SQLite 文件头）拒绝且不覆盖。
	fake := filepath.Join(dir, "fake.db")
	if err := os.WriteFile(fake, []byte("not a database at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := hashFile(t, fake)
	if err := sh.CheckAndSaveSQLite(fake, false); err == nil {
		t.Error("伪库被接受")
	}
	after := hashFile(t, fake)
	if before != after {
		t.Error("伪库被改写")
	}

	// 零字节既有文件拒绝，提示另选新路径。
	zero := filepath.Join(dir, "zero.db")
	if err := os.WriteFile(zero, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	err := sh.CheckAndSaveSQLite(zero, false)
	if err == nil || !probe.IsSQLiteEmpty(err) {
		t.Errorf("零字节文件 err = %v, want empty-file", err)
	}

	// 目录与软链拒绝。
	if err := sh.CheckAndSaveSQLite(roDir, false); err == nil {
		t.Error("目录被接受")
	}
	link := filepath.Join(dir, "link.db")
	if err := os.Symlink(fake, link); err != nil {
		t.Fatal(err)
	}
	if err := sh.CheckAndSaveSQLite(link, false); err == nil {
		t.Error("软链被接受")
	}
}

// hashFile 返回文件内容的散列（测试辅助）。
func hashFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
