package settings

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestConfigStrictJSON 验证新旧配置文件都会拒绝 null、只有未知键的对象、
// 空对象、未知字段与字段类型异常，并保留原文件字节。
func TestConfigStrictJSON(t *testing.T) {
	badInputs := map[string]string{
		"空版本":         `{"version":null}`,
		"空路径":         `{"version":2,"vaultPath":null}`,
		"空程序":         `{"hcPath":null}`,
		"null":        `null`,
		"只有未知键":       `{"foo":"bar"}`,
		"空对象":         `{}`,
		"未知键伴随已知字段":   `{"version":2,"vaultPath":"/v","extra":true}`,
		"顶层数组":        `[]`,
		"顶层字符串":       `"text"`,
		"版本类型异常":      `{"version":"2","vaultPath":"/v"}`,
		"路径类型异常":      `{"version":2,"vaultPath":123}`,
		"运行时类型异常":     `{"version":2,"runtimes":"none"}`,
		"运行时字段类型异常":   `{"version":2,"runtimes":[{"id":"a","executable":"/a","enabled":"yes"}]}`,
		"运行时未知字段":     `{"version":1,"runtimes":[{"id":"a","executable":"/a","enabled":true,"bogus":1}]}`,
		"内置类型异常":      `{"version":2,"builtin":[]}`,
		"内置字段类型异常":    `{"version":2,"builtin":{"pi":{"override":123}}}`,
		"内置未知字段":      `{"version":2,"builtin":{"pi":{"bogus":true}}}`,
		"尾随内容":        `{"version":2,"vaultPath":"/v"} trailing`,
		"旧版null":      `null`,
		"旧版只有未知键":     `{"foo":"bar"}`,
		"旧版空对象":       `{}`,
		"旧版字段类型异常":    `{"vaultPath":42,"runtimes":[]}`,
		"旧版运行时字段类型异常": `{"runtimes":[{"id":"a","executable":"/a","enabled":"yes"}]}`,
		"旧版尾随内容":      `{"vaultPath":"/v"} {"vaultPath":"/w"}`,
		"旧版未知键伴随已知字段": `{"vaultPath":"/v","futureField":true}`,
	}
	for name, content := range badInputs {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			newDir := filepath.Join(root, "new")
			legacyDir := filepath.Join(root, "legacy")
			bad := []byte(content)

			// 新版目录已有损坏/非法文件：Open 与 Bootstrap 均拒绝并保留原件。
			writeMode(t, filepath.Join(newDir, "settings.json"), bad, 0o600)
			if _, err := Open(newDir); err == nil {
				t.Fatal("Open 应拒绝非法配置")
			}
			if _, err := Bootstrap(newDir, legacyDir); err == nil {
				t.Fatal("Bootstrap 应拒绝新版目录非法配置")
			}
			after, err := os.ReadFile(filepath.Join(newDir, "settings.json"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(bad, after) {
				t.Fatal("新版目录非法配置被覆盖")
			}

			// 旧版目录非法：Bootstrap 拒绝且不写新文件、不改旧文件。
			root2 := t.TempDir()
			newDir2 := filepath.Join(root2, "new")
			legacyDir2 := filepath.Join(root2, "legacy")
			legacyPath := filepath.Join(legacyDir2, "settings.json")
			writeMode(t, legacyPath, bad, 0o644)
			if _, err := Bootstrap(newDir2, legacyDir2); err == nil {
				t.Fatal("Bootstrap 应拒绝旧版非法配置")
			}
			if _, err := os.Stat(filepath.Join(newDir2, "settings.json")); !os.IsNotExist(err) {
				t.Fatalf("旧版非法时不应写入新配置: %v", err)
			}
			legacyAfter, err := os.ReadFile(legacyPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(bad, legacyAfter) {
				t.Fatal("旧版非法配置被覆盖")
			}
		})
	}
}

// TestV0WithKnownFieldsCompat 验证带已知字段的版本 0 配置仍按旧版兼容读取与导入。
func TestV0WithKnownFieldsCompat(t *testing.T) {
	cases := []struct {
		name       string
		content    string
		wantSQLite string
		check      func(t *testing.T, c Config)
	}{
		{
			name:       "无版本号旧字段",
			content:    `{"hcPath":"/bin/hc","vaultPath":"/tmp/v","sqlitePath":"/tmp/old.db","runtimes":[]}`,
			wantSQLite: "/tmp/old.db",
			check: func(t *testing.T, c Config) {
				if c.Vault != "/tmp/v" || c.HCPath != "/bin/hc" {
					t.Fatalf("v0 读取不符: %+v", c)
				}
			},
		},
		{
			name:    "显式版本0",
			content: `{"version":0,"vaultPath":"/tmp/v0"}`,
			check: func(t *testing.T, c Config) {
				if c.Vault != "/tmp/v0" {
					t.Fatalf("v0 读取不符: %+v", c)
				}
			},
		},
		{
			name:    "仅运行时字段",
			content: `{"runtimes":[{"id":"a","executable":"/a","enabled":true}]}`,
			check: func(t *testing.T, c Config) {
				if len(c.Runtimes) != 1 || c.Runtimes[0].ID != "a" {
					t.Fatalf("v0 运行时不符: %+v", c)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeMode(t, filepath.Join(dir, "settings.json"), []byte(tc.content), 0o644)
			store, err := Open(dir)
			if err != nil {
				t.Fatalf("Open v0: %v", err)
			}
			got := store.Get()
			if got.Version != 1 {
				t.Fatalf("Version = %d, want 1", got.Version)
			}
			if got.SQLite != tc.wantSQLite {
				t.Fatalf("SQLite = %q, want %q", got.SQLite, tc.wantSQLite)
			}
			tc.check(t, got)

			// 旧目录导入为 v2。
			root := t.TempDir()
			newDir := filepath.Join(root, "new")
			legacyDir := filepath.Join(root, "legacy")
			legacyPath := filepath.Join(legacyDir, "settings.json")
			writeMode(t, legacyPath, []byte(tc.content), 0o644)
			imported, err := Bootstrap(newDir, legacyDir)
			if err != nil {
				t.Fatalf("Bootstrap v0: %v", err)
			}
			v2 := imported.Get()
			if v2.Version != 2 || v2.SQLite != "" {
				t.Fatalf("v0 导入结果不符: %+v", v2)
			}
			tc.check(t, v2)
		})
	}
}

// TestBootstrapUpgradesNewV1 验证新版目录遇到有效 v1 设置时原子转为 v2，
// 保留已有值并清除 sqlitePath，不改动旧目录；升级失败时保留 v1 原件。
func TestBootstrapUpgradesNewV1(t *testing.T) {
	root := t.TempDir()
	newDir := filepath.Join(root, "new")
	legacyDir := filepath.Join(root, "legacy")
	newV1 := []byte(`{"version":1,"hcPath":"/new/hc","vaultPath":"/new/vault","sqlitePath":"/new/old.db","defaultID":"atlas","runtimes":[{"id":"atlas","executable":"/opt/atlas","models":["m1","m2"],"defaultModel":"m2","args":["--a","with space"],"enabled":true},{"id":"paused","executable":"/opt/paused","enabled":false}]}`)
	legacyBytes := []byte(`{"version":1,"vaultPath":"/legacy/vault","sqlitePath":"/legacy.db","runtimes":[]}`)
	newPath := filepath.Join(newDir, "settings.json")
	legacyPath := filepath.Join(legacyDir, "settings.json")
	writeMode(t, newPath, newV1, 0o644)
	writeMode(t, legacyPath, legacyBytes, 0o644)
	legacyBefore := append([]byte(nil), legacyBytes...)

	store, err := Bootstrap(newDir, legacyDir)
	if err != nil {
		t.Fatalf("Bootstrap 升级新版 v1: %v", err)
	}
	got := store.Get()
	if got.Version != 2 || got.Vault != "/new/vault" || got.HCPath != "/new/hc" || got.Default != "atlas" || got.SQLite != "" {
		t.Fatalf("升级结果不符: %+v", got)
	}
	if len(got.Runtimes) != 2 {
		t.Fatalf("Runtimes 数量 = %d", len(got.Runtimes))
	}
	r := got.Runtimes[0]
	if r.ID != "atlas" || !r.Enabled || r.DefaultModel != "m2" || len(r.Models) != 2 || len(r.Args) != 2 || r.Args[1] != "with space" {
		t.Fatalf("运行时升级不符: %+v", r)
	}
	if got.Runtimes[1].ID != "paused" || got.Runtimes[1].Enabled {
		t.Fatalf("停用运行时升级不符: %+v", got.Runtimes[1])
	}

	// 新版文件已原子转为 v2，无 sqlitePath。
	raw, err := os.ReadFile(newPath)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("升级后文件不是有效 JSON: %v", err)
	}
	if decoded["version"] != float64(2) {
		t.Fatalf("升级后版本 = %v", decoded["version"])
	}
	if _, exists := decoded["sqlitePath"]; exists {
		t.Fatalf("升级后仍写入 sqlitePath: %s", raw)
	}
	if info, err := os.Stat(newPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("升级后文件权限: %v %v", info, err)
	}

	// 旧目录原样保留，未生成任何文件。
	legacyAfter, err := os.ReadFile(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(legacyBefore, legacyAfter) {
		t.Fatal("升级新版 v1 时改动了旧目录配置文件")
	}
	legacyEntries, err := os.ReadDir(legacyDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(legacyEntries) != 1 || legacyEntries[0].Name() != "settings.json" {
		t.Fatalf("升级新版 v1 时改动了旧目录内容: %v", legacyEntries)
	}
	// 再次启动与直接 Open 回读一致。
	reopened, err := Open(newDir)
	if err != nil {
		t.Fatalf("Open 升级后文件: %v", err)
	}
	if again := reopened.Get(); again.Version != 2 || again.Vault != "/new/vault" || again.Default != "atlas" {
		t.Fatalf("回读不符: %+v", again)
	}
	second, err := Bootstrap(newDir, legacyDir)
	if err != nil {
		t.Fatalf("第二次 Bootstrap: %v", err)
	}
	if again := second.Get(); again.Version != 2 || again.Vault != "/new/vault" {
		t.Fatalf("再次启动不符: %+v", again)
	}

	t.Run("升级写盘失败保留 v1 原件", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "desk")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "settings.json")
		if err := os.WriteFile(path, newV1, 0o644); err != nil {
			t.Fatal(err)
		}
		before := append([]byte(nil), newV1...)
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		if _, err := Bootstrap(dir, ""); err == nil {
			t.Fatal("只读目录中的 v1 升级应返回错误")
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatal("升级失败时 v1 原件被破坏")
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		store, err := Bootstrap(dir, "")
		if err != nil {
			t.Fatalf("修复权限后重试升级失败: %v", err)
		}
		if got := store.Get(); got.Version != 2 || got.Vault != "/new/vault" || got.SQLite != "" {
			t.Fatalf("重试升级结果不符: %+v", got)
		}
	})
}
