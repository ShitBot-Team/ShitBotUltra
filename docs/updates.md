# 版本发布与宿主自动更新

ShitBotUltra Core 本身是 Go 库模块，随其上层宿主（**CLI**、**Desktop** 或 **Standalone Core**）一起发布。从本仓库发布的每一次正式 Release 都会自动汇总最新的 **CLI** 与 **Desktop** 构建包及统一校验文件 `SHA256SUMS.txt`，方便使用者在一个页面直接下载对应端程序。

---

## 宿主自更新交接机制（给 CLI / Desktop 开发者）

对于持续运行的服务型或桌面端宿主（如 `ShitBot-Team/ShitBotUltra-CLI` 与 `ShitBot-Team/ShitBotUltra-Desktop`），可通过 `runtime.Options.Updates` 注册 `sdk/update.Options`，将检查新版本与安全下载交由 Core 托管，而最终的文件替换与进程重启仍由宿主自己掌控。

### 运作流程

1. **宿主声明更新目标**：宿主明确传入要检查的 GitHub 仓库（如 `ShitBot-Team/ShitBotUltra-Desktop`）、当前版本号、确切的资产文件名模板（如 `ShitBotUltra.Desktop-win-x64-compact.zip` 或含 `{version}` 占位符）以及 `Installer` 回调。未配置时更新模块保持禁用，不会发起任何外网请求。
2. **语义化版本检索与强校验**：
   - 通过官方 GitHub Releases HTTPS 接口检查最新版本（默认稳定通道忽略 Pre-release，非规范 SemVer tag 不参与升级）。
   - 下载完成后严格验证文件大小及资产 **SHA-256** 摘要（优先读取 Release 资产元数据 `digest`，缺失时校验同版本下的 `SHA256SUMS` / `SHA256SUMS.txt`），不使用自定义私钥签名轮换，校验失败会立即清理临时文件。
3. **自动备份并交接**：
   - 交接前 Core 先对 SQLite 数据库与 `config.yaml` 做一致性快照备份到 `backups/`。
   -随后将新安装包路径、版本元数据与备份路径封装为 `sdk/update.Staged` 传给宿主 `Installer`。
   - 宿主验收兼容与权限并接受安装后返回 `nil`，Core 状态转为 `handed_off`（此时不再允许重复触发升级；具体解压、替换、重启和失败回滚由宿主完成）。

> 如果设置了 `CheckInterval`（1 小时至 7 天），Core 会在后台定时检查新版并通过 `update.changed` SSE 通知界面，但**从不会未经确认自动下载替换宿主进程**。

---

## 管理 API 参考

全部路径以 `/api/v1` 为前缀，需携带管理 Bearer Token：

| 方法与路径 | 说明 |
| --- | --- |
| `GET /updates` | 查询当前更新功能是否可用、宿主版本、下载阶段、候选版本与备份文件名 |
| `POST /updates/check` | 立即触发一次版本检查（30 秒超时，不影响主服务运行） |
| `POST /updates/install` | 提交候选 `{ version, sha256 }` 开始后台下载并在备份后交接给宿主 |
