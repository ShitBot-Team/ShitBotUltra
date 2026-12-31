# 宿主集成与配置目录

ShitBotUltra Core 采用 Go 1.25+ 编写（module 路径为 `github.com/ShitBot-Team/ShitBotUltra`）。除独立的 `cmd/core` 程序外，CLI、Windows Desktop 等宿主程序都通过公开的 `runtime` 包直接把 Core 嵌进自身进程运行。

> 二次集成时只需导入 `runtime` 和 `sdk/*`，不要直接依赖 `internal/*` 或绕过 Core 直接读写 `core.sqlite`。

---

## 宿主生命周期（`runtime`）

1. `runtime.New(options)`：校验选项并解析配置目录（此阶段不写磁盘、不占用端口）。
2. `Run(ctx)`：获取配置目录文件锁，初始化 SQLite、内置模板、插件、定时任务、机器人适配器及 HTTP/Bridge 监听，直到 `ctx` 取消或致命错误退出。同一实例只能运行一次。
3. `WaitReady(ctx)` 与 `Status()`：等待监听器就绪并取得实际 URL、活动节点与适配器状态。
4. `Shutdown(ctx)`：优雅停止当前实例；如需重启生效新配置，等旧 `Run` 返回后再创建新的 `Runtime`。

最简宿主示例：

```go
func serve(parent context.Context, dir, version string, log *slog.Logger) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	core, err := runtime.New(runtime.Options{
		ConfigDir: dir,
		Version:   version,
		Logger:    log,
	})
	if err != nil {
		return err
	}

	finished := make(chan error, 1)
	go func() { finished <- core.Run(ctx) }()

	readyCtx, stopReady := context.WithTimeout(ctx, 30*time.Second)
	err = core.WaitReady(readyCtx)
	stopReady()
	if err != nil {
		cancel()
		<-finished
		return err
	}

	log.Info("管理控制台已就绪", "url", core.Status().URL)
	return <-finished
}
```

如果本地启用了较多插件，可以适当放宽 `WaitReady` 的超时时间；`runtime.Options` 还支持注册自定义内置 `AdapterFactories`、覆盖首次 `WebUI` 开关，以及挂载 `sdk/update.Options` 对接宿主升级（见 [宿主更新说明](updates.md)）。

---

## 配置目录结构

未指定 `ConfigDir` 时，Core 默认使用系统用户配置目录下的 `ShitBotUltra`（独立的 `ShitBotUltra-Core` 在 Windows 下默认优先使用程序所在目录，可通过 `SHITBOTULTRA_CONFIG_DIR` 覆盖）。首次启动会自动生成默认 `config.yaml` 与 `secrets/admin.token`，监听 `127.0.0.1:17880`。

| 路径 | 说明 |
| --- | --- |
| `config.yaml` | 主配置文件（`config_version: 1`），完整字段见 [examples/config.yaml](../examples/config.yaml) |
| `secrets/` | `file:名称` 引用的密钥文件，通过 API 创建只增不覆写正在使用的凭据 |
| `data/core.sqlite` | 使用默认 `sqlite` 引擎时的 Core 主数据库（若配置 `mysql` 或 `postgres` 则使用外部数据库；请勿用旧版普通 ShitBot 的 `.db` 直接覆盖，请走 WebUI 导入流程） |
| `data/browsers/` | 通过 WebUI / API 下载的托管 `ChromeHeadlessShell` |
| `backups/` | 修改配置、执行数据导入/撤销及版本升级交接前的自动快照备份 |
| `imports/` | 导入功能上传的 SQLite 副本暂存区 |
| `templates/`、`plugins/` | 已导入模板与插件的不可变版本文件 |
| `plugin-data/` | 各插件独立的 KV 数据目录，卸载插件包后默认保留 |
| `cache/` | 渲染缓存与更新下载缓存 |

---

## 配置、凭据与身份约定

- **单文件事务写入**：配置文件上限 2 MiB，保存前执行全量校验并自动备份。无论是修改原文还是通过控制台表单分区保存（`PATCH /api/v1/config/sections`），都需要携带当前 `If-Match` ETag 避免多端覆盖；保存后若返回 `restart_required: true`，需要重启宿主使网络/连接变更生效。
- **凭据引用安全**：`token` 及数据库 `dsn`（填写外置连接串时）字段支持 `env:环境变量名` 或 `file:凭据文件名` 引用（长度 32–4096 字节、不含换行与空字符；数据库 `.dsn` 密钥文件放宽为最小 8 字节）。管理员口令、游戏节点与各机器人连接不得共用同一个密钥。
- **多数据库与连接池**：`database.driver` 支持 `sqlite`（默认，零外部依赖）、`mysql`（推荐启用 `parseTime=true&multiStatements=false` 风格标准参数）与 `postgres`（`lib/pq`）；可通过 `max_open_conns` 与 `max_idle_conns` 控制连接池大小。
- **服务器群组与身份模式**：
  - 通过 `server_groups` 可定义逻辑服务器群组，并按群组覆盖全局 `binding` 参数与 `whitelist_enabled` 白名单开关，黑名单同样按群组隔离。
  - 同一个 `network_id`（对应所属服务器群组 ID）下必须且只能有一个节点开启 `session_authority: true`（负责提供全服玩家在线快照与进退服事件），且所有节点必须使用相同的 `identity_mode`（`online`、`forwarded` 或 `offline`）。
  - `login_gate` 决定节点是否拦截未绑定玩家登录；`actions` 限制管理后台和插件可向该节点下发的动作范围。
  - **多平台身份隔离**：OneBot v11 的身份为 `qq.numeric / global`；QQ 官方群/单聊与频道分别属于 `qq.official / <AppID>` 与 `qq.channel / <AppID>`；Discord 属于 `discord / <BotID>`。不同平台和应用的用户 ID 不会混用或隐式合并。

---

## HTTP、反向代理与鉴权注意事项

- 管理页面与 `/api/v1/*` API 共用同一个监听器，全部 API 请求需携带 `Authorization: Bearer <admin_token>`；事件流通过 `fetch` 携带请求头订阅（原生 `EventSource` 无法自定义 Header）。
- 当监听在非回环地址时：
  - 首次口令 `admin123` 会被配置校验与公网监听安全规则拒绝（返回 `INSECURE_DEFAULT_TOKEN`），请先改为高强度口令。
  - 默认要求启用 TLS 并正确配置 `allowed_hosts`。
- Core 通过对比请求的 `Origin` 与实际协议/Host 防护跨站写操作。**如果使用 Nginx/Caddy 做 HTTPS 反向代理**，建议后端同样启用 TLS 并在反代透传正确的 `Host`，否则浏览器发起的 HTTPS Origin 与后端收到的 HTTP 请求不一致会导致写操作被拦截。
