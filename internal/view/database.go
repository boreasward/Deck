package view

import (
	"fmt"

	"deck/internal/probe"
	"deck/internal/settings"
)

// CheckAndSaveSQLite 检查数据库路径并在可用时保存到设置。
//
// create 为 true 时允许在可写目录独占创建不存在的新文件；为 false 时只
// 复查已有文件。任何检查失败都不改变已保存的路径，也不触碰目标文件。
func (s *Shell) CheckAndSaveSQLite(path string, create bool) error {
	if err := probe.CheckSQLite(s.ctx, path, create); err != nil {
		return err
	}
	if err := s.updateConfig(func(c *settings.Config) error {
		c.SQLite = path
		return nil
	}); err != nil {
		return fmt.Errorf("保存数据库路径: %w", err)
	}
	// 设置页展示“可用”。
	s.sqliteStatus.Set("可用：" + path)
	return nil
}

// SQLiteStatus 返回数据库状态文案（测试用）。
func (s *Shell) SQLiteStatus() string { return s.sqliteStatus.Get() }
