# Deck

Deck 是一个独立的 macOS 桌面工作台窗口，提供 Today、设置与 Agents 三个入口。页面是运行在 MyGo WebView 里的 React 应用，业务在 Go：Today 直接读写 Obsidian 日记；设置保存在本机；Agents 只读取 Herdr 的状态。

## 本机配置

首次运行会在 `~/.desk/` 创建 `settings.json` 和 `deck.db`。只有新设置不存在时才从 `~/Library/Application Support/Deck/settings.json` 导入。旧设置和旧 SQLite 文件保留原样。设置损坏或版本过新时，请先保留原件并修复，再点「重新读取」。

- 在「设置 → 笔记库」选择目录即校验并保存。也可以输入绝对路径后点「保存并切换」。失败时保留当前库和许可。重选同一物理库会保留本次授权，换库和重启后需重新授权。
- `deck.db` 保存按库和日期区分的折叠状态、已完成区展开状态、忽略迁移提示的选择，以及最近成功的 CLI 发现结果。旧偏好只在对应记录缺失时导入。若单日偏好记录损坏，Today 会单独提示。下次更改当天偏好时，Deck 会在 SQLite 中保存新记录，保留旧偏好文件原件。日记任务仍在 Obsidian Markdown 中。
- 数据库缺失时自动创建。遇到锁定、只读、损坏或陌生的文件时，Deck 保留原件，偏好暂存在内存。请在退出前排除故障，在「设置 → SQLite」点「重试」，确认恢复后再退出。未能写入的内存变更会随进程退出丢失。

### CLI 与模型

Deck 从 `PATH` 和常用安装目录（含 `~/.local/bin`、`/opt/homebrew/bin`）查找 `pi`、`claude`、`hc`。可在「设置 → CLI 运行时」刷新、选择候选或输入模型 ID，点「恢复跟随」可清除 Deck 的覆盖值。全局默认项和单个 CLI 的模型选择分别保存，只作用于 Deck。已有会话、CLI 设置和 Herdr 模板保持原样。

| 程序 | 本机来源 |
| --- | --- |
| Pi | 从 `PI_CODING_AGENT_DIR` 或 `~/.pi/agent` 中的 `settings.json` 读取默认提供方和模型。优先解析 `pi --list-models`，失败时尝试 `models.json` 中声明的候选。 |
| Claude Code | 使用 `CLAUDE_CONFIG_DIR` 或 `~/.claude`。按进程 `ANTHROPIC_MODEL`、用户 `settings.json` 的 `env.ANTHROPIC_MODEL`、`model` 的顺序查找默认值，结合 `availableModels` 和别名映射显示部分候选。 |

未公开的默认值由 CLI 决定。候选只表示本机发现结果，无法确认账号调用权限。Deck 不发起推理或登录。刷新失败时保留最近成功的清单并标明过期。

### Herdr

启动时先通过 Unix 套接字读取 `terminal.list`。在 `hc 0.1.23` 上，`hc server status` 和 `hc ls` 都可能唤起服务，因此日常轮询直接读取套接字。仅在套接字不存在或拒绝连接时执行 `hc server start --json`，失败后按 2、5、15 秒有限重试。权限、超时或响应异常不会触发启动。

连接后主动停服，Deck 会把旧名单标为非实时并只读重连。需要再次启动时，在「设置 → Herdr」点「重新启动」。也可手动指定 `hc` 或恢复自动发现。退出 Deck 会取消查询和重试，Herdr 和已有终端继续运行。

## 本地部署

在 macOS 上先退出 Deck，在仓库根目录使用项目技能。Claude Code 输入 `/deploy-local`，Pi 输入 `/skill:deploy-local`。如果 Pi 已在运行，可用 `/reload` 重新加载项目技能。两个入口共用同一条命令，也可以在终端直接执行。

```sh
python3 -I scripts/deploy_local.py
```

需要 Python 3、Go、Node.js 和 npm。缺少 `frontend/node_modules` 时脚本按锁文件安装依赖。脚本从当前工作区构建 MyGo 正式包，验签后安装到 `/Applications/我的应用/Deck.app`。首次部署会创建目录，更新时原子替换整个应用包，安装后校验失败会尝试回滚。若 Deck 正在运行、目标是符号链接或已有应用身份或签名校验失败，脚本会停止。部署不会启动 Deck 或更改 `~/.desk`。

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

`scripts/webview_smoke.py` 使用独立 HOME、临时笔记库、可控日期、模拟程序及私有 Herdr 套接字。每轮启动四次真实 WebView 进程，覆盖空目录首启、旧配置导入、换库授权、模型刷新和覆盖、SQLite 锁定恢复、Agents 断线重连、日记迁移、保存失败重试、撤销及跨日。截图、进程日志和 `smoke.json` 保存在本轮目录中。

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
| `internal/probe/` | 本机程序发现、版本检查与模型清单解析 |
| `internal/localdb/` | 受管 SQLite 建库、校验、按日偏好和发现缓存 |
| `internal/workspace/` | Today 会话：切库、日期、写入、撤销、迁移 |
| `internal/outline/` | 纯字节的大纲解析、编辑、投影、拆分 |
| `internal/journal/` | 库绑定、日记配置、授权条件写、备份与恢复 |
| `internal/agents/` | Herdr 套接字只读查询、按需启动与轮询 |
| `internal/view/`、`main.go` 的 `nativeMain` | 迁移前的原生界面，作为历史版本保留；不在启动路径上，测试照常运行 |

## 手工验收条件

以下项目需要真实环境，自动化测试未覆盖：

- 从 Finder 打开 `Deck.app`，确认主窗口在屏幕上完整显示，再授权临时库后用 Obsidian 核对原文（AC-1、20、21 的实机部分）。
- 用系统中文输入法在录入框和行内编辑里确认候选，核对焦点切换与快捷键。
- 通过系统文件选择器选取 `hc` 和笔记库路径，并核对取消选择后的表现。
- 接入真实 `hc 0.1.23`，对照受控会话核对状态映射与断线恢复（AC-36/37/39 的实机部分）。
- 退出 Deck 后确认 Herdr 原会话可继续（AC-2）。
- 掉电或强杀后重开，按实况恢复未决迁移批次（AC-25/26 的实机部分）。

真实日记受笔记库保护：接入前须另获明确覆盖 Deck 的写入授权。
