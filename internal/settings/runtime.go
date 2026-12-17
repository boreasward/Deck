package settings

import (
	"path/filepath"
	"strings"
)

// 内置 CLI 类型，与 Builtin 键及 Runtime.Kind 保持一致。
const (
	kindPi     = "pi"
	kindClaude = "claude"
)

// builtinKinds 固定内置类型顺序，用于确定性的关联匹配。
var builtinKinds = [...]string{kindPi, kindClaude}

// BuiltinKey 返回内置项在展示与 defaultID 中使用的稳定键，
// 如 builtin:pi、builtin:claude；手工运行时标识不含冒号，不会冲突。
func BuiltinKey(kind string) string { return "builtin:" + kind }

// parseBuiltinKey 解析内置稳定键；非内置键返回 false。
func parseBuiltinKey(key string) (string, bool) {
	kind, ok := strings.CutPrefix(key, "builtin:")
	if !ok || (kind != kindPi && kind != kindClaude) {
		return "", false
	}
	return kind, true
}

// Associate 按 kind 到程序路径的映射关联手工运行时条目，返回配置是否有变更。
//
// 仅处理尚未关联（Kind 为空）的手工项：程序路径相同（含软链指向同一目标）时
// 记录 Kind，并把旧默认模型一次性迁移为 Override（已有 Override 保留），
// 同时清除已迁移的旧模型字段；保留原 ID、启停与参数。多个手工项共享同一程序
// 时各自关联；仅 ID 同名而路径不同的条目不合并。已关联条目跳过，因此重复调用
// 不会再次迁移或覆盖已有选择。
func (c *Config) Associate(paths map[string]string) bool {
	if c == nil || len(paths) == 0 {
		return false
	}
	changed := false
	for i := range c.Runtimes {
		r := &c.Runtimes[i]
		if r.Kind != "" {
			continue
		}
		kind := ""
		for _, k := range builtinKinds {
			p := paths[k]
			if p != "" && sameProgramPath(r.Executable, p) {
				kind = k
				break
			}
		}
		if kind == "" {
			continue
		}
		r.Kind = kind
		if r.Override == "" && r.DefaultModel != "" {
			r.Override = r.DefaultModel
		}
		r.Models = nil
		r.DefaultModel = ""
		changed = true
	}
	return changed
}

// sameProgramPath 判断两个程序路径是否指向同一位置；路径存在时同时比较
// 解析软链后的真实目标，使稳定入口与其目标可相互关联。
func sameProgramPath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if ca == cb {
		return true
	}
	ra, errA := filepath.EvalSymlinks(ca)
	rb, errB := filepath.EvalSymlinks(cb)
	if errA == nil && errB == nil {
		return filepath.Clean(ra) == filepath.Clean(rb)
	}
	return false
}
