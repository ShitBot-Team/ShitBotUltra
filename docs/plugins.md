# JavaScript 本地插件指南

Core 内置基于 Goja 的 JavaScript 运行引擎，支持把逻辑扩展打成 ZIP 上传安装，用来实现自定义群聊指令、事件响应或定时逻辑。你可以在 [examples/plugins/hello](../examples/plugins/hello) 找到一个可直接打包体验的入门示例。

> 上传插件包不会自动执行代码。只有在管理员明确启用并逐项勾选能力、作用域网络、路由和节点后，插件才会运行；同一时刻最多允许启用 32 个插件。插件运行在 Core 进程内部（每次同步调用限 5 秒、事件队列上限 64 条），请只安装你信任来源的插件代码。

---

## 插件目录结构与生命周期

将包含 `plugin.json`（`api_version: 1`，结构见 `sdk/extension.Manifest`）与单个入口 `.js` 文件的内容打包到 ZIP 根目录。常用依赖建议打包进单入口脚本——引擎不提供 Node.js 的 `require`、文件系统或全局网络对象。

插件可导出的标准钩子：
- `exports.init(config)` / `exports.enable()` / `exports.disable()` / `exports.dispose()`：初始化、启停与销毁回调
- `exports.onEvent(event)`：响应订阅的事件（支持 `message`、`node.connected`、`node.disconnected`、`player.joined`、`player.left`、`players.snapshot`）
- `exports.onCommand(request)`：处理自定义群聊命令，可直接返回文本、统一消息对象或 `null`
- `exports.tick()`：按声明周期触发的轻量定时回调
- `exports.providers`：导出供图片模板预览或渲染使用的数据提供器

所有回调均为同步返回值（返回 `Promise` 会被拒绝）。当在 `onCommand` 中回复触发命令的同一会话时，Core 会自动关联原消息 `message_id` 进行被动回复；如果发送包含渲染图片的消息（`{ type: "image", resource_id }`），需同时授予 `render.request` 权限，且总图片大小遵循各平台适配器上限。

---

## 宿主能力接口（`ultra.call`）

| 调用方法 | 所需权限 | 说明与范围 |
| --- | --- | --- |
| `bindings.list` | `bindings.read` | 查询已授权网络的玩家绑定 |
| `bindings.add` / `bindings.remove` | `bindings.write` | 按 Core 统一规则新增或移除绑定 |
| `players.list` | `players.read` | 读取已授权网络的在线/历史玩家列表 |
| `inventory.get` | `inventory.read` | 读取指定玩家的最新背包快照 |
| `messages.send` | `messages.send` | 向已授权路由发送消息；附带图片需额外授予 `render.request` |
| `game.request` | `game.<动作类型>` | 向已授权且拥有对应能力的游戏节点下发动作 |
| `render.request` | `render.request` | 调用模板与自定义数据渲染图片并获取 `resource_id` |
| `storage.get` / `storage.set` | `storage` | 读写插件专属键值对存储（单键 64 KiB、总计 256 KiB） |

修改插件配置、权限或切换版本时，请先在控制台停用旧版本，再持最新 ETag 启用。卸载插件包默认保留 `plugin-data/<id>/` 下的持久数据，避免误操作丢数。

---

## 管理 API 参考

全部路径以 `/api/v1` 为前缀，需携带管理 Bearer Token；修改状态的请求均需通过 `If-Match` 携带插件状态 ETag：

| 方法与路径 | 说明 |
| --- | --- |
| `GET` / `POST /plugins` | 列出已安装插件 / 上传插件 ZIP（最大 64 MiB） |
| `GET /plugins/{id}` | 查看插件元信息、版本清单、授权配置与运行状态 |
| `POST /plugins/{id}/enable` | 传入 `{ version_revision, grant, configuration }` 启用插件 |
| `POST /plugins/{id}/disable` | 停用正在运行的插件并回收执行器 |
| `DELETE /plugins/{id}` | 卸载插件包（必须先停用；保留本地 KV 数据） |
| `POST /plugins/{id}/providers/{name}` | 调试并获取指定插件数据提供器的 JSON 输出 |
