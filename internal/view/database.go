package view

import (
	"deck/internal/probe"
	"deck/internal/settings"
)

// CheckAndSaveSQLite 检查数据库路径并在可用时保存到设置。
//
// create 为 true 时允许在可写目录独占创建不存在的新文件；为 false 时只
// 复查已有文件。检查失败不改变已保存的路径，也不触碰目标文件；检查可用
// 但保存失败时仍显示可用并附加保存原因（AC-34：可用性与保存相互独立）。
func (s *Shell) CheckAndSaveSQLite(path string, create bool) error {
	if err := probe.CheckSQLite(s.ctx, path, create); err != nil {
		return err
	}
	status := "可用：" + path
	if err := s.updateConfig(func(c *settings.Config) error {
		c.SQLite = path
		return nil
	}); err != nil {
		status += "；未能保存：" + err.Error()
	}
	// 设置页展示“可用”。
	s.sqliteStatus.Set(status)
	return nil
}

// SQLiteStatus 返回数据库状态文案（测试用）。
func (s *Shell) SQLiteStatus() string { return s.sqliteStatus.Get() }
