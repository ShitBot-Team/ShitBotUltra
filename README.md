# ShitBotUltra Core

**ShitBotUltra Core** 是 [ShitBot](https://github.com/hutuyee/ShitBot) 的新一代重构核心——使用 Go 编写，把 Minecraft 跨服消息互通、白名单与账号绑定、玩家状态与背包快照、定时任务、JavaScript 本地插件、Chrome 渲染图片卡片，以及开箱即用的 WebUI 控制台收进同一个轻量进程里。

> [!NOTE]
> 请勿在 SnowLuma、LLBot 等第三方项目的交流群中讨论 ShitBotUltra 或寻求排障支持，以免打扰他人或违反群规。使用问题、建议与 Bug 请通过本仓库的 [GitHub Issues](https://github.com/ShitBot-Team/ShitBotUltra/issues) 反馈。

---

## 核心特性

- **多平台机器人接入**：原生支持 **OneBot v11**、**QQ 官方机器人**（WebSocket 群 / 单聊 / 频道）与 **Discord**（Gateway + REST v10），按平台与 AppID 严格隔离用户身份。
- **开箱即用 WebUI**：随 Core 单文件内嵌发布（基于 Vue 3 + TypeScript + Tailwind CSS v4，Vite 构建），提供深浅色主题、后台任务中心、密钥显隐切换、首次改密引导、节点版本兼容状态，以及 ChromeHeadlessShell 一键下载与 CDP 自动探测。
- **白名单与玩家数据**：登录验证码授权、多角色绑定、踢出联动、在线玩家统计与背包快照保留。
- **无头浏览器图片渲染**：内置在线人数、玩家资料与服务器性能模板，支持模板草稿在线编辑、版本发布/回滚及自定义 HTML/CSS 模板包。
- **本地插件与定时任务**：内嵌 Goja JavaScript 引擎扩展事件与群命令；内置 `interval` / `daily` 调度器与执行记录审计。
- **旧版数据无缝导入**：支持旧版 ShitBot（schema 7）及 EasyBot SQLite 数据库预览冲突、排除异常行并带备份事务提交，且支持整批撤销。

---

## 支持平台与获取方式

前往 [GitHub Releases](https://github.com/ShitBot-Team/ShitBotUltra/releases) 即可一站获取最新版：

- **Core 独立程序**（Windows `x64` / `arm64`，Linux `amd64` / `arm64`，macOS `amd64` / `arm64`）
- **CLI 命令行宿主**（`ShitBotUltra-CLI` 最新构建归档）
- **Desktop 桌面控制台**（Windows `ShitBotUltra-Desktop` 精简版与独立版最新构建归档）

> Core 的每个 Release 会自动汇总最新发布的 CLI 与 Desktop 发行包及 `SHA256SUMS.txt` 校验清单，方便直接下载对应端程序。

---

## 3 分钟快速上手

1. 从 [GitHub Releases](https://github.com/ShitBot-Team/ShitBotUltra/releases) 下载对应系统的 `ShitBotUltra-Core` 压缩包并解压（或直接下载 Desktop 桌面端）。
2. 启动 Core（Windows 可双击或终端运行，Linux / macOS 解压后赋予执行权限运行）：

```bash
./ShitBotUltra-Core serve
```

常用启动参数：
- `--config-dir <目录>`：指定配置与数据目录（也可用环境变量 `SHITBOTULTRA_CONFIG_DIR`；Windows 默认取程序所在目录，Linux/macOS 默认取系统用户配置目录）。
- `--webui` / `--no-webui`：临时启用或关闭内置 WebUI。
- `--debug`：开启详细调试日志（不会打印密钥或 Token 明文）。
- `config validate [--file <路径>]`：离线校验 `config.yaml` 格式与约束。

3. 首次启动会自动生成 `config.yaml` 与默认管理凭据 `secrets/admin.token`（初始口令 `admin123`），并在 `http://127.0.0.1:17880` 提供 WebUI 与管理 API。
4. 浏览器打开 `http://127.0.0.1:17880` 登录控制台：
   - 按提示修改初始管理口令（若监听非本地回环地址，保存前必须更换默认口令）。
   - 在 **连接与路由** 中添加你的机器人适配器与 Minecraft 节点，配好消息路由并重启 Core 生效。
   - 若希望使用 `/online`、`/profile`、`/tps` 图片回复，可在 **渲染配置** 中一键下载托管版 `ChromeHeadlessShell` 并直接探测启用。

---

## 文档导航

| 主题 | 文档 |
| --- | --- |
| 宿主集成与 `config.yaml` 说明 | [docs/runtime.md](docs/runtime.md) · [示例配置](examples/config.yaml) |
| WebUI 控制台使用指南 | [docs/webui.md](docs/webui.md) |
| WebUI 页面扩展开发 | [docs/webui-development.md](docs/webui-development.md) |
| QQ 官方机器人接入 | [docs/qqofficial.md](docs/qqofficial.md) |
| Discord 机器人接入 | [docs/discord.md](docs/discord.md) |
| ChromeHeadlessShell 与图片模板 | [docs/rendering.md](docs/rendering.md) |
| JavaScript 本地插件开发 | [docs/plugins.md](docs/plugins.md) · [示例插件](examples/plugins/hello) |
| 定时任务配置与 API | [docs/tasks.md](docs/tasks.md) |
| Minecraft Bridge v1 接入规范 | [docs/bridge-v1.md](docs/bridge-v1.md) |
| 宿主自动更新机制 | [docs/updates.md](docs/updates.md) |
| 能力清单与项目边界 | [docs/implementation-status.md](docs/implementation-status.md) |
| 开源许可证与署名说明 | [docs/licensing.md](docs/licensing.md) · [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) |

---

## 参与贡献

欢迎提出 Issue、改进文档或提交 Pull Request（也欢迎使用 AI 辅助编写清晰、经过验证的改动）。

- 新增功能或修复问题前，建议先在对应仓库提交 Issue 简要沟通，并在 PR 中关联该 Issue。
- 提交遵循 Conventional Commits，且只写明实际验证过的构建与测试结果。详情请参阅 [CONTRIBUTING.md](CONTRIBUTING.md)。

---

## 致谢与许可

- 内置图片模板适配自 **BaiZhouziYou** 的 [EasyBot Image Templates](https://github.com/BaizhouziYou/easybot-image-templates)，设计上参考了部分同类社区项目的交互体验，前端与后端代码均在本仓库独立实现。
- 本项目使用 **AGPL-3.0-only** 开源协议分发。

Copyright © 2026 ShitBot-Team and contributors.  
SPDX-License-Identifier: `AGPL-3.0-only`
