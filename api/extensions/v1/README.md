# 本地 JS 插件格式规范（v1）

定义 ShitBotUltra 本地 JavaScript 插件的清单和运行时契约（`sdk/extension.APIVersion == 1`），安装和使用见 [docs/plugins.md](../../../docs/plugins.md)。

打包格式为 ZIP（最大 64 MiB，最多 2048 个条目，禁止软链接和 Windows 保留名）。直接选中文件压缩到根目录（不要多套一层外层文件夹），需含 `plugin.json`（见 [plugin.manifest.schema.json](plugin.manifest.schema.json)）和单个打包好的 `.js` 入口（无 Node.js `require`、文件读写、联网或 `setTimeout`）。

## 最小示例

`plugin.json`：

```json
{
  "api_version": 1,
  "id": "example.hello",
  "name": "问候示例",
  "version": "1.0.0",
  "author": "ShitBot Team",
  "license": "AGPL-3.0-only",
  "entry": "main.js",
  "capabilities": ["commands"],
  "commands": [
    { "name": "hello", "arguments": [], "roles": ["member"], "require_binding": false, "cooldown_seconds": 5 }
  ],
  "config_schema": {
    "type": "object",
    "properties": { "greeting": { "type": "string", "maxLength": 128 } },
    "additionalProperties": false
  }
}
```

`main.js`：

```js
let greeting = '你好';
exports.init = function (config) {
  greeting = config.greeting || '你好';
};
exports.onCommand = function (request) {
  return greeting + '，' + request.actor.display_name + '！';
};
```

完整目录见 [examples/plugins/hello](../../../examples/plugins/hello)。

## 可导出钩子

- `exports.init(config)`：接收管理员填写的配置
- `exports.enable()` / `exports.disable()` / `exports.dispose()`：启停销毁（单次限 5 秒）
- `exports.onEvent(event)`：监听 `message`、`node.connected`、`node.disconnected`、`player.joined`、`player.left`、`players.snapshot`（需 `events`）
- `exports.onCommand(request)`：处理群指令，返回纯文本、消息对象或 `null`（需 `commands`）
- `exports.tick()`：定时回调（需 `timers` 且 `tick_seconds > 0`）
- `exports.providers`：给图片模板提供同步 JSON 数据的对象映射（如 `exports.providers = { myData: (req) => ({ ... }) }`，需 `render.provider`）

## `ultra.call(method, request)`

需同时在 `plugin.json` 声明并由管理员在后台勾选授权范围：

| 调用名 | 权限 | 说明 |
| --- | --- | --- |
| `bindings.list` | `bindings.read` | 查询已授权群组的绑定 |
| `bindings.add` / `bindings.remove` | `bindings.write` | 按 Core 规则增删绑定 |
| `players.list` | `players.read` | 查询玩家快照 |
| `inventory.get` | `inventory.read` | 读取最新背包快照 |
| `messages.send` | `messages.send` | 向已授权路由发消息（带图片还需 `render.request`） |
| `game.request` | `game.<动作>` | 下发节点动作（字段见 [Bridge v1](../../../docs/bridge-v1.md)） |
| `render.request` | `render.request` | 渲染图片并拿到临时 `resource_id` |
| `storage.get` / `storage.set` | `storage` | 插件专属 KV 存储（单键 64 KiB，总计 256 KiB） |
