package settings

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestConfigV2RoundTripAndClone 验证 v2 配置（Builtin 覆盖、关联内置的手工项）
// 逐字段回读，clone 深度隔离，校验失败时原配置不变。
func TestConfigV2RoundTripAndClone(t *testing.T) {
	dir := t.TempDir()
	if _, err := Bootstrap(dir, ""); err != nil {
		t.Fatalf("Bootstrap 默认配置: %v", err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	c := store.Get()
	c.Builtin = map[string]BuiltinChoice{
		"pi":     {Override: "custom-model"},
		"claude": {Disabled: true, Override: "sonnet"},
	}
	c.Default = "builtin:pi"
	c.Runtimes = []Runtime{
		{ID: "agent", Executable: "/opt/bin/agent", Kind: "pi", Override: "m1", Args: []string{"--flag", "with space"}, Enabled: true},
		{ID: "manual", Executable: "/opt/bin/manual", Models: []string{"x", "y"}, DefaultModel: "y", Enabled: true},
	}
	if err := store.Replace(c); err != nil {
		t.Fatalf("Replace v2: %v", err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got := reopened.Get()
	if got.Version != 2 || got.Default != "builtin:pi" {
		t.Fatalf("标量字段不符: %+v", got)
	}
	if got.Builtin["pi"] != (BuiltinChoice{Override: "custom-model"}) {
		t.Fatalf("Builtin pi = %+v", got.Builtin["pi"])
	}
	if got.Builtin["claude"] != (BuiltinChoice{Disabled: true, Override: "sonnet"}) {
		t.Fatalf("Builtin claude = %+v", got.Builtin["claude"])
	}
	if len(got.Runtimes) != 2 {
		t.Fatalf("Runtimes 数量 = %d", len(got.Runtimes))
	}
	if got.Runtimes[0].Kind != "pi" || got.Runtimes[0].Override != "m1" || !got.Runtimes[0].Enabled ||
		len(got.Runtimes[0].Args) != 2 || got.Runtimes[0].Args[1] != "with space" {
		t.Fatalf("agent 回读不符: %+v", got.Runtimes[0])
	}
	if got.Runtimes[1].Kind != "" || got.Runtimes[1].Override != "" || got.Runtimes[1].DefaultModel != "y" {
		t.Fatalf("manual 回读不符: %+v", got.Runtimes[1])
	}

	// clone 隔离：修改调用方拿到的值不影响 Store。
	got.Builtin["pi"] = BuiltinChoice{Disabled: true}
	got.Runtimes[0].Override = "hacked"
	got.Runtimes[1].Models[0] = "hacked"
	got.Runtimes[1].Args = append(got.Runtimes[1].Args, "--x")
	fresh := reopened.Get()
	if fresh.Builtin["pi"].Override != "custom-model" || fresh.Runtimes[0].Override != "m1" ||
		fresh.Runtimes[1].Models[0] != "x" || len(fresh.Runtimes[1].Args) != 0 {
		t.Fatalf("clone 未隔离: %+v", fresh)
	}

	// 校验失败时原配置保持不变。
	before := reopened.Get()
	err = reopened.Update(func(p *Config) error {
		p.Builtin["pi"] = BuiltinChoice{Override: "pending"}
		p.Runtimes[0].Kind = "unknown"
		return nil
	})
	if err == nil {
		t.Fatal("无效更新应被拒绝")
	}
	after := reopened.Get()
	if after.Builtin["pi"].Override != "custom-model" || after.Runtimes[0].Kind != "pi" {
		t.Fatalf("失败更新污染配置: %+v", after)
	}
	if !bytes.Equal([]byte(before.Builtin["pi"].Override), []byte(after.Builtin["pi"].Override)) {
		t.Fatal("配置变化")
	}
}

// TestConfigV2Validation 验证 Builtin 键、Kind/Override 组合、固定 SQLite 与版本校验。
func TestConfigV2Validation(t *testing.T) {
	dir := t.TempDir()
	store, err := Bootstrap(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	base := Config{
		Version: 2,
		Runtimes: []Runtime{
			{ID: "manual", Executable: "/opt/manual", Models: []string{"a", "b"}, DefaultModel: "a", Enabled: true},
		},
	}
	if err := store.Replace(base); err != nil {
		t.Fatalf("Replace base: %v", err)
	}

	invalid := []struct {
		name string
		edit func(c Config) Config
	}{
		{"未知内置键", func(c Config) Config { c.Builtin = map[string]BuiltinChoice{"gemini": {Override: "g"}}; return c }},
		{"未知 Kind", func(c Config) Config {
			c.Runtimes = append(c.Runtimes, Runtime{ID: "x", Executable: "/x", Kind: "codex", Enabled: true})
			return c
		}},
		{"关联项仍带模型列表", func(c Config) Config {
			c.Runtimes = append(c.Runtimes, Runtime{ID: "x", Executable: "/x", Kind: "pi", Models: []string{"m"}})
			return c
		}},
		{"关联项仍带旧默认模型", func(c Config) Config {
			c.Runtimes = append(c.Runtimes, Runtime{ID: "x", Executable: "/x", Kind: "pi", DefaultModel: "m"})
			return c
		}},
		{"未关联项带覆盖值", func(c Config) Config {
			c.Runtimes[0].Override = "custom"
			return c
		}},
		{"v2 写入 sqlitePath", func(c Config) Config { c.SQLite = "/tmp/x.db"; return c }},
		{"过高版本", func(c Config) Config { c.Version = 3; return c }},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			bad := tc.edit(store.Get())
			if err := store.Replace(bad); err == nil {
				t.Fatal("无效配置被接受")
			}
			if got := store.Get(); got.Runtimes[0].ID != "manual" || got.Builtin != nil {
				t.Fatalf("失败后配置变化: %+v", got)
			}
		})
	}

	// 启用的内置键可作为全局默认。
	ok := store.Get()
	ok.Default = "builtin:claude"
	if err := store.Replace(ok); err != nil {
		t.Fatalf("启用内置键作为默认: %v", err)
	}
	if got := store.Get(); got.Default != "builtin:claude" {
		t.Fatalf("Default = %q", got.Default)
	}
	// 停用该内置项后默认引用清空。
	ok = store.Get()
	ok.Builtin = map[string]BuiltinChoice{"claude": {Disabled: true}}
	if err := store.Replace(ok); err != nil {
		t.Fatalf("停用内置项: %v", err)
	}
	if got := store.Get(); got.Default != "" {
		t.Fatalf("停用内置默认项后 Default = %q, want 空", got.Default)
	}
	// 空选择（恢复跟随）被清理，不写入跟踪值。
	ok = store.Get()
	ok.Builtin = map[string]BuiltinChoice{"pi": {}}
	if err := store.Replace(ok); err != nil {
		t.Fatalf("清空覆盖: %v", err)
	}
	if got := store.Get(); got.Builtin != nil {
		t.Fatalf("空选择不应保留: %+v", got.Builtin)
	}
	// 手工项停用默认清空行为仍有效。
	ok = store.Get()
	ok.Default = "manual"
	ok.Runtimes[0].Enabled = false
	if err := store.Replace(ok); err != nil {
		t.Fatal(err)
	}
	if got := store.Get(); got.Default != "" {
		t.Fatalf("手工项停用后 Default = %q", got.Default)
	}
}

// TestOpenVersionCompat 验证版本 0 按旧版兼容、v1 可读写、过高版本与损坏文件被拒绝且不被覆盖。
func TestOpenVersionCompat(t *testing.T) {
	t.Run("版本 0 兼容旧版", func(t *testing.T) {
		dir := t.TempDir()
		writeMode(t, filepath.Join(dir, "settings.json"),
			[]byte(`{"hcPath":"/bin/hc","vaultPath":"/tmp/v","sqlitePath":"/tmp/old.db","runtimes":[]}`), 0o644)
		store, err := Open(dir)
		if err != nil {
			t.Fatalf("Open v0: %v", err)
		}
		got := store.Get()
		if got.Version != 1 || got.SQLite != "/tmp/old.db" || got.Vault != "/tmp/v" || got.HCPath != "/bin/hc" {
			t.Fatalf("v0 兼容结果不符: %+v", got)
		}
	})

	t.Run("过高版本拒绝且文件不变", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "settings.json")
		bad := []byte(`{"version":3,"vaultPath":"/tmp/future"}`)
		writeMode(t, path, bad, 0o644)
		if _, err := Open(dir); err == nil {
			t.Fatal("过高版本应被拒绝")
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(bad, after) {
			t.Fatal("过高版本文件被改动")
		}
	})

	t.Run("损坏文件拒绝且 Save 不覆盖", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		path := filepath.Join(home, ".desk", "settings.json")
		bad := []byte(`{"version":2,"vaultPath":`)
		writeMode(t, path, bad, 0o600)
		if err := Save(Config{Version: 2, Vault: "/tmp/other"}); err == nil {
			t.Fatal("Save 不应覆盖损坏文件")
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(bad, after) {
			t.Fatal("损坏文件被覆盖")
		}
		if got := LoadOrDefault(); got.Version != 2 || got.Vault != "" {
			t.Fatalf("损坏时 LoadOrDefault = %+v", got)
		}
	})
}

// TestAssociate 验证按 kind 到程序路径关联手工项：保留 ID、启停、参数与显式模型偏好，
// 迁移旧默认模型为覆盖值并清除旧模型字段，仅迁移一次，路径不同不合并，共享程序各自关联。
func TestAssociate(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	piReal := filepath.Join(bin, "pi")
	claudeReal := filepath.Join(bin, "claude")
	for _, p := range []string{piReal, claudeReal} {
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	piLink := filepath.Join(root, "pi-link")
	if err := os.Symlink(piReal, piLink); err != nil {
		t.Fatal(err)
	}

	cfg := Config{
		Version: 2,
		Runtimes: []Runtime{
			{ID: "work-pi", Executable: piLink, Models: []string{"a", "b"}, DefaultModel: "b", Args: []string{"--profile", "work"}, Enabled: true},
			{ID: "second-pi", Executable: piReal, Models: []string{"c"}, DefaultModel: "c", Enabled: false},
			{ID: "other-id", Executable: filepath.Join(bin, "other-pi"), Models: []string{"m"}, DefaultModel: "m", Enabled: true},
			{ID: "explicit", Executable: claudeReal, Models: []string{"legacy"}, DefaultModel: "legacy", Override: "custom", Enabled: true},
			{ID: "manual", Executable: filepath.Join(bin, "manual"), Models: []string{"x"}, DefaultModel: "x", Enabled: true},
		},
	}
	paths := map[string]string{"pi": piReal, "claude": claudeReal}

	if !cfg.Associate(paths) {
		t.Fatal("Associate 应返回 true")
	}
	work := cfg.Runtimes[0]
	if work.Kind != "pi" || work.Override != "b" || work.DefaultModel != "" || len(work.Models) != 0 ||
		work.ID != "work-pi" || !work.Enabled || !slices.Equal(work.Args, []string{"--profile", "work"}) {
		t.Fatalf("work-pi 关联不符: %+v", work)
	}
	second := cfg.Runtimes[1]
	if second.Kind != "pi" || second.Override != "c" || second.Enabled || second.DefaultModel != "" || len(second.Models) != 0 {
		t.Fatalf("second-pi 应共享程序并保留原启停: %+v", second)
	}
	diff := cfg.Runtimes[2]
	if diff.Kind != "" || diff.Override != "" || diff.DefaultModel != "m" || len(diff.Models) != 1 {
		t.Fatalf("仅 ID 同名路径不同不应合并: %+v", diff)
	}
	explicit := cfg.Runtimes[3]
	if explicit.Kind != "claude" || explicit.Override != "custom" || explicit.DefaultModel != "" || len(explicit.Models) != 0 {
		t.Fatalf("已有显式覆盖应保留: %+v", explicit)
	}
	manual := cfg.Runtimes[4]
	if manual.Kind != "" || manual.Override != "" || manual.DefaultModel != "x" || len(manual.Models) != 1 {
		t.Fatalf("未匹配项不应变化: %+v", manual)
	}

	// 再次关联无变化，不重复迁移或覆盖。
	snapshot := clone(cfg)
	if cfg.Associate(paths) {
		t.Fatal("重复 Associate 应返回 false")
	}
	if cfg.Runtimes[0].Override != "b" || cfg.Runtimes[3].Override != "custom" {
		t.Fatalf("重复关联改变配置: %+v", cfg.Runtimes)
	}

	// 结果可通过校验并原子保存回读。
	dir := t.TempDir()
	store, err := Bootstrap(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Replace(cfg); err != nil {
		t.Fatalf("Replace 关联配置: %v", err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.Get()
	if len(got.Runtimes) != len(snapshot.Runtimes) || got.Runtimes[0].Kind != "pi" || got.Runtimes[0].Override != "b" ||
		got.Runtimes[3].Kind != "claude" || got.Runtimes[3].Override != "custom" {
		t.Fatalf("回读关联配置不符: %+v", got.Runtimes)
	}
}

// TestAssociateOnlyMigratesOnce 验证已关联项不被再次迁移，空 paths 不改动配置。
func TestAssociateOnlyMigratesOnce(t *testing.T) {
	cfg := Config{
		Version: 2,
		Runtimes: []Runtime{
			{ID: "done", Executable: "/opt/pi", Kind: "pi", Override: "kept", Enabled: true},
		},
	}
	if cfg.Associate(map[string]string{"pi": "/opt/pi"}) {
		t.Fatal("已关联项不应产生变更")
	}
	if cfg.Runtimes[0].Override != "kept" || cfg.Runtimes[0].Kind != "pi" {
		t.Fatalf("已关联项被改动: %+v", cfg.Runtimes[0])
	}
	other := Config{Version: 2, Runtimes: []Runtime{{ID: "m", Executable: "/opt/pi", DefaultModel: "", Enabled: true}}}
	if other.Associate(nil) || other.Associate(map[string]string{"pi": ""}) {
		t.Fatal("空路径不应产生关联")
	}
	if other.Runtimes[0].Kind != "" {
		t.Fatalf("空路径误关联: %+v", other.Runtimes[0])
	}
}
