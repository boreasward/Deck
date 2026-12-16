// Deck：macOS 原生工作台窗口，提供 Today、设置与 Agents 三个入口。
//
//	go run .        开发运行
//	go tool mygo build -skip-dmg    打包（跳过磁盘映像）
package main

import (
	"log"

	"deck/internal/settings"
	"deck/internal/view"
	"deck/internal/workspace"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	// 设置存储：缺失或损坏时返回空配置，应用仍可启动。
	cfgDir := settings.DefaultDir()
	store, err := settings.Open(cfgDir)
	if err != nil {
		log.Printf("读取设置失败，使用空配置：%v", err)
		store, _ = settings.Open("")
		cfgDir = ""
	}

	mygo.App.WhenReady(func() {
		shell := view.NewShell(store.Get())
		// 设置回写与 Today 会话：会话按已保存的库路径预切换。
		shell.AttachStore(store)
		session := workspace.NewSession()
		shell.AttachSession(session)

		win := mygo.NewWindow(mygo.WindowOptions{
			Title:   "Deck",
			Width:   960,
			Height:  640,
			Content: ui.View(shell.Body),
		})

		// 退出时只取消 Deck 自己的后台工作（轮询、定时器），
		// 不触碰外部进程或 Herdr 会话。
		mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
			shell.Close()
		})
		win.OnClosed(func() {
			shell.Close()
		})
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
