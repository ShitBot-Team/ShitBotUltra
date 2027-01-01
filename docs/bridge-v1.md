# Bridge v1 游戏连接协议

本文给自研 Minecraft 插件或协议客户端的开发者看，说明服务端如何通过 `/bridge/v1` WebSocket 与 Core 通信。定义文件见 [types.go](../api/bridge/v1/types.go)、[envelope.schema.json](../api/bridge/v1/envelope.schema.json) 和 [compat.go](../api/bridge/v1/compat.go)。

## 建立连接

连接 `ws(s)://<host>/bridge/v1`，请求头带上 `X-SBU-Client: sbu-...`、`Authorization: Bearer <node_token>` 和 `X-SBU-Node-ID: <node_id>`。不要带浏览器 `Origin` 头，关闭 WebSocket 压缩。同一 `node_id` 只允许一条活动连接，重复连接返回 HTTP 409。

连接后 10 秒内发送 `hello`（`boot_id` 每次开服重新生成，断线重连保持不变）：

```json
{
  "sbu": "sbu-bridge-v1",
  "protocol_version": 1,
  "kind": "control",
  "type": "hello",
  "sequence": 0,
  "payload": {
    "node_id": "survival",
    "network_id": "main",
    "server_id": "survival",
    "boot_id": "boot-unique-id",
    "identity_mode": "offline",
    "mc_api_version": "0.2.0-SNAPSHOT",
    "min_protocol_version": 1,
    "max_protocol_version": 1,
    "protocol_versions": [1],
    "features": ["server.telemetry"],
    "capabilities": ["chat.send", "player.kick", "tps.read"]
  }
}
```

兼容时 Core 返回 `welcome`，包含心跳间隔（默认 20 秒 ping、10 秒超时）、单包上限（默认 3 MiB）、事件游标、`snapshot_required` 和兼容结论（`latest` / `compatible` / `outdated` / `ahead` / `incompatible`）。版本过旧不兼容时返回 `handshake.rejected`（`INCOMPATIBLE_VERSION`，附 `update_url`）并以 WebSocket `1008` 关闭。

收发两边各自维护递增 `sequence`（`1` 到 `2^53-1`）。`session_authority: true` 的节点每次连上后要先上报全服 `players.snapshot`。Core 写入游标后返回 `ack`（重复事件不重处理）；注意 `ack` 只代表 Core 已落盘受理，不代表外部群聊已送达。队列满时请求返回 `BUSY`，事件会触发 `event.rejected` 并断开重连。

## 消息类型

| 方向 / `kind` | `type` | 说明 |
| --- | --- | --- |
| 游戏 → Core（`request`） | `login.authorize` | 传 `{ "player": { "name": "Steve", "mode": "offline" } }`，返回放行或验证码 |
| 游戏 → Core（`request`） | `binding.get` | 传 `{ "name": "Steve" }` 查基础绑定状态 |
| 游戏 → Core（`event`） | `players.snapshot` | 仅权威节点：全服在线玩家（上限 10000） |
| 游戏 → Core（`event`） | `player.joined` / `player.left` | 仅权威节点：玩家进退服 |
| 游戏 → Core（`event`） | `inventory.snapshot` | 背包 JSON（`format_version: 1`，上限 2 MiB） |
| 游戏 → Core（`event`） | `chat.message` | 服内聊天（UTF-8 上限 16000 字节；含 `origin_id` 的回声不二次转发） |
| 游戏 → Core（`event`） | `server.telemetry` | 主动上报 TPS / MSPT / 人数 / JVM 与系统内存 / CPU |
| 游戏 → Core（`event`） | `server.ready` | 开服就绪（同 `boot_id` 至多一次） |
| Core → 游戏（`request`） | `chat.send` | 向游戏广播群消息（忽略自带 `origin_id` 防死循环） |
| Core → 游戏（`request`） | `player.kick` | 踢出玩家 |
| Core → 游戏（`request`） | `command.execute` | 执行控制台命令 |
| Core → 游戏（`request`） | `inventory.read` | 即时采集玩家背包 |
| Core → 游戏（`request`） | `tps.read` | 查询 TPS / MSPT / 内存 / CPU（代理端测不了填 `null`） |
| Core → 游戏（`request`） | `permission.check` / `placeholder.resolve` | 校验权限节点 / 解析占位符 |
| Core → 游戏（`request`） | `password.reset` / `password.change` | 改登录插件密码（Core `execution_mode` 可选 `bridge` / `auto` / `command`，默认 `bridge` 优先发给玩家所在子服；不要把明文密码打进日志或命令行） |

最小 `request` 信封示例：

```json
{
  "sbu": "sbu-bridge-v1",
  "protocol_version": 1,
  "kind": "request",
  "type": "login.authorize",
  "sequence": 1,
  "request_id": "req-001",
  "timeout_ms": 3000,
  "deadline": "2027-01-01T00:00:03Z",
  "payload": {
    "player": { "name": "Steve", "mode": "offline" }
  }
}
```

## 超时、线程与 `RESULT_UNKNOWN`

每个 Request 带 `request_id`、`deadline` 和 `timeout_ms`（1–30000 ms）；Core 下发动作默认上限 15 秒，每节点最多积压 64 条。游戏端按 `idempotency_key`（防重复执行唯一键）去重，并切回主线程或区域线程执行。发出后遇断线、超时或回包损坏统一报 `RESULT_UNKNOWN`，不要自动重试。玩家名与 UUID 必须满足群组的 `identity_mode`（`online` / `forwarded` 需带标准 UUID）。

## 协议演进（Core 维护者）

规则集中在 [compat.go](../api/bridge/v1/compat.go) 和 [protocol_adapter.go](../internal/gateway/minecraft/protocol_adapter.go)：非破坏性新增保持 `MinProtocolVersion` 不变并更新 `LatestMCAPIVersion` / `KnownFeatures`；破坏性更新提高 `Version`、`MinProtocolVersion`（和/或 `MinCompatibleMCAPIVersion`），必要时设 `AllowLegacyWithoutMCAPIVersion = false`；双协议过渡时在 `protocol_adapter.go` 注册 `v2ProtocolAdapter`。
