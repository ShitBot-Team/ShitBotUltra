# 本地 JS 插件

可以把 JavaScript 小插件打成 ZIP 上传，用来加自定义群指令、联动事件或给图片模板提供数据。入门示例见仓库里的 [examples/plugins/hello](https://github.com/ShitBot-Team/ShitBotUltra/tree/main/examples/plugins/hello)。

上传后不会自动运行，要你在后台看清权限、勾选允许的群组/路由/节点并手动启用。插件跑在主程序内部（不是容器级隔离），只装信得过的来源。同时最多启用 32 个。

## 安装步骤

在网页后台“命令与扩展 → 本地插件”上传 ZIP（最大 64 MB），点开插件看申请的权限，勾选授权范围并填好配置，再点启用。要改设置、权限或换版本，先停用再重新启用。卸载时 `plugin-data/<插件ID>/` 里的数据默认会保留。

## 编写插件

ZIP 根目录直接放 `plugin.json`（见 [api/extensions/v1/README.md](../api/extensions/v1/README.md)）和单个打包好的 `.js` 文件，不要多套一层外层文件夹。里面跑的是同步 JS 引擎（Goja），没有 Node.js 的 `require`、文件读写、联网或 `setTimeout`，依赖要提前打进同一个 `.js`。

可导出的函数有 `exports.init(config)`、`exports.enable()`、`exports.disable()`、`exports.dispose()`、`exports.onEvent(event)`（支持 `message`、`node.connected`、`node.disconnected`、`player.joined`、`player.left`、`players.snapshot`）、`exports.onCommand(request)`、`exports.tick()` 和 `exports.providers`。全部回调要同步返回（返回 `Promise` 会被拒绝），单次限 5 秒，事件队列上限 64 条。

`ultra.call` 可用接口（需在 `plugin.json` 声明并在后台勾选授权）：

| 调用名 | 权限 | 说明 |
| --- | --- | --- |
| `bindings.list` | `bindings.read` | 查询已授权群组的绑定 |
| `bindings.add` / `bindings.remove` | `bindings.write` | 新增或移除绑定 |
| `players.list` | `players.read` | 读取在线/历史玩家 |
| `inventory.get` | `inventory.read` | 读取玩家最新背包快照 |
| `messages.send` | `messages.send` | 向已授权路由发消息（带图还需 `render.request`） |
| `game.request` | `game.<动作>` | 向已授权节点发动作（见 [Bridge v1](bridge-v1.md)） |
| `render.request` | `render.request` | 渲染图片模板并拿到临时 `resource_id` |
| `storage.get` / `storage.set` | `storage` | 插件专属键值存储（单键 64 KB，总计 256 KB） |

## 管理 API

路径前缀 `/api/v1`，需带 Bearer Token，改状态需带 `If-Match`：

| 请求 | 说明 |
| --- | --- |
| `GET` / `POST /plugins` | 列出插件 / 上传 ZIP（最大 64 MiB） |
| `GET /plugins/{id}` | 查看元信息、版本、授权与状态 |
| `POST /plugins/{id}/enable` | 传 `{ version_revision, grant, configuration }` 启用 |
| `POST /plugins/{id}/disable` | 停用正在运行的插件 |
| `DELETE /plugins/{id}` | 卸载插件包（需先停用；保留数据） |
| `POST /plugins/{id}/providers/{name}` | 调试并取得插件数据提供器输出的 JSON |
