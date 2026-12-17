// Package settings 持久化 Deck 的本机设置：笔记库与 hc 路径、手工 CLI、
// 内置 CLI 启停与模型覆盖项、全局默认项。
//
// 新配置位于 ~/.desk/settings.json（版本 2）。旧版位于
// os.UserConfigDir()/Deck/settings.json（版本 0/1），首次通过 Bootstrap 只读导入。
// Store.Update 在副本上修改，校验全量后同目录临时写、同步、替换，成功后发布；
// 单项失败保留其余项和上次有效值。
package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

// Config 是 settings.json 的内容。
type Config struct {
	Version  int                      `json:"version"`
	HCPath   string                   `json:"hcPath"`
	Vault    string                   `json:"vaultPath"`
	SQLite   string                   `json:"sqlitePath,omitempty"`
	Default  string                   `json:"defaultID"`
	Runtimes []Runtime                `json:"runtimes"`
	Builtin  map[string]BuiltinChoice `json:"builtin,omitempty"`
}

// BuiltinChoice 是内置 CLI（pi、claude）的用户选择：停用与模型覆盖。
// 零值表示跟随 CLI，不保存探测到的默认模型。
type BuiltinChoice struct {
	Disabled bool   `json:"disabled,omitempty"`
	Override string `json:"override,omitempty"`
}

// Runtime 描述一套手工 CLI 配置。关联到内置程序的条目使用 Kind 与 Override；
// 其余手工项沿用 Models、DefaultModel。
type Runtime struct {
	ID           string   `json:"id"`
	Executable   string   `json:"executable"`
	Kind         string   `json:"kind,omitempty"`
	Override     string   `json:"override,omitempty"`
	Models       []string `json:"models,omitempty"`
	DefaultModel string   `json:"defaultModel,omitempty"`
	Args         []string `json:"args,omitempty"`
	Enabled      bool     `json:"enabled"`
}

// 设置文件版本：0 按旧版（等同 v1）兼容，1 为旧版格式，2 为当前格式。
const (
	legacyVersion  = 1
	currentVersion = 2
)

// idPattern 校验运行时标识：1 至 16 位，小写字母开头，后续允许小写字母、
// 数字、下划线或连字符。
var idPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,15}$`)

// Store 管理一个设置目录的读写。
type Store struct {
	dir  string
	path string
	cur  Config
}

// Open 读取 dir 下的 settings.json；文件缺失时返回空配置，损坏时返回错误且
// 不修改原文件。保留旧版（v1）配置的读写能力，供既有配置与测试使用。
func Open(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("settings: 配置目录为空")
	}
	s := &Store{
		dir:  dir,
		path: filepath.Join(dir, "settings.json"),
		cur:  Config{Version: currentVersion},
	}
	c, exists, err := readConfigFile(s.path)
	if err != nil {
		return nil, err
	}
	if exists {
		s.cur = c
	}
	return s, nil
}

// Get 返回当前配置的副本。
func (s *Store) Get() Config { return clone(s.cur) }

// Update 在副本上调用 change，校验全量后原子保存并发布。
func (s *Store) Update(change func(*Config) error) error {
	next := clone(s.cur)
	if err := change(&next); err != nil {
		return err
	}
	if next.Version == 0 {
		next.Version = currentVersion
	}
	if err := validate(&next); err != nil {
		return fmt.Errorf("settings: 更新被拒绝: %w", err)
	}
	if err := s.write(next); err != nil {
		return err
	}
	s.cur = clone(next)
	return nil
}

// Replace 用整份配置替换当前值，等价于 Update 中直接覆盖。
func (s *Store) Replace(c Config) error {
	return s.Update(func(p *Config) error { *p = clone(c); return nil })
}

// write 原子保存：同目录独占临时文件、同步、替换。目录不存在时先以 0700 创建
// （全新 Mac 首启时配置目录缺失，首次保存须自建）。
func (s *Store) write(c Config) error {
	data, err := encodeConfig(c)
	if err != nil {
		return err
	}
	if err := ensureDir(s.dir); err != nil {
		return err
	}
	return writeAtomic(s.dir, s.path, data)
}

// validate 校验全量配置：标识唯一合法、程序为绝对路径、模型与默认项一致，
// 以及 v2 的内置选择与关联项规则。
func validate(c *Config) error {
	if c.Version < legacyVersion || c.Version > currentVersion {
		return fmt.Errorf("设置版本 %d 不受支持（支持 %d-%d）", c.Version, legacyVersion, currentVersion)
	}
	if c.Version >= 2 && c.SQLite != "" {
		return fmt.Errorf("版本 %d 的配置不支持 sqlitePath", c.Version)
	}
	for k := range c.Builtin {
		if k != kindPi && k != kindClaude {
			return fmt.Errorf("内置项 %q 不在支持范围（%s、%s）", k, kindPi, kindClaude)
		}
	}
	seen := map[string]bool{}
	for i := range c.Runtimes {
		r := &c.Runtimes[i]
		if !idPattern.MatchString(r.ID) {
			return fmt.Errorf("运行时 %d 标识 %q 不合法（1-16 位，小写字母开头，可用小写字母、数字、下划线、连字符）", i+1, r.ID)
		}
		if seen[r.ID] {
			return fmt.Errorf("运行时标识 %q 重复", r.ID)
		}
		seen[r.ID] = true
		if !filepath.IsAbs(r.Executable) {
			return fmt.Errorf("运行时 %q 的程序必须是绝对路径，得到 %q", r.ID, r.Executable)
		}
		switch r.Kind {
		case "":
			if r.Override != "" {
				return fmt.Errorf("运行时 %q 未关联内置程序，不能设置覆盖模型", r.ID)
			}
			if len(r.Models) == 0 {
				if r.DefaultModel != "" {
					return fmt.Errorf("运行时 %q 没有模型列表，默认模型须为空", r.ID)
				}
			} else {
				found := false
				for _, m := range r.Models {
					if m == r.DefaultModel {
						found = true
						break
					}
				}
				if !found {
					return fmt.Errorf("运行时 %q 的默认模型 %q 不在候选列表", r.ID, r.DefaultModel)
				}
			}
		case kindPi, kindClaude:
			if len(r.Models) != 0 || r.DefaultModel != "" {
				return fmt.Errorf("运行时 %q 已关联内置程序 %s，模型覆盖请使用 override", r.ID, r.Kind)
			}
		default:
			return fmt.Errorf("运行时 %q 的内置类型 %q 无效", r.ID, r.Kind)
		}
	}
	if c.Default != "" {
		if kind, ok := parseBuiltinKey(c.Default); ok {
			// 内置项默认启用；仅当显式停用时清空引用。
			if choice, exists := c.Builtin[kind]; exists && choice.Disabled {
				c.Default = ""
			}
		} else {
			found := false
			enabled := false
			for _, r := range c.Runtimes {
				if r.ID == c.Default {
					found = true
					enabled = r.Enabled
					break
				}
			}
			if !found {
				// 删除默认项后引用清空，不拒绝。
				c.Default = ""
			} else if !enabled {
				// 停用默认项后引用清空，重新启用后由用户选择。
				c.Default = ""
			}
		}
	}
	// 零值内置选择表示跟随 CLI，不写入配置。
	for k, choice := range c.Builtin {
		if !choice.Disabled && choice.Override == "" {
			delete(c.Builtin, k)
		}
	}
	if len(c.Builtin) == 0 {
		c.Builtin = nil
	}
	return nil
}

// clone 深拷贝配置。
func clone(c Config) Config {
	out := c
	if c.Runtimes != nil {
		out.Runtimes = make([]Runtime, len(c.Runtimes))
		for i, r := range c.Runtimes {
			rc := r
			if r.Models != nil {
				rc.Models = append([]string(nil), r.Models...)
			}
			if r.Args != nil {
				rc.Args = append([]string(nil), r.Args...)
			}
			out.Runtimes[i] = rc
		}
	}
	if c.Builtin != nil {
		out.Builtin = make(map[string]BuiltinChoice, len(c.Builtin))
		for k, v := range c.Builtin {
			out.Builtin[k] = v
		}
	}
	return out
}

// encodeConfig 编码为带缩进的 JSON 文件内容。
func encodeConfig(c Config) ([]byte, error) {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("settings: 编码: %w", err)
	}
	return append(data, '\n'), nil
}

// deskDir 返回 os.UserHomeDir() 下的 .desk 目录；主目录不可用时返回错误。
func deskDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("settings: 无法定位用户主目录: %w", err)
	}
	if home == "" || !filepath.IsAbs(home) {
		return "", fmt.Errorf("settings: 用户主目录无效: %q", home)
	}
	return filepath.Join(home, ".desk"), nil
}

// LoadOrDefault 从 ~/.desk 读取设置；缺失、损坏或主目录不可用时返回空配置。
func LoadOrDefault() Config {
	dir, err := deskDir()
	if err != nil {
		return Config{Version: currentVersion}
	}
	s, err := Open(dir)
	if err != nil {
		return Config{Version: currentVersion}
	}
	return s.Get()
}

// DefaultDir 返回 ~/.desk；无法定位主目录时返回空串。
func DefaultDir() string {
	dir, err := deskDir()
	if err != nil {
		return ""
	}
	return dir
}

// LegacyDir 返回旧版配置目录 os.UserConfigDir()/Deck；无法定位时返回空串。
func LegacyDir() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "Deck")
}

// Save 把配置写回 ~/.desk。已有文件损坏或版本过新时返回错误，不覆盖原文件。
func Save(c Config) error {
	dir, err := deskDir()
	if err != nil {
		return err
	}
	s, err := Open(dir)
	if err != nil {
		return err
	}
	return s.Replace(c)
}

// readConfigFile 读取并校验设置文件。文件确实不存在时返回 exists=false；
// 读取、解析、版本或内容校验失败时返回错误且不修改文件。
func readConfigFile(path string) (Config, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, false, nil
	}
	if err != nil {
		return Config{}, false, fmt.Errorf("settings: 读取 %s: %w", path, err)
	}
	c, err := parseConfig(data, path)
	if err != nil {
		return Config{}, false, err
	}
	return c, true, nil
}

// knownConfigKeys 是 Config 接受的顶层 JSON 键，用于拒绝空对象或只有
// 未知键的旧版配置。
var knownConfigKeys = map[string]bool{
	"version":    true,
	"hcPath":     true,
	"vaultPath":  true,
	"sqlitePath": true,
	"defaultID":  true,
	"runtimes":   true,
	"builtin":    true,
}

// parseConfig 解析并校验配置内容。仅接受 JSON 对象，拒绝未知字段与尾随内容；
// 版本 0 只有包含至少一个已知字段时才按旧版兼容。
func parseConfig(data []byte, path string) (Config, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return Config{}, fmt.Errorf("settings: 解析 %s: 配置必须是 JSON 对象", path)
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var c Config
	if err := dec.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("settings: 解析 %s: %w", path, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return Config{}, fmt.Errorf("settings: 解析 %s: JSON 对象后存在多余内容", path)
	}
	// encoding/json accepts null for scalars without changing their zero value.
	// Reject those values before attempting the legacy version upgrade.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return Config{}, fmt.Errorf("settings: 解析 %s: %w", path, err)
	}
	for key, value := range raw {
		if key != "runtimes" && key != "builtin" && string(value) == "null" {
			return Config{}, fmt.Errorf("settings: 解析 %s: %s 不能为 null", path, key)
		}
	}
	if c.Version == 0 {
		known := false
		for k := range raw {
			if knownConfigKeys[k] {
				known = true
				break
			}
		}
		if !known {
			return Config{}, fmt.Errorf("settings: 解析 %s: 空配置或只有未知字段", path)
		}
		c.Version = legacyVersion
	}
	if err := validate(&c); err != nil {
		return Config{}, fmt.Errorf("settings: %s 内容无效: %w", path, err)
	}
	return clone(c), nil
}

// writeFile 测试辅助：直接写文件。
func writeFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0o644)
}
