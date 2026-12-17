package probe

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParsePiList(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "pi-list.txt"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := parsePiList(raw)
	if err != nil {
		t.Fatalf("parsePiList: %v", err)
	}
	want := []string{"alpha/shared", "beta/shared", "alpha/only-alpha"}
	if !slices.Equal(got, want) {
		t.Fatalf("parsePiList = %v, want %v", got, want)
	}
	empty := []byte("No models available. Use /login to log into a provider via OAuth or API key. See:\n  /tmp/docs/providers.md\n  /tmp/docs/models.md\n")
	if got, err := parsePiList(empty); err != nil || len(got) != 0 {
		t.Fatalf("合法空结果 = %v, %v", got, err)
	}
	headerOnly := []byte("provider  model  context  max-out  thinking  images\n")
	if got, err := parsePiList(headerOnly); err != nil || len(got) != 0 {
		t.Fatalf("仅表头 = %v, %v", got, err)
	}
	for _, bad := range [][]byte{
		{},
		[]byte("hello world"),
		[]byte("provider  model  context\n"),
		[]byte("provider  model  context  max-out  thinking  images\nalpha  shared\n"),
		[]byte("provider  model  context  max-out  thinking  images\nalpha  shared  200K  32K  yes  no  extra\n"),
	} {
		if got, err := parsePiList(bad); err == nil {
			t.Fatalf("异常输出 %q 应失败，得到 %v", bad, got)
		}
	}
}

func TestPiDiscovery(t *testing.T) {
	fixture := filepath.Join("testdata", "pi-list.txt")
	absFixture, err := filepath.Abs(fixture)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("命令行清单与配置目录覆盖", func(t *testing.T) {
		home := t.TempDir()
		binDir := t.TempDir()
		cfgDir := t.TempDir()
		log := filepath.Join(t.TempDir(), "calls.log")
		script := fakeScript(t, filepath.Join(binDir, "pi"), `printf '%s\n' "$*" >> "`+log+`"
case "$1" in
  --version) printf 'pi 9.9.9-test\n' ;;
  --list-models) /bin/cat "`+absFixture+`" ;;
  *) exit 9 ;;
esac`)
		writeFile(t, filepath.Join(cfgDir, "settings.json"), `{"defaultProvider":"beta","defaultModel":"shared","extra":"fixture-private"}`)
		// 默认配置目录中的另一份设置不应被读到。
		writeFile(t, filepath.Join(home, ".pi", "agent", "settings.json"), `{"defaultProvider":"wrong","defaultModel":"wrong"}`)
		env := []string{"HOME=" + home, "PATH=" + binDir, "PI_CODING_AGENT_DIR=" + cfgDir, "EXTRA=fixture-private"}
		host := Host{Home: home, Dirs: []string{binDir}, Env: env}
		cat, err := host.Discover(t.Context(), "pi")
		if err != nil {
			t.Fatalf("Discover pi: %v", err)
		}
		if cat.Kind != "pi" || cat.Executable != script || cat.Version != "9.9.9-test" {
			t.Fatalf("Catalog 元信息 = %+v", cat)
		}
		if !slices.Equal(cat.Models, []string{"alpha/shared", "beta/shared", "alpha/only-alpha"}) {
			t.Fatalf("Models = %v", cat.Models)
		}
		if cat.DefaultModel != "beta/shared" || cat.Source != SourcePiList || !cat.Complete || cat.RefreshedAt <= 0 {
			t.Fatalf("Catalog = %+v", cat)
		}
		logged, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Split(strings.TrimSpace(string(logged)), "\n"); !slices.Equal(got, []string{"--version", "--list-models"}) {
			t.Fatalf("假程序调用 = %v", got)
		}
	})

	t.Run("默认配置目录", func(t *testing.T) {
		home := t.TempDir()
		binDir := t.TempDir()
		fakeScript(t, filepath.Join(binDir, "pi"), `case "$1" in
  --version) printf 'pi 1.0.0\n' ;;
  --list-models) printf 'provider  model  context  max-out  thinking  images\na  m  1K  1K  no  no\n' ;;
esac`)
		writeFile(t, filepath.Join(home, ".pi", "agent", "settings.json"), `{"defaultProvider":"a","defaultModel":"m"}`)
		host := Host{Home: home, Dirs: []string{binDir}, Env: []string{"HOME=" + home, "PATH=" + binDir}}
		cat, err := host.Discover(t.Context(), "pi")
		if err != nil {
			t.Fatalf("Discover pi: %v", err)
		}
		if cat.DefaultModel != "a/m" || !slices.Equal(cat.Models, []string{"a/m"}) || !cat.Complete {
			t.Fatalf("Catalog = %+v", cat)
		}
	})

	t.Run("命令失败回退models.json", func(t *testing.T) {
		home := t.TempDir()
		binDir := t.TempDir()
		cfgDir := t.TempDir()
		fakeScript(t, filepath.Join(binDir, "pi"), `case "$1" in
  --version) printf 'pi 1.2.3\n' ;;
  --list-models) printf 'fixture-private garbage\n'; printf 'fixture-private\n' >&2; exit 3 ;;
esac`)
		writeFile(t, filepath.Join(cfgDir, "settings.json"), `{"defaultProvider":"a","defaultModel":"m"}`)
		writeFile(t, filepath.Join(cfgDir, "models.json"), `{"providers":{
			"zeta":{"apiKey":"fixture-private","models":[{"id":"zeta-one","name":"fixture-private"},{"id":"two"}]},
			"alpha":{"models":[{"id":"a"}]}
		},"secret":"fixture-private"}`)
		host := Host{Home: home, Dirs: []string{binDir}, Env: []string{"HOME=" + home, "PATH=" + binDir, "PI_CODING_AGENT_DIR=" + cfgDir}}
		cat, err := host.Discover(t.Context(), "pi")
		if err == nil {
			t.Fatal("命令失败应返回诊断错误")
		}
		if cat.Complete || cat.Source != SourcePiModels {
			t.Fatalf("Catalog = %+v", cat)
		}
		if !slices.Equal(cat.Models, []string{"alpha/a", "zeta/zeta-one", "zeta/two"}) {
			t.Fatalf("Models = %v", cat.Models)
		}
		if cat.DefaultModel != "a/m" || cat.Version != "1.2.3" {
			t.Fatalf("Catalog = %+v", cat)
		}
		encoded, _ := json.Marshal(cat)
		if bytes.Contains(encoded, []byte("fixture-private")) || strings.Contains(err.Error(), "fixture-private") {
			t.Fatalf("隐私字段泄露: %s / %v", encoded, err)
		}
	})

	t.Run("合法空结果不回退", func(t *testing.T) {
		home := t.TempDir()
		binDir := t.TempDir()
		cfgDir := t.TempDir()
		fakeScript(t, filepath.Join(binDir, "pi"), `case "$1" in
  --version) printf 'pi 1.0.0\n' ;;
  --list-models) printf 'No models available. Use /login to log into a provider via OAuth or API key. See:\n  /tmp/x/providers.md\n  /tmp/x/models.md\n' ;;
esac`)
		writeFile(t, filepath.Join(cfgDir, "models.json"), `{"providers":{"alpha":{"models":[{"id":"should-not-use"}]}}}`)
		host := Host{Home: home, Dirs: []string{binDir}, Env: []string{"HOME=" + home, "PATH=" + binDir, "PI_CODING_AGENT_DIR=" + cfgDir}}
		cat, err := host.Discover(t.Context(), "pi")
		if err != nil {
			t.Fatalf("Discover pi: %v", err)
		}
		if len(cat.Models) != 0 || !cat.Complete || cat.Source != SourcePiList || cat.DefaultModel != "" {
			t.Fatalf("Catalog = %+v", cat)
		}
	})

	t.Run("异常格式回退与损坏配置", func(t *testing.T) {
		home := t.TempDir()
		binDir := t.TempDir()
		cfgDir := t.TempDir()
		fakeScript(t, filepath.Join(binDir, "pi"), `case "$1" in
  --version) printf 'pi 1.0.0\n' ;;
  --list-models) printf 'unexpected layout\n' ;;
esac`)
		writeFile(t, filepath.Join(cfgDir, "settings.json"), `{"defaultProvider":"b","defaultModel":"x","secret":"fixture-private"}`)
		writeFile(t, filepath.Join(cfgDir, "models.json"), `{"providers":{"b":{"models":[{"id":"x"}]}}}`)
		host := Host{Home: home, Dirs: []string{binDir}, Env: []string{"HOME=" + home, "PATH=" + binDir, "PI_CODING_AGENT_DIR=" + cfgDir}}
		cat, err := host.Discover(t.Context(), "pi")
		if err == nil || cat.Source != SourcePiModels || cat.Complete || !slices.Equal(cat.Models, []string{"b/x"}) {
			t.Fatalf("Catalog = %+v, err = %v", cat, err)
		}
		if cat.DefaultModel != "b/x" {
			t.Fatalf("DefaultModel = %q", cat.DefaultModel)
		}

		writeFile(t, filepath.Join(cfgDir, "settings.json"), `{`)
		cat, err = host.Discover(t.Context(), "pi")
		if err == nil {
			t.Fatal("损坏 settings.json 应报错")
		}
		if cat.DefaultModel != "" || !slices.Equal(cat.Models, []string{"b/x"}) {
			t.Fatalf("Catalog = %+v", cat)
		}
	})

	t.Run("程序缺失不回落宿主", func(t *testing.T) {
		home := t.TempDir()
		cfgDir := t.TempDir()
		writeFile(t, filepath.Join(cfgDir, "settings.json"), `{"defaultModel":"only-model"}`)
		writeFile(t, filepath.Join(cfgDir, "models.json"), `{"providers":{"p":{"models":[{"id":"only-model"}]}}}`)
		host := Host{Home: home, Dirs: []string{t.TempDir()}, Env: []string{"HOME=" + home, "PATH=", "PI_CODING_AGENT_DIR=" + cfgDir}}
		cat, err := host.Discover(t.Context(), "pi")
		if !errors.Is(err, ErrMissing) {
			t.Fatalf("err = %v, want ErrMissing", err)
		}
		if cat.Executable != "" || cat.Complete || cat.DefaultModel != "only-model" || !slices.Equal(cat.Models, []string{"p/only-model"}) {
			t.Fatalf("Catalog = %+v", cat)
		}
	})
}

func TestClaudeDiscovery(t *testing.T) {
	t.Run("别名映射与显式限制", func(t *testing.T) {
		home := t.TempDir()
		binDir := t.TempDir()
		cfgDir := t.TempDir()
		log := filepath.Join(t.TempDir(), "calls.log")
		script := fakeScript(t, filepath.Join(binDir, "claude"), `printf '%s\n' "$*" >> "`+log+`"
case "$1" in
  --version) printf '2.1.351 (Claude Code)\n' ;;
  *) printf 'fixture-private\n' >&2; exit 9 ;;
esac`)
		writeFile(t, filepath.Join(cfgDir, "settings.json"), `{
			"model":"top-model",
			"availableModels":["sonnet","claude-allowed"],
			"env":{
				"ANTHROPIC_MODEL":"env-model",
				"ANTHROPIC_DEFAULT_SONNET_MODEL":"claude-fake-sonnet",
				"ANTHROPIC_DEFAULT_OPUS_MODEL":"disallowed",
				"ANTHROPIC_DEFAULT_HAIKU_MODEL":"claude-fake-haiku",
				"ANTHROPIC_AUTH_TOKEN":"fixture-private"
			},
			"secret":"fixture-private"
		}`)
		host := Host{Home: home, Dirs: []string{binDir}, Env: []string{
			"HOME=" + home, "PATH=" + binDir, "CLAUDE_CONFIG_DIR=" + cfgDir,
			"ANTHROPIC_MODEL=sonnet", "ANTHROPIC_API_KEY=fixture-private",
		}}
		claude, err := host.Discover(t.Context(), "claude")
		if err != nil {
			t.Fatalf("Discover claude: %v", err)
		}
		if claude.Kind != "claude" || claude.Executable != script || claude.Version != "2.1.351" {
			t.Fatalf("Catalog 元信息 = %+v", claude)
		}
		if claude.Complete || claude.Source != SourceClaudeSettings || claude.DefaultModel != "sonnet" {
			t.Fatalf("Catalog = %+v", claude)
		}
		for _, want := range []string{"sonnet", "claude-fake-sonnet", "claude-allowed"} {
			if !slices.Contains(claude.Models, want) {
				t.Fatalf("Models 缺少 %q: %v", want, claude.Models)
			}
		}
		for _, banned := range []string{"disallowed", "claude-fake-haiku", "top-model", "env-model"} {
			if slices.Contains(claude.Models, banned) {
				t.Fatalf("Models 不应包含受限项 %q: %v", banned, claude.Models)
			}
		}
		if claude.RefreshedAt <= 0 {
			t.Fatalf("RefreshedAt = %d", claude.RefreshedAt)
		}
		logged, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Split(strings.TrimSpace(string(logged)), "\n"); !slices.Equal(got, []string{"--version"}) {
			t.Fatalf("假程序调用 = %v", got)
		}
		encoded, _ := json.Marshal(claude)
		if bytes.Contains(encoded, []byte("fixture-private")) {
			t.Fatalf("隐私字段泄露: %s", encoded)
		}
	})

	t.Run("默认值优先级与无默认值", func(t *testing.T) {
		home := t.TempDir()
		binDir := t.TempDir()
		cfgDir := t.TempDir()
		fakeScript(t, filepath.Join(binDir, "claude"), `printf '2.1.351 (Claude Code)\n'`)
		writeFile(t, filepath.Join(cfgDir, "settings.json"), `{"model":"top-model","env":{"ANTHROPIC_MODEL":"env-model"}}`)
		baseEnv := []string{"HOME=" + home, "PATH=" + binDir, "CLAUDE_CONFIG_DIR=" + cfgDir}

		host := Host{Home: home, Dirs: []string{binDir}, Env: baseEnv}
		cat, err := host.Discover(t.Context(), "claude")
		if err != nil {
			t.Fatal(err)
		}
		if cat.DefaultModel != "env-model" || !slices.Contains(cat.Models, "env-model") {
			t.Fatalf("settings env 默认值 = %+v", cat)
		}

		hostWithProcess := Host{Home: home, Dirs: []string{binDir}, Env: append(append([]string{}, baseEnv...), "ANTHROPIC_MODEL=process-model")}
		cat, err = hostWithProcess.Discover(t.Context(), "claude")
		if err != nil {
			t.Fatal(err)
		}
		if cat.DefaultModel != "process-model" || !slices.Contains(cat.Models, "process-model") {
			t.Fatalf("进程默认值 = %+v", cat)
		}

		writeFile(t, filepath.Join(cfgDir, "settings.json"), `{"model":"top-model"}`)
		cat, err = host.Discover(t.Context(), "claude")
		if err != nil {
			t.Fatal(err)
		}
		if cat.DefaultModel != "top-model" || !slices.Contains(cat.Models, "top-model") {
			t.Fatalf("model 默认值 = %+v", cat)
		}

		writeFile(t, filepath.Join(cfgDir, "settings.json"), `{}`)
		cat, err = host.Discover(t.Context(), "claude")
		if err != nil {
			t.Fatal(err)
		}
		if cat.DefaultModel != "" || len(cat.Models) != 0 || cat.Complete {
			t.Fatalf("未设默认值不应猜测: %+v", cat)
		}
	})

	t.Run("未知别名与映射候选", func(t *testing.T) {
		home := t.TempDir()
		binDir := t.TempDir()
		cfgDir := t.TempDir()
		fakeScript(t, filepath.Join(binDir, "claude"), `printf '2.1.351 (Claude Code)\n'`)
		writeFile(t, filepath.Join(cfgDir, "settings.json"), `{"model":"mystery-alias"}`)
		host := Host{Home: home, Dirs: []string{binDir}, Env: []string{"HOME=" + home, "PATH=" + binDir, "CLAUDE_CONFIG_DIR=" + cfgDir}}
		cat, err := host.Discover(t.Context(), "claude")
		if err != nil {
			t.Fatal(err)
		}
		if cat.DefaultModel != "mystery-alias" || !slices.Contains(cat.Models, "mystery-alias") {
			t.Fatalf("未知别名保留原值 = %+v", cat)
		}

		writeFile(t, filepath.Join(cfgDir, "settings.json"), `{"env":{
			"ANTHROPIC_DEFAULT_SONNET_MODEL":"fake-sonnet-model",
			"ANTHROPIC_DEFAULT_HAIKU_MODEL":"fake-haiku-model"
		}}`)
		cat, err = host.Discover(t.Context(), "claude")
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"sonnet", "fake-sonnet-model", "haiku", "fake-haiku-model"} {
			if !slices.Contains(cat.Models, want) {
				t.Fatalf("映射候选缺少 %q: %v", want, cat.Models)
			}
		}
		if slices.Contains(cat.Models, "opus") {
			t.Fatalf("未配置映射的别名不应出现: %v", cat.Models)
		}
		if cat.DefaultModel != "" {
			t.Fatalf("未设默认值 = %q", cat.DefaultModel)
		}
	})

	t.Run("配置目录与默认目录", func(t *testing.T) {
		home := t.TempDir()
		binDir := t.TempDir()
		cfgDir := t.TempDir()
		fakeScript(t, filepath.Join(binDir, "claude"), `printf '2.1.351 (Claude Code)\n'`)
		writeFile(t, filepath.Join(cfgDir, "settings.json"), `{"model":"override-model"}`)
		writeFile(t, filepath.Join(home, ".claude", "settings.json"), `{"model":"home-model"}`)
		host := Host{Home: home, Dirs: []string{binDir}, Env: []string{"HOME=" + home, "PATH=" + binDir, "CLAUDE_CONFIG_DIR=" + cfgDir}}
		cat, err := host.Discover(t.Context(), "claude")
		if err != nil || cat.DefaultModel != "override-model" {
			t.Fatalf("覆盖目录 = %+v, %v", cat, err)
		}
		hostNoEnv := Host{Home: home, Dirs: []string{binDir}, Env: []string{"HOME=" + home, "PATH=" + binDir}}
		cat, err = hostNoEnv.Discover(t.Context(), "claude")
		if err != nil || cat.DefaultModel != "home-model" {
			t.Fatalf("默认目录 = %+v, %v", cat, err)
		}
	})

	t.Run("损坏配置与缺失配置", func(t *testing.T) {
		home := t.TempDir()
		binDir := t.TempDir()
		cfgDir := t.TempDir()
		fakeScript(t, filepath.Join(binDir, "claude"), `printf '2.1.351 (Claude Code)\n'`)
		writeFile(t, filepath.Join(cfgDir, "settings.json"), `{"env":{"ANTHROPIC_AUTH_TOKEN":"fixture-private"},`)
		host := Host{Home: home, Dirs: []string{binDir}, Env: []string{"HOME=" + home, "PATH=" + binDir, "CLAUDE_CONFIG_DIR=" + cfgDir}}
		cat, err := host.Discover(t.Context(), "claude")
		if err == nil || !errors.Is(err, ErrBadFormat) {
			t.Fatalf("损坏 JSON err = %v", err)
		}
		if len(cat.Models) != 0 || cat.Complete {
			t.Fatalf("损坏配置 Catalog = %+v", cat)
		}
		encoded, _ := json.Marshal(cat)
		if bytes.Contains(encoded, []byte("fixture-private")) || strings.Contains(err.Error(), "fixture-private") {
			t.Fatalf("隐私泄露: %s / %v", encoded, err)
		}

		emptyCfg := t.TempDir()
		hostMissingSettings := Host{Home: home, Dirs: []string{binDir}, Env: []string{"HOME=" + home, "PATH=" + binDir, "CLAUDE_CONFIG_DIR=" + emptyCfg}}
		cat, err = hostMissingSettings.Discover(t.Context(), "claude")
		if err != nil || cat.DefaultModel != "" || len(cat.Models) != 0 || cat.Complete {
			t.Fatalf("缺失配置 = %+v, %v", cat, err)
		}

		missingBin := Host{Home: home, Dirs: []string{t.TempDir()}, Env: []string{"HOME=" + home, "PATH=", "CLAUDE_CONFIG_DIR=" + cfgDir}}
		cat, err = missingBin.Discover(t.Context(), "claude")
		if !errors.Is(err, ErrMissing) || cat.Executable != "" {
			t.Fatalf("程序缺失 = %+v, %v", cat, err)
		}
	})
}

func TestParseClaudeSettings(t *testing.T) {
	raw := []byte(`{"model":"top","availableModels":["a","a","sonnet"],"env":{
		"ANTHROPIC_MODEL":"env-default",
		"ANTHROPIC_DEFAULT_SONNET_MODEL":"claude-fake-sonnet"
	},"ignored":"fixture-private"}`)
	models, def, err := parseClaudeSettings(raw, " process-model ")
	if err != nil {
		t.Fatal(err)
	}
	if def != "process-model" {
		t.Fatalf("默认值 = %q", def)
	}
	if !slices.Equal(models, []string{"a", "sonnet", "claude-fake-sonnet"}) {
		t.Fatalf("models = %v", models)
	}
	models, def, err = parseClaudeSettings(raw, "")
	if err != nil || def != "env-default" {
		t.Fatalf("env 默认值 = %q, %v", def, err)
	}
	if slices.Contains(models, "env-default") {
		t.Fatalf("受限时不应追加默认值: %v", models)
	}
	if _, _, err := parseClaudeSettings([]byte("{"), ""); err == nil {
		t.Fatal("损坏 JSON 应报错")
	}
	models, def, err = parseClaudeSettings([]byte(`{"model":"top"}`), "")
	if err != nil || def != "top" || !slices.Equal(models, []string{"top"}) {
		t.Fatalf("model 默认值 = %v, %q, %v", models, def, err)
	}
}

func TestCatalogPrivacy(t *testing.T) {
	home := t.TempDir()
	binDir := t.TempDir()
	cfg := t.TempDir()
	fakeScript(t, filepath.Join(binDir, "pi"), `printf 'fixture-private\n' >&2
case "$1" in
  --version) printf 'pi 1.0.0\n' ;;
  --list-models) printf 'provider  model  context  max-out  thinking  images\np  m  1K  1K  no  no\n' ;;
esac`)
	fakeScript(t, filepath.Join(binDir, "claude"), `printf 'fixture-private\n' >&2
printf '2.1.351 (Claude Code)\n'`)
	writeFile(t, filepath.Join(cfg, "pi", "settings.json"), `{"defaultProvider":"p","defaultModel":"m","apiKey":"fixture-private","extra":"fixture-private"}`)
	writeFile(t, filepath.Join(cfg, "pi", "models.json"), `{"providers":{"p":{"apiKey":"fixture-private","models":[{"id":"m","name":"fixture-private"}]}}}`)
	writeFile(t, filepath.Join(cfg, "claude", "settings.json"), `{"model":"sonnet","env":{"ANTHROPIC_AUTH_TOKEN":"fixture-private","ANTHROPIC_DEFAULT_SONNET_MODEL":"fake-m"},"extra":"fixture-private"}`)
	host := Host{Home: home, Dirs: []string{binDir}, Env: []string{
		"HOME=" + home, "PATH=" + binDir,
		"PI_CODING_AGENT_DIR=" + filepath.Join(cfg, "pi"),
		"CLAUDE_CONFIG_DIR=" + filepath.Join(cfg, "claude"),
		"ANTHROPIC_API_KEY=fixture-private",
	}}
	for _, kind := range []string{"pi", "claude"} {
		cat, err := host.Discover(t.Context(), kind)
		if err != nil {
			t.Fatalf("Discover %s: %v", kind, err)
		}
		encoded, merr := json.Marshal(cat)
		if merr != nil {
			t.Fatal(merr)
		}
		if bytes.Contains(encoded, []byte("fixture-private")) {
			t.Fatalf("%s Catalog 泄露夹具隐私: %s", kind, encoded)
		}
	}
	if _, err := host.Discover(t.Context(), "other"); !errors.Is(err, ErrUnknownKind) {
		t.Fatalf("未知 kind err = %v", err)
	}
}
