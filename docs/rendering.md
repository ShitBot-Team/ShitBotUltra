# 图片渲染与模板

在群里发 `/online`、`/profile`、`/inventory` 或 `/tps` 时，ShitBotUltra 可以把网页模板渲染成 PNG / JPEG 图片卡片。没装浏览器时会自动回纯文字，不影响查服。

## 配置浏览器

最省事的是在网页后台“核心设置 → 渲染配置”直接下载 `ChromeHeadlessShell`：国内选 `npmmirror`，海外选 `official`，也可以填自定义 HTTPS 压缩包链接。下载完成后会自动解压到 `data/browsers/chrome-headless-shell/`，测试通过后直接生效，不用重启。

如果机器上已经装好了 Chrome 或 Chromium，也可以在同一个页面填上可执行文件路径，点探测通过后保存启用。

平台注意点：

- 一键下载覆盖 Windows（x64 / x86）、Linux x64 和 macOS（Intel / Apple 芯片）；Linux ARM64 需要自己装系统 Chromium / Chrome 再填路径。
- 精简 Linux 或 Docker 里出图变方块字时，安装中文字体（如 Noto CJK / 思源黑体）和 `fontconfig`。
- 为了安全，程序不会关闭 Chromium 沙盒，运行环境需要允许带沙盒启动（Ubuntu 24.04+ 或受限容器需启用 user namespaces）。

## 模板

内置 4 套模板：`baizhou.online`（在线列表）、`baizhou.profile`（玩家资料）、`baizhou.performance`（性能监控）和 `ultra.inventory`（背包）。前 3 套改编自 BaiZhouziYou 的 [EasyBot Image Templates](https://github.com/BaizhouziYou/easybot-image-templates)。

在“命令与扩展 → 图片模板”可以上传自定义 ZIP（直接选中文件压缩，不要多套一层外层文件夹；根目录要有 `template.json` 和 HTML 入口，见[模板规范](../api/templates/v1/README.md)），也可以在线改草稿、预览深浅色、发布新版本或回滚。

渲染时禁止访问外网，字体、图片和脚本都要打包进模板里。生成好的图片只在内存保留 10 分钟（上限 128 张 / 256 MB）。

## 管理 API

路径前缀 `/api/v1`，需带 `Authorization: Bearer <admin_token>`：

| 请求 | 说明 |
| --- | --- |
| `GET /rendering` | 查看渲染状态、生效浏览器路径和版本、内置数据提供器 |
| `GET` / `DELETE /rendering/browser` | 查看下载进度 / 卸载已下载的浏览器并清掉配置 |
| `GET /rendering/browser/versions?source=...` | 查询 `npmmirror` 或 `official` 可用版本 |
| `POST /rendering/browser/download` | 后台下载 `ChromeHeadlessShell` |
| `POST /rendering/browser/cancel` | 取消下载任务 |
| `POST /rendering/browser/probe` | 探测指定或已下载浏览器 |
| `POST /rendering/browser/apply` | 携带 `If-Match` 写入浏览器路径并热启用 |
| `GET` / `POST /templates` | 列出模板 / 上传模板 ZIP（最大 64 MiB） |
| `GET /templates/{id}` | 获取模板详情、版本列表和 ETag |
| `GET /templates/{id}/files?revision=...` | 列出某版本文件清单 |
| `GET /templates/{id}/file?revision=...&path=...` | 读取 UTF-8 文本文件 |
| `PUT /templates/{id}/draft` | 携带 `If-Match` 和 `base_revision` 更新草稿 |
| `PUT /templates/{id}/defaults` | 保存默认主题 / CSS / 语言 |
| `POST /templates/{id}/publish` | 发布指定版本（选旧版本即回滚） |
| `POST /templates/{id}/restore` | 将内置模板恢复为默认版本 |
| `POST /rendering/providers/{id}` | 读取 `core.online` / `core.profile` / `core.inventory` / `core.performance` 数据 |
| `POST /renders` | 按 `sdk/render.Request` 出图，返回 `resource_id` |
| `GET /renders/resources/{id}` | 下载 PNG / JPEG |
