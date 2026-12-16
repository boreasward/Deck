# Deck

Deck 是一个独立的 macOS 桌面工作台窗口，提供 Today、设置与 Agents 三个入口。页面是运行在 MyGo WebView 里的 React 应用，业务在 Go：Today 直接读写 Obsidian 日记；设置保存在本机；Agents 只读取 Herdr 的状态。

## 开发

```sh
export GOTOOLCHAIN=go1.27.5
npm --prefix frontend ci                 # 安装前端依赖，按 package-lock.json
npm --prefix frontend run build:desktop  # 正式页面，输出到 frontend/production/
go run .                                 # 或 go tool mygo dev
go tool mygo generate                    # Deck 服务的方法有变化时，重新生成 frontend/bindings/mygo.ts
go tool mygo build -skip-dmg             # 打包（跳过磁盘映像），产物在 dist/
npm --prefix frontend test               # 前端交互测试
go test ./... -count=1 -timeout=120s     # 完整回归
go test -race ./... -count=1 -timeout=180s
go vet ./...
```

`mygo.json` 没有配置 `devUrl`，页面取自磁盘上的 `frontend/production/`。改动前端后先重新运行 `build:desktop`，再重启应用；改动 Deck 服务的方法后先运行 `mygo generate`。

`npm --prefix frontend run build` 生成离线预览 `frontend/dist-preview/preview.html`：同一套页面组件加上可重置的演示场景，不依赖 Go，可以直接打开，也不进入正式包。

## 真机冒烟

`scripts/webview_smoke.py` 在独立的 HOME、临时笔记库和假 `hc` 中启动应用，在真实窗口的页面里完成授权、迁移、保存失败后重试、Agents 断线重连和跨日，并留下截图。

```sh
mkdir -p <证据目录>
go build -tags e2e -o <证据目录>/DeckQA .
go build -o <证据目录>/mygo-automation github.com/egoist/mygo/plugins/automation/cmd/mygo-automation
python3 -I scripts/webview_smoke.py <证据目录>          # 1200×800
python3 -I scripts/webview_smoke.py <证据目录> --min    # 960×600
```

自动化插件只在 `e2e` 构建标签下编入，正式包不含。证据目录用较短的路径，自动化套接字建在它旁边。

## 模块

| 位置 | 责任 |
| --- | --- |
| `main.go`、`web.go`、`automation.go` | 入口：创建 WebView 窗口，用 `mygo.Bind` 暴露 Deck 服务 |
| `bridge.go` | Deck 服务：Today 快照与命令、迁移进度事件、偏好、设置路径的检查与保存、Agents 状态 |
| `frontend/src/`、`frontend/bindings/` | 页面组件、交互测试，以及生成的 TypeScript 客户端 `mygo.ts` |
| `internal/settings/` | settings.json 的校验与原子保存 |
| `internal/probe/` | 程序版本与 SQLite 可用性的限时检查 |
| `internal/workspace/` | Today 会话：切库、日期、写入、撤销、迁移 |
| `internal/outline/` | 纯字节的大纲解析、编辑、投影、拆分 |
| `internal/journal/` | 库绑定、日记配置、授权条件写、备份与恢复 |
| `internal/agents/` | hc 只读客户端与轮询 |
| `internal/view/`、`main.go` 的 `nativeMain` | 迁移前的原生界面，作为历史版本保留；不在启动路径上，测试照常运行 |

## 手工验收条件

以下项目需要真实环境，自动化测试未覆盖：

- 从 Finder 打开 `Deck.app`，确认主窗口在屏幕上完整显示，再授权临时库后用 Obsidian 核对原文（AC-1、20、21 的实机部分）。
- 用系统中文输入法在录入框和行内编辑里确认候选，核对焦点切换与快捷键。
- 通过系统文件选择器选取 `hc`、笔记库和 SQLite 路径，并核对取消选择后的表现。
- 接入真实 `hc 0.1.23`，对照受控会话核对状态映射与断线恢复（AC-36/37/39 的实机部分）。
- 退出 Deck 后确认 Herdr 原会话可继续（AC-2）。
- 掉电或强杀后重开，按实况恢复未决迁移批次（AC-25/26 的实机部分）。

真实日记受笔记库保护：接入前须另获明确覆盖 Deck 的写入授权。
