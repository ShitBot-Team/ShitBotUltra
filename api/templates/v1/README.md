# 图片模板格式规范（v1）

定义 ShitBotUltra HTML/CSS 图片模板清单与运行时契约（`sdk/render.APIVersion == 1`），配置和使用见 [docs/rendering.md](../../../docs/rendering.md)。

打包格式为 ZIP（最大 64 MiB，最多 2048 个条目，禁止软链接）。直接选中文件压缩到根目录（不要多套一层外层文件夹），需含 `template.json`（见 [template.manifest.schema.json](template.manifest.schema.json)）和本地 `.html` 入口。总像素（`width * height * scale * scale`）上限为 `32,000,000`。

## 最小示例

`template.json`：

```json
{
  "api_version": 1,
  "id": "example.card",
  "name": "示例卡片",
  "version": "1.0.0",
  "entry": "index.html",
  "viewport": { "width": 800, "height": 420, "scale": 2 }
}
```

`index.html`：

```html
<!doctype html>
<html>
  <body>
    <h1 id="title">加载中…</h1>
    <script>
      const data = ultra.context.data || {};
      document.getElementById('title').textContent = data.network_id || 'Hello';
      ultra.ready();
    </script>
  </body>
</html>
```

精确字段以 `template.manifest.schema.json` 为准，内置示例可在 `internal/rendering/builtin/templates/` 中参考。

## 沙盒与页面变量

页面只通过本机一次性地址（`127.0.0.1:0/<nonce>/`）加载。禁止外网请求（`http://`、`https://`、`ws://` 等）、iframe 和 Worker；允许内联 `<script>` 和 `<style>`。字体、图片、CSS 和 JS 要打包进 ZIP 或写成 `data:` URI。

完整 CSP：`sandbox allow-scripts allow-same-origin; default-src 'self' data: blob:; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'none'; frame-src 'none'; worker-src 'none'; object-src 'none'`。

脚本执行前会冻结注入 `globalThis.ultra`（直接写 `ultra` 即可）：`ultra.context.data`（来自 `core.online`、`core.profile`、`core.inventory`、`core.performance`、插件或 `/api/v1/renders`）、`ultra.context.theme`、`ultra.context.locale`（默认 `zh-CN`）、`ultra.context.template`、`ultra.context.version`。排版完成后必须调用一次 `ultra.ready()`，Core 等待字体、图片与两帧绘制完毕后再截图。
