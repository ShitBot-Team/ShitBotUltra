# ShitBotUltra

ShitBotUltra 把 QQ 群、QQ 官方机器人或 Discord 和 Minecraft 服务器连在一起，支持聊天互通、进服验证与账号绑定、查服指令（在线、资料、背包、TPS 图片卡片）、定时公告和 JavaScript 本地插件，并提供网页后台和 Windows 桌面端。

从 [GitHub Releases](https://github.com/ShitBot-Team/ShitBotUltra/releases) 可以一次下载管理端：

- Windows 桌面使用选 `ShitBotUltra-Desktop`（`Standalone` 版免装运行环境）。
- Linux 服务器或习惯终端使用选 `ShitBotUltra-CLI`（`sbu`，带 `sbu update` 更新命令）；自己写服务脚本直接托管核心程序时选 `ShitBotUltra-Core`。
- Minecraft 服务端还要在 [ShitBotUltra-Minecraft](https://github.com/ShitBot-Team/ShitBotUltra-Minecraft) 下载对应插件放进 `plugins/`。

其他配套有 [AstrBot 插件](https://github.com/ShitBot-Team/astrbot_plugin_shitbotultra) 和供插件开发者内嵌的 [MC-API](https://github.com/ShitBot-Team/ShitBotUltra-MC-API)。

## 快速启动

Windows 桌面版直接解压后双击 `ShitBotUltra.Desktop.exe`，见 [Desktop 说明](https://github.com/ShitBot-Team/ShitBotUltra-Desktop)。

独立 Core 版解压后运行：

```bash
# Linux / macOS
chmod +x ShitBotUltra-Core
./ShitBotUltra-Core serve
```

Windows 运行 `.\ShitBotUltra-Core.exe serve`。启动后浏览器打开 `http://127.0.0.1:17880`，初始密码是 `admin123`。

只校验配置不启动可以跑 `./ShitBotUltra-Core config validate`；指定配置目录加 `--config-dir <目录>`（Windows 默认在程序旁边，Linux 一般在 `~/.config/ShitBotUltra`，macOS 在 `~/Library/Application Support/ShitBotUltra`）。需要重启时，命令行按 `Ctrl+C` 停止后再启动，桌面版从托盘右键退出再打开。

## 文档

给服主看：

- [网页后台与默认群指令](docs/webui.md)
- [接入普通 QQ 群（OneBot v11）](docs/onebot.md)
- [接入 QQ 官方机器人](docs/qqofficial.md)
- [接入 Discord 机器人](docs/discord.md)
- [图片渲染与模板](docs/rendering.md)
- [定时任务](docs/tasks.md)
- [本地 JS 插件](docs/plugins.md)
- [配置目录与常见概念](docs/runtime.md) · [配置示例](examples/config.yaml)
- [版本更新](docs/updates.md)
- [当前功能与限制](docs/implementation-status.md)

给开发者看：

- [AstrBot 对接方案](docs/astrbot-integration.md)
- [Bridge v1 游戏连接协议](docs/bridge-v1.md)
- [WebUI 页面开发](docs/webui-development.md)
- [开源协议与第三方署名](docs/licensing.md) · [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)

## 问题反馈与参与贡献

使用问题或 Bug 请发到本仓库 [Issues](https://github.com/ShitBot-Team/ShitBotUltra/issues)，不要去 SnowLuma、LLBot 等第三方 OneBot 协议端交流群提问。

欢迎提 PR 改进代码或文档，新功能和 Bug 修复前先开 Issue 沟通，详见 [CONTRIBUTING.md](CONTRIBUTING.md)。内置图片模板改编自 BaiZhouziYou 的 [EasyBot Image Templates](https://github.com/BaizhouziYou/easybot-image-templates)。

Copyright © 2026 ShitBot-Team and contributors. 许可证为 `AGPL-3.0-only`。
