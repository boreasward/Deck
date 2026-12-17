// Deck：macOS WebView 工作台窗口，提供 Today、设置与 Agents 三个入口。
//
//	go run .        开发运行
//	go tool mygo build -skip-dmg    打包（跳过磁盘映像）
package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"

	"deck/internal/settings"
	"deck/internal/view"
	"deck/internal/workspace"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

var SettingsChanged = mygo.NewEvent[string]("settings-changed")

var MigrationProgress = mygo.NewEvent[string]("migration-progress")

func webWindow() mygo.WindowOptions {
	return mygo.WindowOptions{Title: "Deck", Width: 1200, Height: 800, MinWidth: 960, MinHeight: 600, URL: "/", BackgroundColor: "light-dark(#fffefa, #1c1e23)"}
}

func main() {
	// Plain go run uses the same production frontend as mygo build. Packaged
	// apps only serve the immutable assets embedded by MyGo.
	if mygo.IsDev() {
		_, file, _, ok := runtime.Caller(0)
		if ok && filepath.IsAbs(file) {
			mygo.SetFrontend(os.DirFS(filepath.Join(filepath.Dir(file), "frontend", "production")))
		}
	}
	home, _ := os.UserHomeDir()
	service := newDesktop(home, settings.LegacyDir())
	service.notifySettings = func() { _ = SettingsChanged.Broadcast("") }
	defer service.close()
	options := webWindow()
	configureDesktop(service, &options)
	service.report = func(text string) { _ = MigrationProgress.Broadcast(text) }
	mygo.Bind(service)
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(options)
		service.startServices()
		win.OnClosed(func() { service.cancel(); mygo.App.Quit() })
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// nativeMain retains the historical shell and its original setup for reference.
func nativeMain() {
	// 设置存储：缺失或损坏时返回空配置，应用仍可启动。
	cfgDir := settings.DefaultDir()
	store, err := settings.Open(cfgDir)
	if err != nil {
		log.Printf("读取设置失败：%v", err)
		return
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
