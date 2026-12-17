package settings

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Bootstrap 打开或初始化 Deck 的新版设置目录（dir，通常为 ~/.desk）。
//
// 新文件存在且有效时直接读取；存在但损坏、版本过新或无法读取时返回错误并
// 保留原文件，不回退旧配置。仅当新文件确实不存在时，才从 legacyDir 的旧版
// settings.json 只读导入（笔记库、hc、手工运行时、参数、启停与全局默认项；
// 旧 sqlitePath 只留在旧文件），写成版本 2 的新文件；旧文件始终保持原样。
// 两处均无配置时写入空的有效版本。首次创建使用排他发布，并发启动时只保留
// 一份完整文件，未创建成功的一方重新核对并读取现有文件。
func Bootstrap(dir, legacyDir string) (*Store, error) {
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
		// 新版目录遇到有效旧版设置：仅在新目录内原子转为 v2，不触碰旧目录；
		// 写盘失败时原文件保持不变。
		if c.Version < currentVersion {
			upgraded := upgradeToV2(c)
			if err := validate(&upgraded); err != nil {
				return nil, fmt.Errorf("settings: 升级 %s 内容无效: %w", s.path, err)
			}
			data, err := encodeConfig(upgraded)
			if err != nil {
				return nil, err
			}
			if err := writeAtomic(dir, s.path, data); err != nil {
				return nil, err
			}
			c = upgraded
		}
		s.cur = c
		return s, nil
	}

	var next Config
	imported := false
	if legacyDir != "" {
		legacyPath := filepath.Join(legacyDir, "settings.json")
		lc, lexists, lerr := readConfigFile(legacyPath)
		if lerr != nil {
			return nil, lerr
		}
		if lexists {
			next = upgradeToV2(lc)
			imported = true
		}
	}
	if !imported {
		next = Config{Version: currentVersion}
	}
	if err := validate(&next); err != nil {
		return nil, fmt.Errorf("settings: 导入旧配置无效: %w", err)
	}

	data, err := encodeConfig(next)
	if err != nil {
		return nil, err
	}
	if err := ensureDir(dir); err != nil {
		return nil, err
	}
	created, err := publishExclusive(dir, s.path, data)
	if err != nil {
		return nil, err
	}
	if !created {
		// 并发首次启动中另一方已创建：重新核对并读取现有文件。
		wc, wexists, werr := readConfigFile(s.path)
		if werr != nil {
			return nil, werr
		}
		if !wexists {
			return nil, fmt.Errorf("settings: 并发创建后无法读取 %s", s.path)
		}
		s.cur = wc
		return s, nil
	}
	s.cur = clone(next)
	return s, nil
}

// upgradeToV2 把旧版配置转换为当前版本配置：保留笔记库、hc、运行时、
// 参数、启停、全局默认项与内置选择；旧 sqlitePath 只留在旧文件，不写入新配置。
func upgradeToV2(c Config) Config {
	out := clone(c)
	out.Version = currentVersion
	out.SQLite = ""
	return out
}

// ensureDir 创建设置目录，新建目录权限为 0700。
func ensureDir(dir string) error {
	if dir == "" {
		return errors.New("settings: 配置目录为空")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("settings: 建配置目录 %s: %w", dir, err)
	}
	return nil
}

// writeTemp 在 dir 下写入并同步一份权限 0600 的临时文件，返回其路径。
func writeTemp(dir string, data []byte) (string, error) {
	tmp, err := os.CreateTemp(dir, "settings.json.tmp*")
	if err != nil {
		return "", fmt.Errorf("settings: 建临时文件: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return "", fmt.Errorf("settings: 设置临时文件权限: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", fmt.Errorf("settings: 写临时文件: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return "", fmt.Errorf("settings: 同步临时文件: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("settings: 关闭临时文件: %w", err)
	}
	cleanup = false
	return tmpName, nil
}

// syncDir 同步目录项变化。
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

// writeAtomic 同目录临时写、同步后原子替换目标文件。
func writeAtomic(dir, path string, data []byte) error {
	tmpName, err := writeTemp(dir, data)
	if err != nil {
		return err
	}
	defer os.Remove(tmpName)
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("settings: 替换设置文件 %s: %w", path, err)
	}
	syncDir(dir)
	return nil
}

// publishExclusive 仅当目标不存在时排他发布完整文件，返回是否由本次创建。
// 目标已存在时通过硬链接的 EEXIST 判定，不覆盖已有内容。
func publishExclusive(dir, path string, data []byte) (bool, error) {
	tmpName, err := writeTemp(dir, data)
	if err != nil {
		return false, err
	}
	defer os.Remove(tmpName)
	if err := os.Link(tmpName, path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return false, nil
		}
		return false, fmt.Errorf("settings: 发布设置文件 %s: %w", path, err)
	}
	syncDir(dir)
	return true, nil
}
