# ShitBotUltra Core 计划

更新日期：2026-12-05。状态：Core 已完成 Go 服务主体、`OneBot v11` / `QQ 官方` / `Discord` 三种独立适配器、`admin123` 首启与公网强改密安全策略、ChromeHeadlessShell 专用浏览器管理与 CDP 版本探测、EasyBot 风格弹窗/卡片式 WebUI、ShitBot + EasyBot 迁移器、扩展/模板 v1 契约、`--debug` 调试日志与全量包测试（27 个含测试代码的包 `go test -count=1 ./...` 及 `web/` Vite 构建全部通过）。CLI、MC API、Minecraft 插件三大独立仓库及真实游戏 / 机器人环境联调按各自仓库推进，详情见 [实现状态](docs/implementation-status.md)。

## 本仓库职责

- Go Core：账号绑定、白名单、消息路由、群命令、玩家资料、背包存储、通知与图片任务。
- 独立机器人适配器框架：OneBot v11、QQ 官方机器人与 Discord 均已提供内置独立实现，对外保留 `sdk/adapter` 扩展接口；Minecraft Bridge 与统一管理 HTTP API / SSE。
- 本地插件开发与导入接口，不建设插件市场；Core 托管 Chromium 图片模板与自定义渲染接口。
- 数据迁移：在 ShitBot schema 7 绑定/无账号白名单、累计在线时长（`shitbot_player_stats`）与历史背包快照（`shitbot_inventory_snapshots`）基础上，新增对 EasyBot SQLite 数据库（`Player` / `SocialAccount` / 关联表）的只读解析、QQ 数字身份映射与跨作用域冲突识别。
- Core 托管 Chromium：支持系统已有浏览器与一键托管下载 ChromeHeadlessShell（npmmirror 镜像 / Chrome for Testing 官方源 / 自定义 HTTPS ZIP）、安全解压、CDP `Browser.getVersion()` 自动探测以及模板渲染队列。
- 基于 GitHub Releases 的自动更新：CLI、Desktop、WebUI 提示及检查 / 升级入口，发行资源只核对 SHA-256。
- Vue 3 管理页面：默认嵌入可直接执行的本地 ES modules（现已重构为弹窗式创建/编辑体验、协议选择卡片、背包槽位视图与默认口令引导）；`web/` 目录另提供 TypeScript / Vite 优化打包入口。
- 对外提供窄的 Go `runtime` 包供独立 CLI 托管，另提供适配器 SDK 等必要公开契约；业务实现保持在 `internal`。
- 保存整个项目的协议契约、公共架构、贡献规范、许可说明和 Agent 规则。

## 公共计划索引

| 文档 | 用途 |
| --- | --- |
| [总体规划](docs/plan/01-总体规划.md) | 产品目标、语言、仓库、进程、实施阶段 |
| [仓库结构与开发规范](docs/plan/02-仓库结构与开发规范.md) | 各组件目录、包名、模块依赖、提交规范 |
| [协议配置与迁移](docs/plan/03-协议配置与迁移.md) | 协议草案、配置事务、普通版迁移、统计接口 |
| [思维导图](docs/plan/04-思维导图.md) | 项目组成及职责关系 |
| [参考项目与依据](docs/plan/05-参考项目与依据.md) | 已查阅的官方项目和普通版源码基线 |
| [扩展接口与数据导入](docs/plan/06-扩展接口与数据导入.md) | 本地插件、独立适配器、Chromium 模板与署名、白名单合并、Java MC API |
| [贡献指南](CONTRIBUTING.md) | Conventional Commits 与简明 PR 约定 |
| [代理执行规范](AGENTS.md) | 五仓库共同工作约束与直接执行入口 |
| [许可证说明](docs/licensing.md) | AGPL-3.0-only 和历史许可边界 |

本轮已补齐默认 `admin123` 初始化与公网/WebUI 首进强改密策略（`PUT /api/v1/admin-token`）、`discord` 独立适配器（[Discord 说明](docs/discord.md)）、ChromeHeadlessShell 下载/探测/卸载与 WebUI 管理界面、`api/extensions/v1` 与 `api/templates/v1` 契约、EasyBot SQLite 迁移支持、`--debug` 启动选项以及全内部包单元测试，并通过 `go vet ./...`、`go build ./...`、`go test -count=1 ./...` 与 `web/` Vite 构建。

## 接续工作顺序

1. 在目标环境完成发布 tag 与 GitHub Releases 资产构建（供 Desktop Release 打包与在线自更新拉取）。
2. 在各自独立仓库推进 `ShitBotUltra-CLI`、`ShitBotUltra-MC-API` 与 `ShitBotUltra-Minecraft` 的协议对接实现。
3. 使用真实 OneBot、QQ 官方、Discord、Chromium 与 Minecraft 节点开展端到端联调验收。

## 其他仓库

- [CLI 计划](https://github.com/ShitBot-Team/ShitBotUltra-CLI/blob/main/plan.md)：Go 轻量启动器。
- [Desktop 计划](https://github.com/ShitBot-Team/ShitBotUltra-Desktop/blob/main/plan.md)：C# WinUI 3 原生桌面。
- [Minecraft 计划](https://github.com/ShitBot-Team/ShitBotUltra-Minecraft/blob/main/plan.md)：Java 薄平台适配器。
- [MC API 计划](https://github.com/ShitBot-Team/ShitBotUltra-MC-API/blob/main/plan.md)：独立 Java 依赖与 Core 通信客户端，供 Minecraft 和其他 Java 扩展调用。

公共文档只在本仓库维护，各组件通过引用使用。核心组件标识为 `shitbotteam.ultra.core`，Go module 为 `github.com/ShitBot-Team/ShitBotUltra`。许可证为 **AGPL-3.0-only**。
