package view

import (
	"fmt"

	"deck/internal/workspace"
	"github.com/egoist/mygo/ui"
)

// migrationUI 渲染迁移提示卡与未决批次横幅，插入在 Today 列表上方。
func migrationUI(s *Shell) {
	m := s.today
	if m == nil {
		return
	}
	ui.Dynamic(func() {
		m.generation.Get()
		if s.session == nil {
			return
		}
		// 未决批次优先：涉及日期禁止写入，显示备份位置与恢复入口。
		pending, err := s.session.PendingBatches()
		if err != nil {
			ui.Text("迁移状态读取失败：" + err.Error())
			return
		}
		if len(pending) > 0 {
			for _, rec := range pending {
				ui.Row().Style(Gap(8)).Children(func() {
					ui.Text(fmt.Sprintf("未决迁移批次 %s（%s → %s），涉及日期禁止写入，备份在 .tmp-backup/%s",
						rec.Manifest.ID, rec.Manifest.Yesterday, rec.Manifest.Today, rec.Manifest.ID))
					ui.Button("恢复迁移").OnClick(func() {
						if err := s.session.ResumeBatch(rec.Manifest.ID); err != nil {
							m.message.Set(err.Error())
						}
						s.loadToday(false)
						m.redraw()
					})
				})
			}
			return
		}
		// 迁移提示卡：昨天有未完成任务时显示。
		card, err := s.session.MigrationPreview()
		if err != nil {
			return
		}
		if !card.HasTasks {
			return
		}
		ui.Column().Style(Gap(4)).Children(func() {
			ui.Text("昨日迁移：昨天有未完成任务")
			for _, task := range card.Tasks {
				ui.Text("· " + task)
			}
			ui.Row().Style(Gap(8)).Children(func() {
				ui.Button("忽略迁移").OnClick(func() {
					if err := s.session.IgnoreMigration(); err != nil {
						m.message.Set(err.Error())
					}
					m.redraw()
				})
				ui.Button("迁移到今天").OnClick(func() {
					if err := s.session.ConfirmMigration(); err != nil {
						m.message.Set(err.Error())
					}
					s.loadToday(false)
					m.redraw()
				})
			})
		})
	})
}

// 确认 workspace 包类型在视图层的引用关系。
var _ = workspace.NewSession
