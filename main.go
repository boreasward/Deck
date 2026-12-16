// Deck：macOS 原生工作台窗口，提供 Today、设置与 Agents 三个入口。
//
//	go run .        开发运行
//	go tool mygo build -skip-dmg    打包（跳过磁盘映像）
package main

import (
	"log"

	"deck/internal/settings"
	"deck/internal/view"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	cfg := settings.LoadOrDefault()

	mygo.App.WhenReady(func() {
		shell := view.NewShell(cfg)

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
