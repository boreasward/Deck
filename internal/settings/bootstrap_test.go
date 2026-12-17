package settings

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func writeMode(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
}

// TestBootstrapImportOnce 验证首次启动导入真实 v1 配置并写为 v2，
// 旧文件与旧数据库字节不变；之后修改新文件，再次启动仍以新文件为准。
func TestBootstrapImportOnce(t *testing.T) {
	root := t.TempDir()
	newDir := filepath.Join(root, "home", ".desk")
	legacyDir := filepath.Join(root, "legacy", "Deck")

	legacy := map[string]any{
		"version":    1,
		"hcPath":     "/opt/tools/hc",
		"vaultPath":  "/tmp/旧笔记库",
		"sqlitePath": "/tmp/old-deck.db",
		"defaultID":  "atlas",
		"runtimes": []map[string]any{
			{"id": "atlas", "executable": "/opt/atlas/atlas", "models": []string{"m1", "m2"}, "defaultModel": "m2", "args": []string{"--profile", "with space"}, "enabled": true},
			{"id": "paused", "executable": "/opt/paused/paused", "enabled": false},
		},
	}
	legacyJSON, err := json.MarshalIndent(legacy, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	legacyPath := filepath.Join(legacyDir, "settings.json")
	writeMode(t, legacyPath, legacyJSON, 0o644)
	oldDB := filepath.Join(legacyDir, "deck.db")
	oldDBBytes := []byte("legacy sqlite bytes fixture")
	writeMode(t, oldDB, oldDBBytes, 0o600)

	legacyBefore := append([]byte(nil), legacyJSON...)

	store, err := Bootstrap(newDir, legacyDir)
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	got := store.Get()
	if got.Version != 2 {
		t.Fatalf("Version = %d, want 2", got.Version)
	}
	if got.Vault != "/tmp/旧笔记库" || got.HCPath != "/opt/tools/hc" || got.Default != "atlas" {
		t.Fatalf("导入字段不符: %+v", got)
	}
	if got.SQLite != "" {
		t.Fatalf("v2 新配置不应保留旧 sqlitePath: %q", got.SQLite)
	}
	if len(got.Runtimes) != 2 {
		t.Fatalf("Runtimes 数量 = %d", len(got.Runtimes))
	}
	if got.Runtimes[0].ID != "atlas" || !got.Runtimes[0].Enabled || got.Runtimes[0].DefaultModel != "m2" ||
		len(got.Runtimes[0].Models) != 2 || got.Runtimes[0].Models[0] != "m1" ||
		len(got.Runtimes[0].Args) != 2 || got.Runtimes[0].Args[1] != "with space" {
		t.Fatalf("atlas 导入不符: %+v", got.Runtimes[0])
	}
	if got.Runtimes[1].ID != "paused" || got.Runtimes[1].Enabled {
		t.Fatalf("paused 导入不符: %+v", got.Runtimes[1])
	}

	// 新文件权限与内容。
	newPath := filepath.Join(newDir, "settings.json")
	dirInfo, err := os.Stat(newDir)
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("新目录权限 = %o, want 700", dirInfo.Mode().Perm())
	}
	fileInfo, err := os.Stat(newPath)
	if err != nil {
		t.Fatal(err)
	}
	if fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("新文件权限 = %o, want 600", fileInfo.Mode().Perm())
	}
	raw, err := os.ReadFile(newPath)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("新文件不是有效 JSON: %v", err)
	}
	if decoded["version"] != float64(2) {
		t.Fatalf("新文件版本 = %v", decoded["version"])
	}
	if _, exists := decoded["sqlitePath"]; exists {
		t.Fatalf("新文件不应写入 sqlitePath: %s", raw)
	}

	// 旧文件与旧库字节不变。
	legacyAfter, err := os.ReadFile(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(legacyBefore, legacyAfter) {
		t.Fatal("旧设置文件字节变化")
	}
	oldDBAfter, err := os.ReadFile(oldDB)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(oldDBBytes, oldDBAfter) {
		t.Fatal("旧数据库字节变化")
	}

	// 两次启动之间修改新文件。
	newVaultPath := "/tmp/新笔记库"
	if err := store.Update(func(p *Config) error {
		p.Vault = newVaultPath
		p.Runtimes[1].Enabled = true
		p.Default = "paused"
		return nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	again, err := Bootstrap(newDir, legacyDir)
	if err != nil {
		t.Fatalf("第二次 Bootstrap: %v", err)
	}
	got = again.Get()
	if got.Vault != newVaultPath || got.Default != "paused" {
		t.Fatalf("再次启动未采用新文件: %+v", got)
	}
	if !got.Runtimes[0].Enabled {
		t.Fatalf("atlas 启停状态丢失: %+v", got.Runtimes[0])
	}
	legacyAfter2, err := os.ReadFile(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(legacyBefore, legacyAfter2) {
		t.Fatal("再次启动改动了旧设置文件")
	}
}

// TestBootstrapDefaultsWhenBothMissing 验证新旧目录均缺失时写入空的有效 v2 配置，
// 不创建旧目录、不在当前工作目录落盘。
func TestBootstrapDefaultsWhenBothMissing(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)

	root := t.TempDir()
	newDir := filepath.Join(root, "isolated", ".desk")
	legacyDir := filepath.Join(root, "legacy", "Deck")

	store, err := Bootstrap(newDir, legacyDir)
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	got := store.Get()
	if got.Version != 2 || got.Vault != "" || got.HCPath != "" || len(got.Runtimes) != 0 {
		t.Fatalf("默认配置不符: %+v", got)
	}
	if _, err := os.Stat(legacyDir); !os.IsNotExist(err) {
		t.Fatalf("不应创建旧配置目录: %v", err)
	}
	entries, err := os.ReadDir(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("不应写入当前工作目录: %v", entries)
	}
	reopened, err := Open(newDir)
	if err != nil {
		t.Fatalf("重开默认配置: %v", err)
	}
	if reopened.Get().Version != 2 {
		t.Fatalf("重开版本 = %d", reopened.Get().Version)
	}
}

// TestBootstrapIsolatedHome 验证 DefaultDir/LoadOrDefault/Save 统一到主目录下
// 的 .desk，主目录不可用时说明错误且不回退到当前工作目录。
func TestBootstrapIsolatedHome(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	home := t.TempDir()
	t.Setenv("HOME", home)

	wantDir := filepath.Join(home, ".desk")
	if got := DefaultDir(); got != wantDir {
		t.Fatalf("DefaultDir = %q, want %q", got, wantDir)
	}
	if got := LegacyDir(); !strings.HasPrefix(got, home) || !strings.HasSuffix(got, "Deck") {
		t.Fatalf("LegacyDir = %q", got)
	}
	if err := Save(Config{Version: 2, Vault: "/tmp/库"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if got := LoadOrDefault(); got.Vault != "/tmp/库" || got.Version != 2 {
		t.Fatalf("LoadOrDefault = %+v", got)
	}
	dirInfo, err := os.Stat(wantDir)
	if err != nil || dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("目录权限: %v %v", dirInfo, err)
	}
	fileInfo, err := os.Stat(filepath.Join(wantDir, "settings.json"))
	if err != nil || fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("文件权限: %v %v", fileInfo, err)
	}

	// 主目录不可用：不写当前目录，返回明确错误。
	t.Setenv("HOME", "")
	if got := DefaultDir(); got != "" {
		t.Fatalf("HOME 缺失时 DefaultDir = %q", got)
	}
	if err := Save(Config{Version: 2, Vault: "/tmp/x"}); err == nil {
		t.Fatal("HOME 缺失时 Save 应返回错误")
	}
	if got := LoadOrDefault(); got.Version != currentVersion || got.Vault != "" {
		t.Fatalf("HOME 缺失时 LoadOrDefault = %+v", got)
	}
	if _, err := Bootstrap("", ""); err == nil {
		t.Fatal("空配置目录应被拒绝")
	}
	entries, err := os.ReadDir(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("主目录不可用时不应回退写入当前目录: %v", entries)
	}
}

// TestBootstrapRejectsInvalid 覆盖损坏的新旧配置、过高版本、只读目录与修复后重试。
func TestBootstrapRejectsInvalid(t *testing.T) {
	validV2 := []byte(`{"version":2,"hcPath":"/bin/hc","vaultPath":"/tmp/new","defaultID":"","runtimes":[]}`)
	validV1 := []byte(`{"version":1,"hcPath":"/bin/hc","vaultPath":"/tmp/legacy","sqlitePath":"/tmp/old.db","defaultID":"","runtimes":[]}`)

	t.Run("新配置损坏保留原文件且不回退旧配置", func(t *testing.T) {
		root := t.TempDir()
		newDir := filepath.Join(root, "new")
		legacyDir := filepath.Join(root, "legacy")
		bad := []byte("{broken")
		newPath := filepath.Join(newDir, "settings.json")
		writeMode(t, newPath, bad, 0o600)
		legacyPath := filepath.Join(legacyDir, "settings.json")
		writeMode(t, legacyPath, validV1, 0o644)
		legacyBefore := append([]byte(nil), validV1...)

		if _, err := Bootstrap(newDir, legacyDir); err == nil {
			t.Fatal("损坏的新配置应返回错误")
		}
		after, err := os.ReadFile(newPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(bad, after) {
			t.Fatal("错误配置被覆盖")
		}
		legacyAfter, err := os.ReadFile(legacyPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(legacyBefore, legacyAfter) {
			t.Fatal("旧配置被改动")
		}
		// 修复后重试成功。
		writeMode(t, newPath, validV2, 0o600)
		store, err := Bootstrap(newDir, legacyDir)
		if err != nil {
			t.Fatalf("修复后重试失败: %v", err)
		}
		if got := store.Get(); got.Vault != "/tmp/new" {
			t.Fatalf("修复后读取不符: %+v", got)
		}
	})

	t.Run("新配置版本过高", func(t *testing.T) {
		root := t.TempDir()
		newDir := filepath.Join(root, "new")
		newPath := filepath.Join(newDir, "settings.json")
		bad := []byte(`{"version":3,"vaultPath":"/tmp/future"}`)
		writeMode(t, newPath, bad, 0o600)
		if _, err := Bootstrap(newDir, ""); err == nil {
			t.Fatal("过高版本应返回错误")
		}
		after, err := os.ReadFile(newPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(bad, after) {
			t.Fatal("过高版本文件被覆盖")
		}
	})

	t.Run("旧配置损坏不写空文件掩盖", func(t *testing.T) {
		root := t.TempDir()
		newDir := filepath.Join(root, "new")
		legacyDir := filepath.Join(root, "legacy")
		legacyPath := filepath.Join(legacyDir, "settings.json")
		bad := []byte(`{"version":1,"runtimes":`)
		writeMode(t, legacyPath, bad, 0o644)
		if _, err := Bootstrap(newDir, legacyDir); err == nil {
			t.Fatal("损坏的旧配置应返回错误")
		}
		if _, err := os.Stat(filepath.Join(newDir, "settings.json")); !os.IsNotExist(err) {
			t.Fatalf("不应自动写入新配置: %v", err)
		}
		after, err := os.ReadFile(legacyPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(bad, after) {
			t.Fatal("损坏旧配置被覆盖")
		}
		// 修复旧配置后重试成功。
		writeMode(t, legacyPath, validV1, 0o644)
		store, err := Bootstrap(newDir, legacyDir)
		if err != nil {
			t.Fatalf("修复旧配置后重试失败: %v", err)
		}
		if got := store.Get(); got.Vault != "/tmp/legacy" || got.SQLite != "" || got.Version != 2 {
			t.Fatalf("导入结果不符: %+v", got)
		}
	})

	t.Run("旧配置内容无效或版本过高", func(t *testing.T) {
		for name, content := range map[string][]byte{
			"相对程序路径": []byte(`{"version":1,"runtimes":[{"id":"x","executable":"bin/x","enabled":true}]}`),
			"过高版本":   []byte(`{"version":99,"vaultPath":"/tmp/x"}`),
			"非 JSON": []byte(`not json`),
		} {
			t.Run(name, func(t *testing.T) {
				root := t.TempDir()
				newDir := filepath.Join(root, "new")
				legacyDir := filepath.Join(root, "legacy")
				legacyPath := filepath.Join(legacyDir, "settings.json")
				writeMode(t, legacyPath, content, 0o644)
				if _, err := Bootstrap(newDir, legacyDir); err == nil {
					t.Fatal("无效旧配置应返回错误")
				}
				if _, err := os.Stat(filepath.Join(newDir, "settings.json")); !os.IsNotExist(err) {
					t.Fatalf("不应写入新配置: %v", err)
				}
				after, err := os.ReadFile(legacyPath)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(content, after) {
					t.Fatal("旧文件被改动")
				}
			})
		}
	})

	t.Run("只读目录失败后修复重试", func(t *testing.T) {
		root := t.TempDir()
		parent := filepath.Join(root, "readonly")
		if err := os.Mkdir(parent, 0o755); err != nil {
			t.Fatal(err)
		}
		newDir := filepath.Join(parent, "desk")
		legacyDir := filepath.Join(root, "legacy")
		legacyPath := filepath.Join(legacyDir, "settings.json")
		writeMode(t, legacyPath, validV1, 0o644)
		if err := os.Chmod(parent, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })

		if _, err := Bootstrap(newDir, legacyDir); err == nil {
			t.Fatal("只读父目录应返回错误")
		}
		after, err := os.ReadFile(legacyPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(validV1, after) {
			t.Fatal("只读失败时改动了旧文件")
		}
		if err := os.Chmod(parent, 0o755); err != nil {
			t.Fatal(err)
		}
		store, err := Bootstrap(newDir, legacyDir)
		if err != nil {
			t.Fatalf("修复权限后重试失败: %v", err)
		}
		if got := store.Get(); got.Vault != "/tmp/legacy" {
			t.Fatalf("重试导入不符: %+v", got)
		}
	})
}

// TestBootstrapConcurrentCreate 验证并发首次创建只留下一个有效文件。
func TestBootstrapConcurrentCreate(t *testing.T) {
	newDir := filepath.Join(t.TempDir(), "desk")
	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	configs := make([]Config, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			store, err := Bootstrap(newDir, "")
			errs[i] = err
			if err == nil {
				configs[i] = store.Get()
			}
		}(i)
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("Bootstrap[%d]: %v", i, errs[i])
		}
		if configs[i].Version != 2 {
			t.Fatalf("Bootstrap[%d] Version = %d", i, configs[i].Version)
		}
	}
	store, err := Open(newDir)
	if err != nil {
		t.Fatalf("最终文件无效: %v", err)
	}
	if got := store.Get(); got.Version != 2 {
		t.Fatalf("最终配置: %+v", got)
	}
	info, err := os.Stat(filepath.Join(newDir, "settings.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("最终文件权限: %v %v", info, err)
	}
}
