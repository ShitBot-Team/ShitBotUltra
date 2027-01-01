# 版本更新

在 [ShitBotUltra Releases](https://github.com/ShitBot-Team/ShitBotUltra/releases) 可以一次下载 Core、CLI（`sbu`）和 Desktop 的最新版本，以及校验文件 `SHA256SUMS.txt`。

- Windows 桌面版：确认更新提醒后自动替换程序本身（别改 EXE 文件名，也别删 `bundle-manifest.json`）。
- 命令行版 `sbu`：运行 `sbu update check` 查新版，`sbu update --yes` 执行升级。
- 手动覆盖更新：停掉旧程序，只替换新版本的程序文件，保留原有的 `config.yaml`、`data/`、`secrets/`、`plugins/` 和 `templates/`。

后台默认不会擅自更新或重启（CLI 要无人值守升级必须显式加 `--auto-update`）。交接更新前 Core 会自动把数据库和 `config.yaml` 备份到 `backups/`，下载后也会核对 SHA-256，校验失败直接放弃。

## 宿主接入更新交接（开发者）

CLI 和 Desktop 等宿主可通过 `runtime.Options.Updates` 传入 `sdk/update.Options`，由 Core 负责检查、下载、校验与备份，宿主自己替换文件和重启：

1. 指定 GitHub 仓库、当前版本、资产文件名模板（如 `ShitBotUltra.Desktop-win-x64-compact.zip` 或带 `{version}`）及 `Installer` 回调；未配置时更新模块保持关闭。
2. 默认只检查正式 Release，下载后核对文件大小和 SHA-256（优先读 GitHub 资产 `digest`，缺失时读 `SHA256SUMS` / `SHA256SUMS.txt`）。
3. 交接前对 SQLite 和 `config.yaml` 做快照存入 `backups/`，再把安装包和备份路径封成 `sdk/update.Staged` 传给 `Installer`；返回 `nil` 后状态转为 `handed_off`。
4. 配置 `CheckInterval`（1 小时至 7 天）后，后台会定期检查并通过 `update.changed` SSE 提醒界面。

管理 API（`/api/v1`，需 Bearer Token）：`GET /updates` 查询状态，`POST /updates/check` 立即检查（30 秒超时），`POST /updates/install` 提交 `{ version, sha256 }` 下载校验并交接。
