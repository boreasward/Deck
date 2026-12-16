# Deck

Deck 是一个独立的 macOS 原生工作台窗口，提供 Today、设置与 Agents 三个入口。Today 直接读写 Obsidian 日记；设置保存在本机；Agents 只读取 Herdr 的状态。

## 开发

```sh
export GOTOOLCHAIN=go1.27.5
go tool mygo dev                 # 开发运行（构建并启动应用，改动后重启）
go tool mygo build -skip-dmg     # 打包（跳过磁盘映像），产物在 dist/
go test ./... -count=1 -timeout=120s    # 完整回归
go test -race ./... -count=1 -timeout=180s
go vet ./...
```

## 模块

| 位置 | 责任 |
| --- | --- |
| `main.go`、`internal/view/` | 窗口外壳：三页切换、Today 行编辑、设置页、Agents 页 |
| `internal/settings/` | settings.json 的校验与原子保存 |
| `internal/probe/` | 程序版本与 SQLite 可用性的限时检查 |
| `internal/workspace/` | Today 会话：切库、日期、写入、撤销、迁移 |
| `internal/outline/` | 纯字节的大纲解析、编辑、投影、拆分 |
| `internal/journal/` | 库绑定、日记配置、授权条件写、备份与恢复 |
| `internal/agents/` | hc 只读客户端与轮询 |

## 手工验收条件

以下项目需要真实环境，自动化测试未覆盖：

- 从 Finder 打开 `Deck.app`，授权临时库后用 Obsidian 核对原文（AC-20/21 的实机部分）。
- 接入真实 `hc 0.1.23`，对照受控会话核对状态映射与断线恢复（AC-36/37/39 的实机部分）。
- 退出 Deck 后确认 Herdr 原会话可继续（AC-2）。
- 掉电或强杀后重开，按实况恢复未决迁移批次（AC-25/26 的实机部分）。

真实日记受笔记库保护：接入前须另获明确覆盖 Deck 的写入授权。
