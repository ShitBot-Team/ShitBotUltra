# 图片渲染与模板系统

ShitBotUltra Core 通过托管独立 Chromium 进程把 HTML/CSS 模板渲染为 PNG / JPEG 图片，用于群聊中的 `/online`、`/profile`、`/inventory`、`/tps` 及自定义插件卡片。如果尚未配置浏览器，命令会自动安全降级为文字回复。

> 每个渲染任务运行在受控并发队列与独立页面实例中，不向模板脚本暴露文件系统或管理凭据。出于安全考虑，Core 不会自动关闭 Chromium Sandbox，运行账户与系统环境需支持启动带 sandbox 的无头浏览器。

---

## 快速配置浏览器（推荐一键下载）

你可以通过以下两种方式启用图片渲染：

1. **WebUI 一键托管下载（推荐）**：进入 **系统与维护 -> 渲染配置**，选择数据源（`npmmirror` 国内镜像、`official` Chrome for Testing 官方源或自定义 HTTPS ZIP 直链）与版本，点击下载即可自动完成压缩包校验、解压至 `data/browsers/chrome-headless-shell/`、CDP `Browser.getVersion()` 探测并热生效，无需手动配置版本号或重启进程。
2. **使用本机已有浏览器**：填写本机 Chrome / Chromium 可执行文件路径后，使用探测按钮获取精确 `product/version`（例如 `HeadlessChrome/...` 或 `Chrome/...`），保存应用即可生效。手工编辑 `config.yaml` 时同样必须保证路径与 `browser_version` 完全匹配。

> 平台说明：Chrome for Testing 官方源提供 Windows（`win64` / `win32`）、Linux `amd64`（`linux64`）与 macOS（`mac-x64` / `mac-arm64`）托管构建；**Linux `arm64`** 请安装系统 Chromium / Chrome 并配置 `browser_path`。无头 Linux 服务器 / 容器运行渲染时，需确保系统已安装 Chromium 依赖的共享库与中文字体包（如 Noto CJK / 思源黑体）及 `fontconfig`；Ubuntu 24.04+ 或受限容器环境还需支持 Chromium sandbox user namespaces。

---

## 内置与自定义模板

- 内置开箱模板包含在线玩家列表、玩家统计资料卡与服务器性能监控模板（适配自 [EasyBot Image Templates](https://github.com/BaizhouziYou/easybot-image-templates)，保留源码声明见 [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md)）。
- 支持在 **图片模板** 页面上传自定义模板 ZIP（根目录须含 `template.json` 与 HTML 入口），支持在线修改草稿、预览样式（明暗主题 / 自定义 CSS / 语言）、版本发布与一键回滚。
- 模板页面通过全局 `ultra.context` 接收数据并在排版完毕后调用 `ultra.ready()`；为防止意外外联与阻塞，外网资源建议直接内嵌或随模板包打包。
- 渲染结果在本地内存中暂存 10 分钟（上限 128 张 / 256 MiB），适合即时转发与预览，不作永久存储。

---

## 管理 API 参考

所有路径以 `/api/v1` 为前缀，需携带管理 Bearer Token：

| 方法与路径 | 说明 |
| --- | --- |
| `GET /rendering` | 查看渲染状态、当前生效浏览器路径与版本，以及内置数据提供器 |
| `GET` / `DELETE /rendering/browser` | 查看当前下载状态 / 卸载托管 ChromeHeadlessShell 并清理配置 |
| `GET /rendering/browser/versions?source=...` | 查询 `npmmirror` 或 `official` 源适用于本机平台的版本列表 |
| `POST /rendering/browser/download` | 异步下载 ChromeHeadlessShell 并可选自动应用（可通过顶部任务中心追踪进度） |
| `POST /rendering/browser/cancel` | 取消正在进行的浏览器下载任务 |
| `POST /rendering/browser/probe` | 对指定或托管路径执行 CDP `Browser.getVersion()` 探测 |
| `POST /rendering/browser/apply` | 携带 `If-Match` 将探测通过的路径与版本写入 `config.yaml` 并热更新渲染器 |
| `GET` / `POST /templates` | 列出模板 / 上传模板 ZIP（最大 64 MiB） |
| `GET /templates/{id}` | 获取模板详情、内容版本列表及 ETag |
| `GET /templates/{id}/files?revision=...` | 列出指定内容版本的文件清单 |
| `GET /templates/{id}/file?revision=...&path=...` | 读取 UTF-8 文本文件内容 |
| `PUT /templates/{id}/draft` | 基于 `If-Match` 与 `base_revision` 更新文件草稿 |
| `PUT /templates/{id}/defaults` | 保存模板默认 `theme` / `css` / `locale` |
| `POST /templates/{id}/publish` | 发布指定内容版本（支持选旧版本回滚） |
| `POST /templates/{id}/restore` | 将内置模板恢复为随包发布的最新版本 |
| `POST /rendering/providers/{id}` | 查询 `core.online` / `core.profile` / `core.inventory` / `core.performance` 数据 |
| `POST /renders` | 按 `sdk/render.Request` 执行渲染并获取 `resource_id` |
| `GET /renders/resources/{id}` | 下载已渲染的 PNG / JPEG 图像 |
