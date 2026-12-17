---
name: deploy-local
description: Use when the user asks to install, deploy, reinstall, or update Deck.app locally on macOS, including 本地部署、安装 Deck、覆盖更新 or 重新部署.
---

# Deck 本地部署

在 Deck 仓库根目录执行一次，首次安装和覆盖更新使用同一命令。

```sh
python3 -I scripts/deploy_local.py
```

脚本从当前工作区构建正式包，目标固定为 `/Applications/我的应用/Deck.app`。不要手工复制 `dist` 中的旧包或 `e2e` 测试程序。

- 退出码为 0 时，按脚本输出报告新增或覆盖、路径、版本和签名校验结果。默认不启动应用。
- Deck 正在运行时，提示用户正常退出后重试，保留未保存的工作。
- 其他错误按原文说明原因。不要用 `sudo`、删除原包或跳过验签来重试。若提示回滚失败，保留并报告脚本给出的两个路径。
