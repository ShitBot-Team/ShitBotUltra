# 配置目录与常见概念

不管用桌面版、命令行版还是独立 Core，运行后都会有一个配置目录。Windows 默认在程序旁边，Linux 一般在 `~/.config/ShitBotUltra`（`$XDG_CONFIG_HOME/ShitBotUltra`），macOS 在 `~/Library/Application Support/ShitBotUltra`。启动时加 `--config-dir <目录>` 或设环境变量 `SHITBOTULTRA_CONFIG_DIR` 可以改位置。

## 目录结构

| 路径 | 说明 |
| --- | --- |
| `config.yaml` | 主配置文件，示例见 [examples/config.yaml](../examples/config.yaml) |
| `secrets/` | 密码与 Token 文件，配置里写 `file:文件名` 会从这里读，不要发给别人 |
| `data/core.sqlite` | 默认数据库（别拿旧版 ShitBot 的 `.db` 直接覆盖，请走后台数据导入） |
| `data/browsers/` | 后台下载的截图浏览器（`ChromeHeadlessShell`） |
| `backups/` | 改配置、导数据或升级前自动留下的备份 |
| `imports/` | 数据导入时上传的旧数据库临时副本 |
| `templates/`、`plugins/` | 上传的图片模板与 JS 插件 |
| `plugin-data/` | 每个插件自己的数据，卸载插件后默认保留 |
| `cache/` | 渲染和更新包缓存 |
| `logs/` | 运行日志 |
| `run/instance.json` | 运行中的进程信息，桌面版靠它识别本机后台 |

## 常见概念

服务器群组（`server_groups`）把大厅、生存、资源等关联服务器归为一组，同组共享白名单、绑定和黑名单，不同组互不干扰。同一组里必须有且只有一台服务器把 `session_authority` 设为 `true`，负责汇报全服在线名单和进退服：单服设自己，群组服一般设代理端（Velocity / BungeeCord）。同一组所有服务器还要使用相同的 `identity_mode`：`online`（正版）、`forwarded`（代理转发 UUID）或 `offline`（离线）。

OneBot 的数字 QQ 号、QQ 官方的 OpenID、Discord 的用户 ID 按平台和应用分开存，不会混在一起。默认数据库是内置 SQLite，也可以在后台切到 MySQL / MariaDB 或 PostgreSQL 并测试连通性。

后台密码、每个游戏节点和每个机器人尽量别共用同一把密钥；开放非本机地址时必须先改掉默认密码 `admin123`。手改 Windows 记事本里的 `secrets/` 文件时注意别多打回车换行。套 Nginx / Caddy HTTPS 反向代理时，要透传正确的 `Host`，后端最好也配置 `http.tls_cert` 和 `http.tls_key`，否则跨站检查可能拦下保存请求。

## 嵌入 Go `runtime` 包（开发者）

Core 使用 Go `1.25+`（`github.com/ShitBot-Team/ShitBotUltra`）。CLI 与 Desktop 都通过公开的 `runtime` 包嵌入 Core，二次集成只导入 `runtime` 和 `sdk/*`，不要直接依赖 `internal/*` 或绕过 Core 读写数据库。

生命周期为 `runtime.New(options)` → `Run(ctx)`（加目录锁并启动监听，同一实例只能运行一次）→ `WaitReady(ctx)` / `Status()` → `Shutdown(ctx)`；要重启加载新配置时，等旧 `Run` 返回后再建新实例。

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

`runtime.Options` 还支持自定义 `AdapterFactories`、覆盖 `WebUI` 开关与 `sdk/update.Options`（见[版本更新](updates.md)）。`config.yaml` 上限 2 MiB，保存前全量校验并自动备份，使用 `If-Match` ETag 防多端覆盖；返回 `restart_required: true` 时需要重启。`token` 与外部数据库 `dsn` 支持 `env:变量名` 或 `file:凭据文件名`（常规令牌 32–4096 字节不含换行和空字符；数据库 `.dsn` 最小 8 字节）。管理接口要求 `Authorization: Bearer <admin_token>`，SSE 事件流用 `fetch` 携带请求头订阅。
