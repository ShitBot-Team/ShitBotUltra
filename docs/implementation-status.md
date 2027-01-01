# 当前功能与限制

部署前想快速确认哪些功能可用、还有哪些限制，可以看这张表：

| 模块 | 当前支持 | 限制与注意 |
| --- | --- | --- |
| 运行方式 | 独立 Core、CLI（`sbu`）、Windows Desktop | 单实例管理一个配置目录；开机自启由桌面端或系统服务负责 |
| 网页后台 | 实时资源监控、群组与命令诊断、截图浏览器下载、数据库测活、任务中心、改密引导、QQ 官方扫码创建 | 密码只留在当前标签页内存里；改端口、数据库、新增连接或节点后要重启 |
| 机器人 | OneBot v11（正向 WS）、QQ 官方（含扫码创建）、Discord | QQ 官方和 Discord 禁止开启 `unbind_on_leave` |
| 数据库 | SQLite（默认免安装）、MySQL / MariaDB、PostgreSQL | 换外部库后要重启；旧库导入和快照备份主要支持 SQLite / JSON |
| 服务器群组 | 多组隔离白名单、黑名单与绑定规则；同群可用不同命令前缀连多个组 | 同组须统一身份模式，且只能有一台负责统计全服在线名单 |
| 绑定与白名单 | 验证码拦截、防爆破、无号白名单、黑名单踢人、一账号多角色、按组解绑踢人 | 进服拦截与踢出需要游戏侧插件配合 |
| 密码重置与改密 | Core 已实现邮箱绑定、冷却限流和 Bridge 转发流程 | 官方 Bukkit 插件暂未接通 AuthMe（默认关闭），需自行接插件 API 或改用命令模式 |
| 查服与指令 | `/bind`、`/unbind`、`/bindings`、`/online`、`/profile`、`/inventory`、`/tps`、自定义控制台指令、权限检查和变量解析 | 游戏数据来自服务端插件上报，Core 不自行估算 TPS |
| Bridge v1 | 令牌认证、重连同步在线名单、版本兼容检查 | 重连与主线程调度由游戏端插件负责 |
| 旧版数据导入 | 旧版 ShitBot（数据库格式 v7）和 EasyBot SQLite 冲突预览、排除坏行、自动备份与撤销 | 不覆盖已有玩家统计或更新的背包；EasyBot 非纯数字 QQ 账号需人工确认 |
| 图片渲染 | 内置 4 套模板（在线、资料、性能、背包），ZIP 上传、草稿编辑、回滚与 `ChromeHeadlessShell` 下载 | 没配浏览器自动回纯文字；需允许带沙盒启动 Chromium |
| 本地 JS 插件 | ZIP 上传、逐项授权、群指令/事件/定时/专属小数据/出图 | 跑在主程序内部（无容器级隔离），只装信得过的来源 |
| 定时任务 | `interval` 与带时区 `daily` 公告、广播、命令；手动试跑与历史记录 | 停机错过的时刻不会在开机后补发 |
| 更新与生态 | GitHub Releases 检查、SHA-256 校验与备份交接；配套有 CLI、Desktop、Minecraft 插件、MC-API、AstrBot 插件 | 替换程序和重启由 CLI 或 Desktop 负责；AstrBot 插件目前仍用管理员密码 |

## 相关链接

- 使用与配置：[配置目录](runtime.md) · [配置示例](../examples/config.yaml) · [本地插件](plugins.md) · [图片渲染](rendering.md)
- 开发者文档：[OpenAPI](../api/admin/v1/openapi.yaml) · [Bridge v1](bridge-v1.md) · [插件规范 v1](../api/extensions/v1/README.md) · [模板规范 v1](../api/templates/v1/README.md)
- 配套仓库：[Desktop](https://github.com/ShitBot-Team/ShitBotUltra-Desktop) · [CLI](https://github.com/ShitBot-Team/ShitBotUltra-CLI) · [Minecraft 插件](https://github.com/ShitBot-Team/ShitBotUltra-Minecraft) · [MC-API](https://github.com/ShitBot-Team/ShitBotUltra-MC-API) · [AstrBot 插件](https://github.com/ShitBot-Team/astrbot_plugin_shitbotultra)
