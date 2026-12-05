# Core 实现状态

更新日期：2026-12-05。本文描述当前 Core 源码与已验证范围；`docs/plan/` 保留跨仓库长期规划。Core 主体及内置测试（`internal/config`、`internal/adapter/discord`、`internal/importer/shitbot`、`runtime`）已通过 `go test ./...` 与 `go build ./...`；外部机器人/游戏平台端到端联调、Chromium 实际截图、以及另三个独立 Java/CLI 仓库交付仍待在真实环境验收。

## 当前 Core 范围

| 部分 | 已有实现与本轮补全 | 使用边界 |
| --- | --- | --- |
| 宿主入口 | `runtime.New/Run/WaitReady/Shutdown/Status/ValidateConfig`，配置目录互斥、启动失败回收、SQLite 生命周期 | Core 是 Go module；CLI / 服务进程负责入口、信号与退出 |
| 配置与管理 | 单一 `config.yaml`、凭据引用、ETag、备份保存、Bearer API、SSE、首次初始化默认 `admin123`（公网监听保存拦截 `INSECURE_DEFAULT_TOKEN`）、`PUT /api/v1/admin-token` 在线改密 | 保存配置后重启宿主生效（管理 Token 可热更新）；没有连接热切换 |
| 机器人与群服消息 | 独立适配器 SDK、OneBot v11、QQ 官方 WebSocket 与 Discord Gateway/REST v10 适配器、作用域身份、路由、消息去重、有界队列与最近会话发现 | 官方 QQ 与 Discord 均强制隔离应用作用域且关闭退群自动解绑；回复保留原消息 ID；真实平台需配合对应后台权限联调 |
| 绑定与白名单 | 登录授权、一次性验证码、限流、无账号白名单、多玩家绑定、解绑与退群处理 | 游戏端必须实现对应登录拦截与动作；网络身份模式由管理员配置 |
| 命令、玩家与背包 | 内置命令、配置化游戏控制台命令、权威会话源、累计时长、有效背包快照 | 游戏动作依赖节点能力；不把 Core 性能当作 Minecraft TPS |
| Bridge v1 | 鉴权、握手、心跳、重连游标、在线快照恢复、请求期限、未知执行结果 | Java 客户端、平台主线程调度及动作去重由 MC API / Minecraft 仓库实现 |
| 白名单导入 | ShitBot schema 7 SQLite 单文件 / 多文件预览、冲突排除、事务提交、报告与撤销；可选迁移 `shitbot_player_stats` 在线时长及 `shitbot_inventory_snapshots`（1–3 编码解压与限额校验） | 不覆盖 Core 已有在线统计与较新背包；EasyBot 等其他产品迁移后续按需独立接入 |
| 图片模板 | 内置模板、ZIP 导入、草稿编辑、默认样式、发布 / 回滚、数据提供器、受限渲染队列及图片资源 | 必须自行配置匹配的 Chromium 路径与精确版本；模板效果未运行验证 |
| 本地插件 | ZIP 导入、声明与授权、版本启停、事件 / 命令 / 定时 / 存储 / 数据提供器 | 同步 JavaScript；进程内可信扩展，没有操作系统级隔离或硬内存上限；不提供市场 |
| 宿主更新 | GitHub Releases 检查、资产 SHA-256、下载限额、数据库 / 配置备份、Installer 交接 | 安装、回滚、重启与兼容判断归进程宿主；`handed_off` 不表示升级成功 |
| 定时任务 | interval / daily 调度、持久化时点游标、有界 worker 队列、手动执行幂等性、执行记录和管理 API | 配置保存后需重启；漏掉的时点不补发；未知执行结果需人工核实 |
| WebUI | 独立功能模块、弹窗式新建/编辑体验、协议选择卡片、内联随机密钥生成、首次默认口令强改密弹窗、背包槽位视图、任务调度与插件授权 | 本地 Vue 模块随 Core 嵌入；保存连接配置后仍需重启；浏览器视觉与端到端联调待实机确认 |
| 管理控制台接口 | 数据库聚合统计、带共享 ETag 的分区配置修改、活动节点动作权限 | 不新增数据库 schema，不热切换连接；保留原文配置 API |

2026-11-21 接续补丁以本次上传源码的 `cc6607baca43f189c19ad05c8ba8c6d8e5242bae` 为基线，分为控制台 API、模块化 WebUI、复核修正、开发与交付文档四部分。此前 Core 实现已在该基线中，不需重新应用 11 月 15 日的补丁。

2026-11-29 补丁以仓库 `75841538917fdf42c968361d4f87d74fdab9d07c` 为基线。本轮补全 QQ 官方适配、配置与回复链路、最近会话 API、WebUI 视觉与管理操作，并修正模板 / 插件目录摘要编码歧义。旧安装包继续按已记录摘要读取，新导入使用无歧义的长度编码。具体接入见 [QQ 官方说明](qqofficial.md)，后端审查记录见 [Core 静态复核](core-review.md)。

## 后续项目工作

CLI、Java MC API 与 Minecraft 各平台薄适配器仍在各自仓库推进。MySQL 存储扩展、bStats 正式项目 ID 接入、EasyBot 独立迁移器与原版全部自定义扩展能力待后续继续完善；QQ 官方与 Discord 的实际消息/事件可用范围取决于平台应用后台授权。

发布 GitHub Release 资产后，仍需完成 Windows / Linux 真实环境下的 OneBot / QQ 官方 / Discord / Minecraft、Chromium 渲染以及更新升级回退的实机联调验收。

## 当前接入依据

- [runtime 与配置接入](runtime.md)，[示例配置](../examples/config.yaml)
- [管理 OpenAPI](../api/admin/v1/openapi.yaml)，[Bridge 时序与边界](bridge-v1.md)，[Bridge JSON Schema](../api/bridge/v1/envelope.schema.json)
- [模板与渲染](rendering.md)，[插件](plugins.md)，[宿主更新](updates.md)，[WebUI](webui.md)

协议 / 数据模型以这些契约及相应公开 Go 类型为准。公共协议变更需同时考虑 CLI、Desktop 和 Java 端，但本轮没有改动其他仓库。
