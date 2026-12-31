# 功能清单与边界说明

本文概览 ShitBotUltra Core 当前已提供的主要能力与使用边界，方便在部署或二次开发前快速对照。

## 能力总览

| 模块 | 当前支持内容 | 使用边界说明 |
| --- | --- | --- |
| 宿主与 CLI | 公开嵌入式 `runtime` 包（`New` / `Run` / `WaitReady` / `Shutdown` / `Status` / `ValidateConfig`）；`cmd/core` 支持 `serve`、`--config-dir`、`--webui` / `--no-webui`、`--debug`、`config validate` | Core 以单个配置目录加文件锁运行；服务守护、开机自启与安装目录管理由 CLI 或 Desktop 宿主负责 |
| 配置与安全 | 单一 `config.yaml` + 数据库 `runtime_config_sections`（schema v6）缓存优先持久化与回写、`file:`/`env:` 凭据引用、`If-Match` ETag 并发校验、保存前自动备份、Bearer 鉴权、`X-SBU-Client` 标识校验、SSE + 一次性票据 WebSocket 事件流（`POST /api/v1/ws/ticket` → `GET /api/v1/ws`）；首次默认口令 `admin123`，公网监听拒绝 `INSECURE_DEFAULT_TOKEN`，支持 `PUT /api/v1/admin-token` 在线改密与 QQ 官方扫码一键创建机器人 | 业务配置支持零重启热更新；仅 HTTP 监听传输、数据库连接与渲染并发池大小需重启宿主生效 |
| 机器人适配器 | 原生 **OneBot v11**、**QQ 官方机器人**（WebSocket + 扫码快捷创建）与 **Discord**（Gateway + REST v10），支持按平台与应用作用域隔离用户、消息去重、有界转发队列，以及最近活跃会话发现（`/api/v1/conversations`） | QQ 官方与 Discord 路由禁止开启 `unbind_on_leave`，以免在缺少精确离群信号时误删绑定 |
| 存储与多数据库 | 基于方言抽象层的统一 SQL 存储（schema v6，含找回邮箱/密码重置记录与运行时配置持久化），原生支持 **SQLite**（纯 Go `modernc.org/sqlite`）、**MySQL**（`go-sql-driver/mysql`）与 **PostgreSQL**（纯 Go `lib/pq`），配置页支持数据库实时探针检测 | 切换外部数据库后需重启宿主生效；当前数据导入/备份工具与旧库迁移以 SQLite 与 JSON 快照导出为主 |
| 服务器群组与隔离 | 自定义 `server_groups` 群组，按群组隔离玩家身份空间、白名单、独立黑名单与覆写绑定策略；同一群聊会话支持通过不同 `command_prefix` 连接多个群组，支持群组专属快捷命令、健康诊断与干跑（Dry-Run）模拟 | 同一群组内所有节点仍须保持一致的 `identity_mode`，且有且仅有一个 `session_authority: true` 节点 |
| 绑定、白名单与黑名单 | 登录拦截授权、一次性验证码、频控、无账号白名单、黑名单拦截、同账号多角色绑定、按群组独立 `kick_on_unbind` 与绑定上限；支持基于 Bridge / SMTP 的密码重置与找回邮箱管理 | 登录拦截、踢出与密码重置需游戏侧插件配合实现相应能力 |
| 玩家、命令与背包 | 内置 `/bind`、`/unbind`、`/bindings`、`/online`、`/profile`、`/inventory`、`/tps` 与可配置控制台命令、按 `(node_id, name)` 隔离的节点命令作用域、权威在线会话统计、累计在线时长、背包快照保留、权限检查与占位符解析动作 | 游戏命令与实时采集依赖游戏节点连接与已声明的 `actions` 权限；Core 本身不估算 Minecraft TPS |
| Bridge v1 | 节点令牌与 `X-SBU-Node-ID` / `X-SBU-Client` 鉴权、WebSocket Ping/Pong 存活检测、事件游标恢复、重连在线快照重建、`RESULT_UNKNOWN` 语义、版本协商与兼容诊断（`compat.go` / `protocol_adapter.go` / `node.incompatible` / `node.outdated`）、可选 `server.telemetry` 与扩展 `ServerPerformance` 指标（`cpu_percent`、系统内存） | 客户端重连、JVM/系统采集与游戏主线程调度由游戏端 Java API / 插件负责 |
| 数据导入 | **ShitBot（schema 7）** 与 **EasyBot SQLite**（`Player` / `SocialAccount` 及关联表）只读检测、冲突/重复预览、排除项筛选、在线时长与背包迁移、事务备份提交及整批撤销 | 不覆盖 Core 已有玩家统计或较新的背包快照；EasyBot 非纯数字 QQ 平台账号标记为冲突待人工确认 |
| 渲染与模板 | 内置在线、资料、性能模板，支持 ZIP 导入、草稿文件编辑、默认样式调整、版本发布与回滚；支持从 `npmmirror`、`official` 或自定义 HTTPS 源一键下载/卸载托管 **ChromeHeadlessShell**，并支持 CDP `Browser.getVersion()` 自动探测与热启用 | 不配置浏览器时群指令自动退回纯文本回复；真实网页截图要求运行环境允许启动启用 sandbox 的 Chromium |
| 本地插件 | 基于 Goja 的同步 JavaScript 引擎，支持 ZIP 导入、权限声明与作用域授权、按版本启停、事件/命令/定时/`storage`/`render` 等 `ultra.call` 接口 | 插件运行在进程内受控引擎中，不具备操作系统级容器隔离，只应导入可信来源插件 |
| 定时任务 | `interval` 与指定 IANA 时区 `daily` 调度、持久化时点游标、幂等手动执行、执行历史审计 | 支持热重载与实时快照同步；停机期间错过的时点不会补发 |
| WebUI 控制台 | 编译嵌入的 Vue 3 + TypeScript + Tailwind CSS v4 控制台，包含运行概览（Core 宿主与单节点 CPU/内存/TPS 遥测及可隐藏卡片）、服务器群组管理与命令诊断、节点版本兼容状态、QQ 官方扫码快捷绑定与 Quick Start 向导、事件分级徽章、任务中心、数据库连通性测试、密钥显隐、未配模板提醒与 ChromeHeadlessShell 下载器 | 管理口令仅保留在浏览器内存，关闭或刷新页面需重新输入，不在 URL 或 `localStorage` 中持久化密钥；`localStorage` 仅保存主题与概览面板隐藏偏好 |
| 宿主更新与生态 | GitHub Releases 语义化版本检查、SHA-256 校验、下载限额与备份交接（`handed_off`）；生态已提供独立 `ShitBotUltra-CLI`、`ShitBotUltra-Desktop`、`ShitBotUltra-MC-API`、`ShitBotUltra-Minecraft` 及 `astrbot_plugin_shitbotultra` | 解包替换、兼容判断与重启切换由对应的 CLI 或 Desktop 宿主完成；AstrBot 方案 A 仍使用管理员 Token，Scoped API Key 列为未来演进项 |

---

## 关联项目与规范入口

- 运行与配置：[runtime 与配置接入](runtime.md) · [示例配置](../examples/config.yaml)
- 协议与契约：[管理 OpenAPI](../api/admin/v1/openapi.yaml) · [Bridge v1 接入规范](bridge-v1.md) · [Bridge JSON Schema](../api/bridge/v1/envelope.schema.json)
- 扩展开发：[插件开发指南](plugins.md) · [扩展契约 v1](../api/extensions/v1/README.md) · [渲染与模板](rendering.md) · [模板契约 v1](../api/templates/v1/README.md)
- 生态仓库：[ShitBotUltra-Desktop](https://github.com/ShitBot-Team/ShitBotUltra-Desktop) · [ShitBotUltra-CLI](https://github.com/ShitBot-Team/ShitBotUltra-CLI) · [ShitBotUltra-MC-API](https://github.com/ShitBot-Team/ShitBotUltra-MC-API) · [ShitBotUltra-Minecraft](https://github.com/ShitBot-Team/ShitBotUltra-Minecraft) · [astrbot_plugin_shitbotultra](https://github.com/ShitBot-Team/astrbot_plugin_shitbotultra)
