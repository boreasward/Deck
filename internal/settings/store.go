// Package settings 持久化 Deck 的本机设置：三条路径、运行时配置与全局默认项。
//
// 文件位于 os.UserConfigDir()/Deck/settings.json。Store.Update 在副本上修改，
// 校验全量后同目录临时写、同步、替换，成功后发布；单项失败保留其余项和上次
// 有效值。
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

// Config 是 settings.json 的内容。
type Config struct {
	Version  int       `json:"version"`
	HCPath   string    `json:"hcPath"`
	Vault    string    `json:"vaultPath"`
	SQLite   string    `json:"sqlitePath"`
	Default  string    `json:"defaultID"`
	Runtimes []Runtime `json:"runtimes"`
}

// Runtime 描述一套 CLI 配置。
type Runtime struct {
	ID           string   `json:"id"`
	Executable   string   `json:"executable"`
	Models       []string `json:"models,omitempty"`
	DefaultModel string   `json:"defaultModel,omitempty"`
	Args         []string `json:"args,omitempty"`
	Enabled      bool     `json:"enabled"`
}

// currentVersion 是当前设置文件版本。
const currentVersion = 1

// idPattern 校验运行时标识：1 至 16 位，小写字母开头，后续允许小写字母、
// 数字、下划线或连字符。
var idPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,15}$`)

// Store 管理一个设置目录的读写。
type Store struct {
	dir  string
	path string
	cur  Config
}

// Open 读取 dir 下的 settings.json；文件缺失时返回空配置，损坏时也返回
// 空配置并保留原因到错误（首次使用不因损坏文件失败，写回会覆盖）。
func Open(dir string) (*Store, error) {
	s := &Store{
		dir:  dir,
		path: filepath.Join(dir, "settings.json"),
		cur:  Config{Version: currentVersion},
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("settings: 读取 %s: %w", s.path, err)
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("settings: 解析 %s: %w", s.path, err)
	}
	if c.Version == 0 {
		c.Version = currentVersion
	}
	if err := validate(&c); err != nil {
		return nil, fmt.Errorf("settings: %s 内容无效: %w", s.path, err)
	}
	s.cur = c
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
	s.cur = next
	return nil
}

// Replace 用整份配置替换当前值，等价于 Update 中直接覆盖。
func (s *Store) Replace(c Config) error {
	return s.Update(func(p *Config) error { *p = clone(c); return nil })
}

// write 原子保存：同目录独占临时文件、同步、替换。目录不存在时先创建
// （全新 Mac 首启时配置目录缺失，首次保存须自建）。
func (s *Store) write(c Config) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("settings: 编码: %w", err)
	}
	data = append(data, '\n')
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return fmt.Errorf("settings: 建配置目录: %w", err)
	}
	tmp, err := os.CreateTemp(s.dir, "settings.json.tmp*")
	if err != nil {
		return fmt.Errorf("settings: 建临时文件: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("settings: 写临时文件: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("settings: 同步临时文件: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("settings: 关闭临时文件: %w", err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("settings: 替换设置文件: %w", err)
	}
	if d, err := os.Open(s.dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

// validate 校验全量配置：标识唯一合法、程序为绝对路径、模型与默认项一致。
func validate(c *Config) error {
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
	}
	if c.Default != "" {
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
	return out
}

// LoadOrDefault 从用户配置目录读取设置；缺失或损坏时返回空配置。
func LoadOrDefault() Config {
	dir, err := os.UserConfigDir()
	if err != nil {
		return Config{Version: currentVersion}
	}
	s, err := Open(filepath.Join(dir, "Deck"))
	if err != nil {
		return Config{Version: currentVersion}
	}
	return s.Get()
}

// DefaultDir 返回用户配置目录下的 Deck 目录；无法定位时返回空串。
func DefaultDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "Deck")
}

// Save 把配置写回用户配置目录。
func Save(c Config) error {
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	root := filepath.Join(dir, "Deck")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	s, err := Open(root)
	if err != nil {
		// 损坏的旧文件：以新配置覆盖。
		s = &Store{dir: root, path: filepath.Join(root, "settings.json"), cur: Config{Version: currentVersion}}
	}
	return s.Replace(c)
}

// writeFile 测试辅助：直接写文件。
func writeFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0o644)
}
