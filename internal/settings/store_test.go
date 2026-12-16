package settings

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSettingsRoundTrip 验证 AC-27/AC-29：两套配置逐字段重启回读一致，
// 非法更改不落盘，默认项停用或删除后默认引用为空。
func TestSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()

	// 两套完整配置，逐字段不同。
	a := Config{
		Version: 1,
		HCPath:  "/usr/local/bin/hc",
		Vault:   "/tmp/vault-a",
		SQLite:  "/tmp/deck-a.db",
		Default: "codex",
		Runtimes: []Runtime{
			{ID: "codex", Executable: "/opt/codex/bin/codex", Models: []string{"gpt-5", "gpt-5-mini"}, DefaultModel: "gpt-5", Args: []string{"--flag", "with space"}, Enabled: true},
			{ID: "gemini", Executable: "/opt/gemini/gemini", Models: nil, DefaultModel: "", Args: []string{}, Enabled: false},
		},
	}
	b := Config{
		Version: 1,
		HCPath:  "",
		Vault:   "/Users/x/Notes",
		SQLite:  "",
		Default: "gemini",
		Runtimes: []Runtime{
			{ID: "gemini", Executable: "/usr/bin/gemini", Models: []string{"flash"}, DefaultModel: "flash", Args: []string{"-p"}, Enabled: true},
		},
	}

	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// 保存配置 A，重启（重新 Open）后逐字段回读。
	if err := store.Replace(a); err != nil {
		t.Fatalf("Replace(a): %v", err)
	}
	store2, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got := store2.Get()
	if got.HCPath != a.HCPath || got.Vault != a.Vault || got.SQLite != a.SQLite || got.Default != a.Default || got.Version != a.Version {
		t.Errorf("标量字段回读不一致: %+v", got)
	}
	if len(got.Runtimes) != 2 {
		t.Fatalf("Runtimes 数量 = %d, want 2", len(got.Runtimes))
	}
	ra, rb := got.Runtimes[0], got.Runtimes[1]
	if ra.ID != "codex" || ra.Executable != a.Runtimes[0].Executable || ra.DefaultModel != "gpt-5" || !ra.Enabled {
		t.Errorf("Runtime A 回读不一致: %+v", ra)
	}
	if len(ra.Args) != 2 || ra.Args[1] != "with space" {
		t.Errorf("Args 未按项保留空格与顺序: %v", ra.Args)
	}
	if rb.ID != "gemini" || rb.Enabled {
		t.Errorf("Runtime B 回读不一致: %+v", rb)
	}

	// 覆盖保存配置 B 再回读。
	if err := store2.Replace(b); err != nil {
		t.Fatalf("Replace(b): %v", err)
	}
	store3, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen 2: %v", err)
	}
	got = store3.Get()
	if got.Default != "gemini" || got.Vault != b.Vault {
		t.Errorf("配置 B 回读不一致: %+v", got)
	}
	if len(got.Runtimes) != 1 || got.Runtimes[0].ID != "gemini" {
		t.Errorf("配置 B 运行时回读不一致: %+v", got.Runtimes)
	}
}

// TestSettingsValidation 验证非法更改不落盘：标识、路径、模型与默认项校验。
func TestSettingsValidation(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	base := Config{
		Version: 1,
		Runtimes: []Runtime{
			{ID: "codex", Executable: "/opt/codex/codex", Models: []string{"m1"}, DefaultModel: "m1", Enabled: true},
			{ID: "gemini", Executable: "/opt/gemini/gemini", Enabled: true},
		},
	}
	if err := store.Replace(base); err != nil {
		t.Fatalf("Replace(base): %v", err)
	}

	cases := []struct {
		name string
		end  func(c Config) Config
	}{
		{"重复标识", func(c Config) Config { c.Runtimes[1].ID = "codex"; return c }},
		{"非法标识大写", func(c Config) Config { c.Runtimes[1].ID = "Codex2"; return c }},
		{"非法标识数字开头", func(c Config) Config { c.Runtimes[1].ID = "9cli"; return c }},
		{"非法标识过长", func(c Config) Config { c.Runtimes[1].ID = "aaaaaaaaaaaaaaaaa"; return c }},
		{"相对路径程序", func(c Config) Config { c.Runtimes[1].Executable = "gemini"; return c }},
		{"默认模型不在列表", func(c Config) Config { c.Runtimes[0].DefaultModel = "nope"; return c }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad := tc.end(store.Get())
			if err := store.Replace(bad); err == nil {
				t.Fatal("非法配置被接受")
			}
			// 上次有效值仍在。
			if got := store.Get(); got.Runtimes[0].ID != "codex" || got.Runtimes[0].DefaultModel != "m1" || !got.Runtimes[0].Enabled {
				t.Errorf("非法更改影响了保存值: %+v", got.Runtimes[0])
			}
		})
	}

	// 文件未被破坏：合法更改仍成功。
	okc := store.Get()
	okc.HCPath = "/bin/hc"
	if err := store.Replace(okc); err != nil {
		t.Fatalf("合法更改失败: %v", err)
	}
}

// TestSettingsDefaultLifecycle 验证 AC-29：停用或删除默认项后默认引用为空。
func TestSettingsDefaultLifecycle(t *testing.T) {
	dir := t.TempDir()
	store, _ := Open(dir)
	c := Config{Version: 1, Runtimes: []Runtime{
		{ID: "a", Executable: "/a", Enabled: true},
		{ID: "b", Executable: "/b", Enabled: true},
	}, Default: "a"}
	if err := store.Replace(c); err != nil {
		t.Fatalf("Replace: %v", err)
	}

	// 停用默认项：默认引用清空，配置保留。
	c = store.Get()
	c.Runtimes[0].Enabled = false
	if err := store.Replace(c); err != nil {
		t.Fatalf("停用默认项: %v", err)
	}
	if got := store.Get(); got.Default != "" {
		t.Errorf("停用后 Default = %q, want 空", got.Default)
	}
	if len(store.Get().Runtimes) != 2 {
		t.Error("停用不应删除配置")
	}

	// 重新启用后由用户选择：设置回 a。
	c = store.Get()
	c.Runtimes[0].Enabled = true
	c.Default = "a"
	if err := store.Replace(c); err != nil {
		t.Fatalf("启用并设默认: %v", err)
	}

	// 删除默认项：引用清空，条目移除。
	c = store.Get()
	c.Runtimes = c.Runtimes[1:]
	c.Default = ""
	if err := store.Replace(c); err != nil {
		t.Fatalf("删除默认项: %v", err)
	}
	if got := store.Get(); got.Default != "" || len(got.Runtimes) != 1 || got.Runtimes[0].ID != "b" {
		t.Errorf("删除后状态不符: %+v", got)
	}

	// 重启后一致。
	s2, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if got := s2.Get(); got.Default != "" || len(got.Runtimes) != 1 {
		t.Errorf("重启后状态不符: %+v", got)
	}
}

// TestSettingsFirstRun 验证 AC-1/27/29/31/32/34/35 的首启路径（R8）：
// 配置目录不存在时（全新 Mac 首次安装），首次保存自动创建目录并成功落盘，
// 重启（重新 Open）后逐项回读；后续 Update 仍成功。
func TestSettingsFirstRun(t *testing.T) {
	// 目录不存在：模拟全新 Mac 上 ~/Library/Application Support/Deck 缺失。
	dir := filepath.Join(t.TempDir(), "Deck")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("前置：目录应不存在，Stat err = %v", err)
	}

	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open（目录不存在）: %v", err)
	}
	c := Config{
		Version: 1,
		Vault:   "/tmp/vault",
		Runtimes: []Runtime{
			{ID: "codex", Executable: "/opt/codex/codex", Models: []string{"m1"}, DefaultModel: "m1", Enabled: true},
		},
	}
	if err := store.Replace(c); err != nil {
		t.Fatalf("首次保存（目录不存在）失败: %v", err)
	}

	// 目录已被创建，settings.json 落盘。
	fi, err := os.Stat(filepath.Join(dir, "settings.json"))
	if err != nil || fi.IsDir() {
		t.Fatalf("settings.json 未落盘: %v", err)
	}

	// 重启（重新 Open）回读一致。
	s2, err := Open(dir)
	if err != nil {
		t.Fatalf("重开: %v", err)
	}
	if got := s2.Get(); got.Vault != c.Vault || len(got.Runtimes) != 1 || got.Runtimes[0].ID != "codex" {
		t.Errorf("重启回读不一致: %+v", got)
	}

	// 首启后的后续更新（启停、默认项、hc/SQLite 路径）同样成功。
	if err := s2.Update(func(p *Config) error {
		p.HCPath = "/usr/local/bin/hc"
		p.SQLite = "/tmp/deck.db"
		return nil
	}); err != nil {
		t.Fatalf("首启后 Update: %v", err)
	}
	s3, err := Open(dir)
	if err != nil {
		t.Fatalf("重开 2: %v", err)
	}
	if got := s3.Get(); got.HCPath != "/usr/local/bin/hc" || got.SQLite != "/tmp/deck.db" {
		t.Errorf("二次更新回读不一致: %+v", got)
	}
}

// TestSettingsAtomicWrite 验证同目录临时写、同步、替换：写入中断不破坏旧文件。
func TestSettingsAtomicWrite(t *testing.T) {
	dir := t.TempDir()
	store, _ := Open(dir)
	c := Config{Version: 1, HCPath: "/hc", Runtimes: []Runtime{{ID: "a", Executable: "/a", Enabled: true}}}
	if err := store.Replace(c); err != nil {
		t.Fatal(err)
	}
	// 损坏临时文件不应影响正式文件。
	tmp := filepath.Join(dir, "settings.json.tmp")
	if err := writeFile(tmp, []byte("garbage")); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatalf("带垃圾临时文件重开: %v", err)
	}
	if got := s2.Get(); got.HCPath != "/hc" {
		t.Errorf("临时文件破坏了正式文件: %+v", got)
	}
}
