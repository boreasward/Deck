package view

import (
	"fmt"
	"path/filepath"

	"deck/internal/settings"
	"deck/internal/workspace"
)

// ApplyVault 校验输入的笔记库路径，通过后切换 Session 并保存到设置；
// 失败显示具体原因，不改变已保存的库。
func (s *Shell) ApplyVault(path string) {
	if path == "" {
		s.vaultStatus.Set("校验失败：路径为空")
		return
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		s.vaultStatus.Set(fmt.Sprintf("校验失败：%v", err))
		return
	}
	if s.session == nil {
		s.vaultStatus.Set("校验失败：会话未就绪")
		return
	}
	if err := s.session.Switch(abs); err != nil {
		s.vaultStatus.Set("校验失败：" + err.Error())
		return
	}
	status := "校验通过：" + abs
	if err := s.updateConfig(func(c *settings.Config) error {
		c.Vault = abs
		return nil
	}); err != nil {
		// 校验与切换已生效，保存失败时如实附加原因，不吞掉校验结果。
		status += "；未能保存：" + err.Error()
	}
	s.vaultStatus.Set(status)
}

// SetAuthorized 接通或撤销当前库的 Deck 写入授权，并同步授权开关的
// 显示，使开关与按钮两个入口状态一致。
func (s *Shell) SetAuthorized(on bool) {
	if s.session == nil {
		return
	}
	if on {
		s.session.Authorize()
	} else {
		s.session.Revoke()
	}
	s.authorized.Set(on)
}

// VaultStatus 返回笔记库校验状态文案（测试用）。
func (s *Shell) VaultStatus() string { return s.vaultStatus.Get() }

// Session 返回外壳绑定的 Today 会话（面板装配用）。
func (s *Shell) Session() *workspace.Session { return s.session }
