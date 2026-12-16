// Package settings 持久化 Deck 的本机设置。
package settings

// Config 是 settings.json 的内容。T2 实现完整读写。
type Config struct {
	Version  int
	HCPath   string
	Vault    string
	SQLite   string
	Default  string
	Runtimes []Runtime
}

// LoadOrDefault 从用户配置目录读取设置；缺失或损坏时返回空配置。
// T2 实现完整的原子读写。
func LoadOrDefault() Config { return Config{Version: 1} }

// Runtime 描述一套 CLI 配置。T2 实现校验。
type Runtime struct {
	ID           string
	Executable   string
	Models       []string
	DefaultModel string
	Args         []string
	Enabled      bool
}
