# Bridge v1 接入规范

Minecraft 服务端（Paper、Folia、Velocity、Bungee 等）通过 `/bridge/v1` WebSocket 协议与 Core 双向通信。公开 Go 类型定义在 [api/bridge/v1/types.go](../api/bridge/v1/types.go)，JSON 结构校验定义在 [api/bridge/v1/envelope.schema.json](../api/bridge/v1/envelope.schema.json)。

---

## 连接建立与断点恢复

1. **握手鉴权**：游戏插件连接 `ws(s)://<host>/bridge/v1`，Header 需携带 `X-SBU-Client: sbu-...`、`Authorization: Bearer <node_token>` 与 `X-SBU-Node-ID: <node_id>`（请勿发送浏览器 `Origin` Header，不开启 WebSocket 压缩）。Core 会先校验 `X-SBU-Client` 与信封中的 `sbu` 字段格式合法性，再执行令牌与节点鉴权及下一步处理。同一 `node_id` 同一时间仅允许一个活动会话，重复连接会返回 HTTP 409。
2. **发送 `hello`**：连接成功后 10 秒内发送 `kind=control`、`type=hello`、`sequence=0` 且带 `sbu` 字段的信封。节点 ID、`network_id`、`server_id` 必须与 Core 配置匹配；`boot_id` 每次开服重新生成，同一进程内断线重连保持不变。建议同时附带 `mc_api_version`、`min_protocol_version`、`max_protocol_version`、`protocol_versions` 与 `features` 字段供 Core 进行版本展示与兼容性判定。
3. **接收 `welcome` / `handshake.rejected` 与状态同步**：
   - 兼容时，Core 返回 `welcome`，其中除心跳规则（默认 20 秒发送一次 WebSocket Ping，10 秒无回应断开）、单条消息上限（默认 3 MiB）、持久化事件游标与 `snapshot_required` 标记外，还会携带 `core_version`、`min_protocol_version`、`max_protocol_version`、`features` 及 `compatibility`（`latest` / `compatible` / `outdated` / `ahead` / `incompatible`）。若客户端低于最新但仍兼容，会话正常运行并提示 `outdated`（可更新）。
   - 若协议主版本或 `mc_api_version` 低于 Core 最低兼容要求（例如 Core 做了破坏性更新），Core 会在鉴权通过后返回 `kind=control`、`type=handshake.rejected`（携带 `error.code=INCOMPATIBLE_VERSION`、`compatibility` 及 `update_url`）并以 WebSocket `1008` 关闭连接；同时在管理界面与 `NodeStatus` 中保留最近一次被拒绝节点的版本信息与“不适配 · 需更新”提示。
   - **序号规则**：收发双方向各自维护严格递增的 `sequence`（`1` 到 `2^53-1`），重启或重连新事件必须高于 `resume_sequence`。
   - **权威节点快照**：配置为 `session_authority: true` 的节点在每次连接后必须优先上报一次最新的全服 `players.snapshot`，使 Core 以真实在线状态为基准恢复。
4. **确认语义（`ack`）**：Core 将事件写入游标后返回 `ack`；已确认过的游标事件不会重复处理。`ack` 表示 Core 已受理落盘，不代表外部聊天平台已确认送达。队列满时，请求返回 `BUSY`，事件则会触发 `event.rejected` 并断开连接以便客户端重连对账。

---

## 版本兼容性与后续演进规范

兼容策略集中维护在 [api/bridge/v1/compat.go](../api/bridge/v1/compat.go)，协议编解码适配入口位于 [internal/gateway/minecraft/protocol_adapter.go](../internal/gateway/minecraft/protocol_adapter.go)：

- **新增非破坏性功能**（可选字段、新事件、新能力）：保持 `MinProtocolVersion` 不变，按需更新 `LatestMCAPIVersion` 与 `KnownFeatures`；旧版 MC API 可继续正常运行并显示 `outdated`（可更新）。
- **破坏性更新**（旧版客户端无法继续安全通信）：提高 `Version` 与 `MinProtocolVersion`（和/或 `MinCompatibleMCAPIVersion`），必要时将 `AllowLegacyWithoutMCAPIVersion` 设为 `false`。旧版客户端会被结构化拒绝并提示更新。
- **双协议过渡期**（如同时兼容 v1 与 v2）：在 `protocol_adapter.go` 中注册 `v2ProtocolAdapter`，保留 `MinProtocolVersion = 1`，将 `Version` 与 `MaxProtocolVersion` 提升为 `2`。

---

## 消息类型一览

| 方向 / Kind | Type | 用途与主要规则 |
| --- | --- | --- |
| 游戏 → Core（Request） | `login.authorize` | 传入 `{ player }` 核验登录白名单与绑定状态，返回放行结果或验证码 |
| 游戏 → Core（Request） | `binding.get` | 传入 `{ name }` 查询玩家基础绑定状态（不泄露社交账号密钥） |
| 游戏 → Core（Event） | `players.snapshot` | 仅限权威节点上报当前全服在线玩家（上限 10000 人） |
| 游戏 → Core（Event） | `player.joined` / `player.left` | 仅限权威节点上报单名玩家进退服事件 |
| 游戏 → Core（Event） | `inventory.snapshot` | 玩家当前背包 JSON 数据（`format_version: 1`，单条最大 2 MiB） |
| 游戏 → Core（Event） | `chat.message` | 服内聊天转发（UTF-8 上限 16000 字节；含 `origin_id` 的回声消息不二次转发） |
| 游戏 → Core（Event） | `server.telemetry` | 可选节点遥测主动上报事件（Payload 同 `ServerPerformance`：含 `tps`、`mspt`、`online_players`、`max_players`、JVM 内存及可选 `cpu_percent` / `system_used_memory_bytes` / `system_total_memory_bytes`） |
| 游戏 → Core（Event） | `server.ready` | 服务端就绪通知（同一 `boot_id` 至多发送一次通知） |
| Core → 游戏（Request） | `chat.send` | 向游戏端广播群消息，务必回填或忽略自带 `origin_id` 防止群服死循环 |
| Core → 游戏（Request） | `player.kick` | 解绑或管理员动作触发踢出玩家 |
| Core → 游戏（Request） | `command.execute` | 执行配置的控制台指令 |
| Core → 游戏（Request） | `inventory.read` | 按需采集指定玩家的即时背包快照 |
| Core → 游戏（Request） | `tps.read` | 查询服务器真实 `tps` / `mspt` / 内存与可选 `cpu_percent` 统计（代理端无法测量时 `tps` 置 `null`）；Core 亦会每 15 秒周期性采样已授权 `tps.read` 的在线节点 |
| Core → 游戏（Request） | `permission.check` / `placeholder.resolve` | 校验玩家权限节点（`{ player, permission, node }` → `{ player, permission, allowed, source }`）与解析占位符文本（`{ player, text }` → `{ player, text, result }`） |
| Core → 游戏（Request） | `password.reset` / `password.change` | 重置或修改玩家在登录插件（如 AuthMe 等）中的密码，可选 `require_force_change` 强制下次登录改密（返回 `accepted`、`plugin`、`force_change_applied`）。Core 默认采用 `execution_mode: bridge` 直接转发给子服：未指定 `target_node_id` 时优先路由至玩家当前在线且具备对应精确能力的子服节点，其次优先非代理后端子服（避开 `velocity`/`bungee`/`waterfall`）；子服插件建议参考 EasyBot 的 AuthMe API 流程（`isRegistered` → `changePassword` → 在线且要求强制改密时 `forceLogout`），切勿向控制台或日志输出明文密码 |

---

## 请求期限、线程安全与 `RESULT_UNKNOWN`

- **时效控制**：每个 Request 都携带 `request_id`、`deadline` 与 `timeout_ms`（1–30000 ms）；Core 向游戏端下发动作的默认预算上限为 15 秒（每节点至多积压 64 条待确认动作）。
- **主线程与幂等去重**：游戏端必须依据 Core 附带的 `idempotency_key` 在有界时间窗口内去重，并在对应平台允许的主线程/区域线程上安全执行指令或踢人操作。
- **不模糊篡改执行结果**：发出请求后遇到断连、超时或协议错包时返回 `RESULT_UNKNOWN`，**不要自动重试，也不要直接当成“未执行”处理**。所有玩家名与 UUID 必须满足所在网络设置的 `identity_mode`（`online`/`forwarded` 必须带标准 UUID）。
