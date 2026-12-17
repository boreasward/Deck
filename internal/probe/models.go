package probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Catalog 是某个本机 CLI 发现到的模型候选快照。
type Catalog struct {
	Kind         string
	Executable   string
	Version      string
	Models       []string
	DefaultModel string
	Source       string
	Complete     bool
	RefreshedAt  int64
}

// 发现来源标识；缓存与界面用其区分完整清单与部分本机配置。
const (
	SourcePiList         = "pi --list-models"
	SourcePiModels       = "models.json"
	SourceClaudeSettings = "claude settings"
)

const piListTimeout = 5 * time.Second

// Discover 只读发现 kind（pi 或 claude）的本机模型信息。失败时允许同时
// 返回部分信息与分类错误。不读取认证文件，不发起推理或登录请求。
func (h Host) Discover(ctx context.Context, kind string) (Catalog, error) {
	switch kind {
	case "pi":
		return h.discoverPi(ctx)
	case "claude":
		return h.discoverClaude(ctx)
	default:
		return Catalog{Kind: kind, Models: []string{}, RefreshedAt: time.Now().Unix()},
			fmt.Errorf("%w: %s", ErrUnknownKind, kind)
	}
}

func (h Host) runtimeConfigDir(envKey string, fallback ...string) (string, error) {
	if value := strings.TrimSpace(h.getenv(envKey)); value != "" {
		return value, nil
	}
	if h.Home == "" {
		return "", ErrNoHome
	}
	parts := append([]string{h.Home}, fallback...)
	return filepath.Join(parts...), nil
}

// --- Pi ---

type piSettings struct {
	DefaultProvider string `json:"defaultProvider"`
	DefaultModel    string `json:"defaultModel"`
}

func readPiDefaultModel(dir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("读取 Pi 配置失败: %w", err)
	}
	var settings piSettings
	if err := json.Unmarshal(raw, &settings); err != nil {
		// 不携带原始内容或解码细节，避免配置中的无关字段进入错误。
		return "", fmt.Errorf("%w: Pi settings.json 无效", ErrBadFormat)
	}
	model := strings.TrimSpace(settings.DefaultModel)
	provider := strings.TrimSpace(settings.DefaultProvider)
	if model == "" {
		return "", nil
	}
	if provider != "" {
		return provider + "/" + model, nil
	}
	return model, nil
}

type piModelsFile struct {
	Providers map[string]struct {
		Models []struct {
			ID string `json:"id"`
		} `json:"models"`
	} `json:"providers"`
}

// readPiModelsJSON 仅提取 providers.<name>.models[].id；其他字段（包括认证
// 信息）只在解码时被忽略，不进入结果或错误。
func readPiModelsJSON(dir string) ([]string, bool, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "models.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("读取 Pi models.json 失败: %w", err)
	}
	var file piModelsFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, false, fmt.Errorf("%w: Pi models.json 无效", ErrBadFormat)
	}
	names := make([]string, 0, len(file.Providers))
	for name := range file.Providers {
		names = append(names, name)
	}
	sort.Strings(names)
	models := []string{}
	seen := map[string]bool{}
	for _, rawName := range names {
		name := strings.TrimSpace(rawName)
		if name == "" {
			continue
		}
		for _, model := range file.Providers[rawName].Models {
			id := strings.TrimSpace(model.ID)
			if id == "" {
				continue
			}
			full := name + "/" + id
			if !seen[full] {
				seen[full] = true
				models = append(models, full)
			}
		}
	}
	return models, true, nil
}

func (h Host) discoverPi(ctx context.Context) (Catalog, error) {
	cat := Catalog{Kind: "pi", Models: []string{}, RefreshedAt: time.Now().Unix()}
	var errs []error
	dir, dirErr := h.runtimeConfigDir("PI_CODING_AGENT_DIR", ".pi", "agent")
	if dirErr != nil {
		errs = append(errs, dirErr)
	} else {
		defaultModel, err := readPiDefaultModel(dir)
		if err != nil {
			errs = append(errs, err)
		} else {
			cat.DefaultModel = defaultModel
		}
	}
	fallback := func() {
		if dirErr != nil {
			return
		}
		models, ok, err := readPiModelsJSON(dir)
		if err != nil {
			errs = append(errs, err)
			return
		}
		if ok {
			cat.Models = models
			cat.Source = SourcePiModels
		}
	}

	path, err := h.Resolve("pi", "")
	if err != nil {
		errs = append(errs, err)
		fallback()
		return cat, errors.Join(errs...)
	}
	cat.Executable = path
	if v, err := h.Version(ctx, path); err != nil {
		errs = append(errs, err)
	} else {
		cat.Version = v.Version
	}

	listCtx, cancel := context.WithTimeout(ctx, piListTimeout)
	out, listErr := h.Run(listCtx, path, "--list-models")
	cancel()
	if listErr == nil {
		if models, err := parsePiList(out); err == nil {
			cat.Models = models
			cat.Source = SourcePiList
			cat.Complete = true
			return cat, errors.Join(errs...)
		} else {
			listErr = err
		}
	}
	errs = append(errs, listErr)
	fallback()
	return cat, errors.Join(errs...)
}

func splitColumns(line string) []string {
	var fields []string
	i := 0
	for i < len(line) {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i >= len(line) {
			break
		}
		start := i
		for i < len(line) {
			if line[i] == ' ' || line[i] == '\t' {
				j := i
				for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
					j++
				}
				if j-i >= 2 {
					break
				}
				i = j
				continue
			}
			i++
		}
		fields = append(fields, line[start:i])
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
	}
	return fields
}

var piListHeader = []string{"provider", "model", "context", "max-out", "thinking", "images"}

// parsePiList 解析本机 Pi（1.10.0）的 --list-models 表格：第一行为六列表头，
// 列间以两个以上空白分隔，第一列为提供方、第二列为模型 ID；完整 ID 为
// provider/model，按出现顺序稳定去重。合法的空清单文案返回空列表。
func parsePiList(raw []byte) ([]string, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: Pi 清单为空", ErrBadFormat)
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return nil, fmt.Errorf("%w: Pi 清单为空", ErrBadFormat)
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	first := strings.TrimSpace(lines[0])
	// Pi 1.10.0 在没有任何可用模型时打印登录提示；这是合法的空清单。
	if strings.HasPrefix(first, "No models available.") {
		return []string{}, nil
	}
	header := splitColumns(first)
	if len(header) != len(piListHeader) {
		return nil, fmt.Errorf("%w: Pi 清单表头不符", ErrBadFormat)
	}
	for i, want := range piListHeader {
		if header[i] != want {
			return nil, fmt.Errorf("%w: Pi 清单表头不符", ErrBadFormat)
		}
	}
	models := []string{}
	seen := map[string]bool{}
	for _, rawLine := range lines[1:] {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		cols := splitColumns(line)
		if len(cols) != len(piListHeader) || cols[0] == "" || cols[1] == "" {
			return nil, fmt.Errorf("%w: Pi 清单行格式异常", ErrBadFormat)
		}
		full := cols[0] + "/" + cols[1]
		if !seen[full] {
			seen[full] = true
			models = append(models, full)
		}
	}
	return models, nil
}

// --- Claude Code ---

type claudeSettings struct {
	Model           string   `json:"model"`
	AvailableModels []string `json:"availableModels"`
	Env             struct {
		AnthropicModel string `json:"ANTHROPIC_MODEL"`
		OpusModel      string `json:"ANTHROPIC_DEFAULT_OPUS_MODEL"`
		SonnetModel    string `json:"ANTHROPIC_DEFAULT_SONNET_MODEL"`
		HaikuModel     string `json:"ANTHROPIC_DEFAULT_HAIKU_MODEL"`
	} `json:"env"`
}

// parseClaudeSettings 只读取允许的模型字段：默认模型按进程环境
// ANTHROPIC_MODEL、设置 env.ANTHROPIC_MODEL、设置 model 取首个明确值；
// availableModels 是显式候选限制，ANTHROPIC_DEFAULT_{OPUS,SONNET,HAIKU}_MODEL
// 提供可确认的别名映射。未公开默认值时返回空串，不猜测第一项。
func parseClaudeSettings(raw []byte, processModel string) (models []string, defaultModel string, err error) {
	var settings claudeSettings
	if err := json.Unmarshal(raw, &settings); err != nil {
		return []string{}, strings.TrimSpace(processModel),
			fmt.Errorf("%w: Claude settings.json 无效", ErrBadFormat)
	}
	defaultModel = strings.TrimSpace(processModel)
	if defaultModel == "" {
		defaultModel = strings.TrimSpace(settings.Env.AnthropicModel)
	}
	if defaultModel == "" {
		defaultModel = strings.TrimSpace(settings.Model)
	}
	mappings := []struct {
		alias string
		id    string
	}{
		{"sonnet", strings.TrimSpace(settings.Env.SonnetModel)},
		{"opus", strings.TrimSpace(settings.Env.OpusModel)},
		{"haiku", strings.TrimSpace(settings.Env.HaikuModel)},
	}
	mapped := make(map[string]string, len(mappings))
	for _, m := range mappings {
		if m.id != "" {
			mapped[m.alias] = m.id
		}
	}
	available := make([]string, 0, len(settings.AvailableModels))
	for _, entry := range settings.AvailableModels {
		if entry = strings.TrimSpace(entry); entry != "" {
			available = append(available, entry)
		}
	}
	models = []string{}
	seen := map[string]bool{}
	add := func(value string) {
		if value != "" && !seen[value] {
			seen[value] = true
			models = append(models, value)
		}
	}
	if len(available) > 0 {
		// 显式限制优先：只保留列出项，以及列出别名可确定的映射目标。
		for _, entry := range available {
			add(entry)
			if id, ok := mapped[entry]; ok {
				add(id)
			}
		}
	} else {
		add(defaultModel)
		for _, m := range mappings {
			if m.id == "" {
				continue
			}
			add(m.alias)
			add(m.id)
		}
	}
	return models, defaultModel, nil
}

func (h Host) discoverClaude(ctx context.Context) (Catalog, error) {
	cat := Catalog{
		Kind:        "claude",
		Models:      []string{},
		Source:      SourceClaudeSettings,
		Complete:    false,
		RefreshedAt: time.Now().Unix(),
	}
	var errs []error
	processModel := strings.TrimSpace(h.getenv("ANTHROPIC_MODEL"))

	path, err := h.Resolve("claude", "")
	if err != nil {
		errs = append(errs, err)
	} else {
		cat.Executable = path
		if v, err := h.Version(ctx, path); err != nil {
			errs = append(errs, err)
		} else {
			cat.Version = v.Version
		}
	}

	dir, dirErr := h.runtimeConfigDir("CLAUDE_CONFIG_DIR", ".claude")
	if dirErr != nil {
		errs = append(errs, dirErr)
		if processModel != "" {
			cat.DefaultModel = processModel
			cat.Models = []string{processModel}
		}
		return cat, errors.Join(errs...)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("读取 Claude 配置失败: %w", err))
		}
		if processModel != "" {
			cat.DefaultModel = processModel
			cat.Models = []string{processModel}
		}
		return cat, errors.Join(errs...)
	}
	models, defaultModel, parseErr := parseClaudeSettings(raw, processModel)
	cat.Models = models
	cat.DefaultModel = defaultModel
	if parseErr != nil {
		errs = append(errs, parseErr)
	}
	return cat, errors.Join(errs...)
}
