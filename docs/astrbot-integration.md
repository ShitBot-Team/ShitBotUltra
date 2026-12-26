# AstrBot 对接方案与 API 参考设计

本文档整理 **ShitBotUltra** 与 **AstrBot** 的对接思路、双方现有开放接口（均基于当前仓库源码与 `AstrBotDevs/AstrBot` 源码核对）、需要补齐的最小 API 缺口以及关键避坑点，供后续开发插件或扩展 API 时参考。

> **核心结论**：两边**不需要**重复实现对方已擅长的能力。推荐让 **AstrBot** 负责 AI Agent / 对话 / MCP / Skills / 多平台聊天入口（或作为 AI 后端），让 **ShitBotUltra** 始终作为 **Minecraft Bridge v1、登录门控、白名单、绑定、黑名单、背包/TPS 查询与图片渲染** 的唯一权威源。

---

## 1. 职责边界

| 能力 | 归属 | 原因 |
| --- | --- | --- |
| Minecraft 连接（Bridge v1）、登录门控、白名单、会话权威 | ShitBotUltra Core | 强一致状态、节点鉴权、防并发冲突都在 Core |
| 玩家绑定、黑名单、跨服群组策略、密码重置 | ShitBotUltra Core | SQL 存储与审计记录唯一来源 |
| 玩家列表、背包快照、TPS/MSPT/内存遥测 | ShitBotUltra Core | 直接来自游戏节点实时上报 |
| 图片模板渲染（`ChromeHeadlessShell` + 模板包） | ShitBotUltra Core | 渲染出 PNG/JPEG `resource_id` 即可复用 |
| LLM 对话、Agent、知识库、MCP、Skills、人格 | AstrBot | AstrBot 核心强项 |
| QQ / 微信 / 飞书 / 钉钉 / Discord 等多平台入口 | **二选一，不要两边同时登同一个机器人** | 避免同一 `AppID`/账号双端互踢或重复回复 |

---

## 2. 三种对接架构对比

```mermaid
flowchart LR
  subgraph PlanA["方案 A：AstrBot 作为主入口（推荐起步）"]
    QQ1["QQ / 其他聊天平台"] --> A1["AstrBot (+ SBU 插件)"]
    A1 -- "HTTP + WS /api/v1/*" --> S1["ShitBotUltra Core"]
    S1 -- "Bridge v1" --> MC1["Minecraft 服务器"]
  end

  subgraph PlanB["方案 B：ShitBotUltra 作为主入口"]
    QQ2["QQ / Discord / OneBot"] --> S2["ShitBotUltra Core"]
    S2 -- "POST /api/v1/chat 或 WS /chat/ws" --> A2["AstrBot Open API"]
    S2 -- "Bridge v1" --> MC2["Minecraft 服务器"]
  end
```

| 维度 | 方案 A：AstrBot 插件调用 SBU API | 方案 B：SBU 调用 AstrBot Open API | 方案 C：AstrBot 自定义 `Platform` 适配器 |
| --- | --- | --- | --- |
| **开发成本** | **最低**（写一个 AstrBot Python 插件即可） | 中（需在 SBU 加 Go 扩展/适配器或 JS 插件桥接） | 较高（需维护双边协议映射与事件转换） |
| **机器人托管** | 机器人挂在 AstrBot（可复用 AstrBot 全套插件生态） | 机器人挂在 SBU（可复用 SBU 路由、群组指令、QQ 扫码创建） | 机器人挂在 SBU，作为 AstrBot 的一个“平台”接入 |
| **AI 体验** | 原生支持流式、工具调用（LLM Tools）、人格、会话记忆 | 通过 `/api/v1/chat` 拿到文本/图片后再由 SBU 转发 | 几乎原生，但需自己映射 `AstrBotMessage` 与媒体链 |
| **事件推送** | 插件订阅 SBU `GET /api/v1/ws` 实时接收玩家上下线/绑定事件 | 需在 SBU 侧按需触发 AstrBot `/chat` | 双向消息流经统一事件队列 |
| **适用场景** | 已有 AstrBot、想给它加查服/绑定/白名单/渲染能力 | 已有 SBU 群服体系、只想“借用”AstrBot 的 AI 对话能力 | 想让 SBU 成为 AstrBot 的一个全功能标准消息平台 |

> **推荐路线**：先按 **方案 A** 做最小闭环（AstrBot 插件调用 SBU 的 HTTP/WS 接口），最快验证价值；之后如果希望机器人在 SBU 统一托管（含一键扫码创建 QQ 官方机器人），再补 **方案 B**（只需在 SBU 侧接 AstrBot 的 `/api/v1/chat` + `/api/v1/file`）。

---

## 3. AstrBot 现有开放接口速查（`AstrBotDevs/AstrBot`）

自 `v4.18.0` 起，AstrBot 提供基于 API Key 的 Open API（默认端口 `6185`）。
- 本地 OpenAPI JSON：`http://<host>:6185/api/v1/openapi.json`
- 本地交互式文档：`http://<host>:6185/api/v1/docs`
- 管理端创建路径：`设置 → OpenAPI → 创建 API Key`

### 3.1 认证与权限（Scopes）
请求头任选其一：
```http
Authorization: Bearer abk_xxx
# 或
X-API-Key: abk_xxx
```

WebSocket（`/api/v1/chat/ws`）额外支持查询参数 `api_key` / `key`，但**生产环境建议优先走请求头 `Authorization` 或 `X-API-Key`**，避免密钥进入访问日志。

常用 Scope（缺失时返回 `403 Insufficient API key scope`）：
- `chat`：调用 `/api/v1/chat`、`/api/v1/chat/sessions`、`/api/v1/chat/ws`
- `chat:admin`：显式允许 `username` 使用 AstrBot 已配置的管理员 ID（敏感权限，不会随父 scope 隐式授予）
- `im`：调用 `/api/v1/im/messages`、`/api/v1/im/bots`
- `file`：上传/下载附件 `/api/v1/file`
- `config` / `bot` / `provider`：配置与列表读取（`config` 自动包含 `bot` 和 `provider`）

### 3.2 核心端点

| 方法与路径 | Scope | 用途与注意点 |
| --- | --- | --- |
| `POST /api/v1/chat` | `chat` | 发送对话给 AstrBot Agent（支持工具/插件调用），**SSE 流式返回**；`username` 必填，`session_id` 可选（不传自动生成 UUID） |
| `WS /api/v1/chat/ws` | `chat` | 双向 WebSocket 对话桥接 |
| `GET /api/v1/chat/sessions` | `chat` | 分页查询指定 `username` 的会话 |
| `POST /api/v1/file` | `file` | 上传图片/音频/文件（`multipart/form-data`），返回 `attachment_id` |
| `GET /api/v1/file?attachment_id=...` | `file` | 下载已上传附件 |
| `POST /api/v1/im/messages` | `im` | 按 `umo`（如 `<platform_id>:GroupMessage:<group_id>`）主动发消息 |
| `GET /api/v1/im/bots` | `im` | 获取当前运行中的 bot/platform ID 列表 |

### 3.3 `message` 字段格式
`POST /api/v1/chat` 和 `POST /api/v1/im/messages` 都支持两种格式：
1. 纯文本字符串：`"message": "你好"`
2. 消息段数组：
```json
{
  "username": "sbu_qq_official_102030_user_xxx",
  "session_id": "sbu-group-main",
  "message": [
    { "type": "plain", "text": "帮我看看这张背包图" },
    { "type": "image", "attachment_id": "9a2f8c72-e7af-4c0e-b352-111111111111" }
  ],
  "enable_streaming": true
}
```
支持段类型：`plain`、`reply`、`image`、`record`、`file`、`video`。
- `reply` **仅适用于 `/api/v1/chat`**，不适用于 `POST /api/v1/im/messages`，且不能作为唯一内容段。
- 媒体必须先经 `POST /api/v1/file` 上传拿到 `attachment_id`（不能直接塞 SBU 内网 `resource_id`）。

### 3.4 主动推送（`POST /api/v1/im/messages`）示例
```json
{
  "umo": "qq_main:GroupMessage:YOUR_GROUP_OPENID",
  "message": [
    { "type": "plain", "text": "[Survival] 玩家 Steve 已上线" }
  ]
}
```
注意：`umo` 中的平台 ID 必须与 `GET /api/v1/im/bots` 返回的 running 实例 `id` 一致；如果对应平台未运行会直接返回 `Bot not found or not running for platform: ...`。

---

## 4. ShitBotUltra 现有开放接口速查

完整契约见 [api/admin/v1/openapi.yaml](../api/admin/v1/openapi.yaml)。

### 4.1 强制安全规则与请求头
所有 `/api/v1/*` 请求在鉴权之前都会依次校验：
1. `Host` 在监听地址 / `http.allowed_hosts` 允许列表中。
2. 若带 `Origin`，必须与当前协议 + `Host` 严格同源（服务端直连建议不带 `Origin`）。
3. **必须携带 `X-SBU-Client`（或 `sbu`）请求头**，格式匹配 `^sbu([-/][a-zA-Z0-9_.-]{1,32})?$`，例如：
   ```http
   X-SBU-Client: sbu-astrbot
   ```
4. 非本机回环访问必须携带 `Authorization: Bearer <token>`，且禁止继续使用默认口令 `admin123`。
5. JSON 请求体上限 3 MiB，且后端开启 `DisallowUnknownFields()`（**不能多传未定义字段**）。

### 4.2 面向 AstrBot 最常用的接口

| 方法与路径 | 用途 | 关键注意点 |
| --- | --- | --- |
| `GET /api/v1/status` | 健康检查、版本与运行状态 | 用于插件启动自检 |
| `GET /api/v1/dashboard` | 总览计数与网络摘要 | 适合做“服务器状态”命令 |
| `GET /api/v1/networks` | 网络/群组汇总（人数、在线、绑定数） | — |
| `GET /api/v1/groups` / `GET /api/v1/groups/{id}` | 服务器组列表与详情 | — |
| `GET /api/v1/players` | 在线/历史玩家列表 | 可作 LLM Tool 查询数据源 |
| `GET /api/v1/inventory` | 读取玩家最新背包快照 | 可搭配渲染模板出图 |
| `GET /api/v1/bindings` | 查询绑定列表 | 注意保留 `platform` + `scope` + `id` |
| `POST /api/v1/bindings` | 新增绑定/白名单 | 与 Core 校验规则完全一致 |
| `DELETE /api/v1/bindings/{network}/{name}` | 解绑 | 会触发相应网络策略 |
| `GET/POST /api/v1/groups/{id}/blacklist` | 查看/新增黑名单 | 删除为 `DELETE .../blacklist/{name}` |
| `POST /api/v1/nodes/{id}/actions` | 向游戏节点下发动作（发消息/踢人/执行命令/读背包/查 TPS/查权限/解析占位符） | 返回 `RESULT_UNKNOWN` 时**禁止自动重试**有副作用动作 |
| `POST /api/v1/renders` | 调用模板渲染图片，返回 `resource_id` | 需启用渲染浏览器 |
| `GET /api/v1/renders/resources/{id}` | 下载渲染出的 PNG/JPEG 字节流 | 再经 `POST /api/v1/file` 传给 AstrBot 或本地发送 |
| `POST /api/v1/ws/ticket` → `GET /api/v1/ws` | 获取一次性票据并建立实时事件 WebSocket | 不要把 Bearer Token 塞进 WS URL |
| `GET /api/v1/events` | SSE 事件流（备选） | 同样需经过请求头鉴权 |
| `POST /api/v1/password-resets` | 触发玩家密码重置 | 高敏感操作，建议单独授权/二次确认 |
| `POST /api/v1/groups/{id}/commands/simulate` | 模拟群命令执行 | 同组诊断接口为 `GET /api/v1/groups/{id}/commands/diagnose` |

> **如果要通过 Go 内嵌宿主扩展 SBU**：也可以在自定义 Go 宿主里通过 `runtime.Options.AdapterFactories` 注册自定义 `adapter.Adapter`（接口见 [sdk/adapter/adapter.go](../sdk/adapter/adapter.go)），但不能覆盖保留名 `onebot.v11`、`qq.official`、`discord`。注意 SBU 内置的 Goja JS 插件（见 [plugins.md](./plugins.md)）**不提供全局网络请求对象**，因此不要指望在 Goja 插件里直接 `fetch` AstrBot。

---

## 5. 未来建议在 ShitBotUltra 补齐的最小 API（缺口清单）

当前 SBU 的 `/api/v1/*` 是**全权限管理员接口**，如果长期对接 AstrBot，建议按优先级补齐以下能力：

1. **P0 · 受限作用域的集成 API Key（Scoped Token）**
   - 现状：只有单一 `secrets/admin.token`，一旦交给外部插件，插件拥有改配置、删库、重置密码等全部权限。
   - 建议：增加类似 AstrBot 的 `API Key + Scopes`（例如 `players.read`、`bindings.read/write`、`inventory.read`、`render.request`、`node.action:chat.send`、`events.read`），至少允许按 `network_id` 限制作用域，防止 AI 误调危险接口。
2. **P1 · AI Tool 友好的聚合只读接口（可选）**
   - 例如 `GET /api/v1/networks/{id}/summary`（一次返回在线人数、TPS/MSPT、节点连接状态、绑定统计），减少插件多次往返和 LLM context 体积。
3. **P1 · 出站 Webhook 事件推送（可选）**
   - 现状：外部系统只能主动连 `GET /api/v1/ws` 或 `GET /api/v1/events`。
   - 建议：如果未来有跨公网异步通知需求，可增加带 HMAC-SHA256 签名的出站 Webhook（投递 `player.joined`、`player.left`、`node.connected/disconnected`、`bindings.changed`），并复用仓库现有的公网 IP SSRF 防护与有界重试队列。
4. **P2 · SBU 内置 `astrbot` 桥接适配器 / 路由动作（方案 B）**
   - 若希望“QQ 官方机器人仍在 SBU 扫码托管，但未命中群命令的闲聊/AI 指令转发给 AstrBot”，可以在 SBU 侧新增一个轻量 AstrBot HTTP/WS 客户端（配 `endpoint`、`api_key_ref`、`username_prefix`、`session_strategy`），将聊天转发至 `POST /api/v1/chat`，把返回的文本与附件（下载后转本地图片）按原 `ReplyTo` 被动回复回去。

---

## 6. 关键避坑清单

1. **不要双边同时登录同一个机器人**
   - 同一个 QQ 官方机器人 `AppID/AppSecret` 或同一个 OneBot 协议端不要同时挂在 SBU 和 AstrBot 上，否则会导致重复回复、心跳互相挤掉线或限流。
2. **严格隔离多平台身份（`platform` + `scope` + `id`）**
   - 绝对不要把 `qq.official` 的 `openid` 和 OneBot 的数字 QQ 号混成同一个字段或互相覆盖。
   - 映射 AstrBot 的 `username` 时，建议带命名空间前缀，例如：`sbu:<platform>:<scope>:<user_id>`（并做字符合法性归一化），避免不同平台同 ID 撞车。
3. **谨防 AstrBot `chat:admin` 提权拦截**
   - 仅含 `chat` scope 的 API Key 如果传入的 `username` 命中 AstrBot 的 `admins_id`，会被 AstrBot 拒绝；给玩家对话调用时不要给 `chat:admin`，也不要允许玩家自由指定 `username`。
4. **QQ 官方机器人回复限制与群全量消息**
   - 被动回复需保留 `ReplyTo` / `msg_id`（有时效与 `msg_seq` 限制）；主动推送受群主在手机 QQ 开启「允许机器人主动在群聊内发言」限制。
   - 不要对 `qq.official` / `discord` 开启 `unbind_on_leave`。
5. **副作用动作不要盲目重试**
   - 对 `POST /api/v1/nodes/{id}/actions`（尤其是 `command.execute`、`player.kick`），若超时或返回 `RESULT_UNKNOWN`，不要在插件/AI 重试逻辑里自动重发。
6. **密钥与网络边界**
   - 不要把 `admin.token` 或 `abk_xxx` 写死进插件源码、配置文件或 URL 参数。
   - SBU 若仅监听本机回环（`127.0.0.1`），跨机部署的 AstrBot 无法直接访问；需在 SBU 开启局域网/公网监听（并替换默认 `admin123`、建议上 HTTPS 反向代理）。
   - 调用 SBU `PATCH /api/v1/config/sections` 等修改操作时记得携带 `If-Match`（ETag），并在 AstrBot 侧做好请求超时（例如查状态 5s、渲染 30s、对话 SSE 60s+）。

---

## 7. 方案 A 最小开发示例骨架（AstrBot Python 插件思路）

以下仅展示协议调用方式（不含完整 AstrBot 插件样板）：

```python
import httpx

class ShitBotUltraClient:
    def __init__(self, base_url: str, token: str):
        self.base_url = base_url.rstrip("/")
        self.client = httpx.AsyncClient(
            timeout=10.0,
            headers={
                "Authorization": f"Bearer {token}",
                "X-SBU-Client": "sbu-astrbot",
                "Accept": "application/json",
            },
        )

    async def get_status(self) -> dict:
        r = await self.client.get(f"{self.base_url}/api/v1/status")
        r.raise_for_status()
        return r.json()

    async def list_players(self) -> dict:
        r = await self.client.get(f"{self.base_url}/api/v1/players")
        r.raise_for_status()
        return r.json()

    async def execute_node_action(self, node_id: str, action_type: str, payload: dict) -> dict:
        # 严格只传 OpenAPI 允许的字段，DisallowUnknownFields 开启
        r = await self.client.post(
            f"{self.base_url}/api/v1/nodes/{node_id}/actions",
            json={"type": action_type, "payload": payload},
        )
        r.raise_for_status()
        return r.json()

    async def render_and_download(self, body: dict) -> bytes:
        res = await self.client.post(f"{self.base_url}/api/v1/renders", json=body)
        res.raise_for_status()
        resource_id = res.json()["resource_id"]
        img = await self.client.get(f"{self.base_url}/api/v1/renders/resources/{resource_id}")
        img.raise_for_status()
        return img.content
```

> 实际接入前，请先核对 `ShitBotUltra/api/admin/v1/openapi.yaml` 中 `POST /api/v1/nodes/{id}/actions`、`POST /api/v1/renders` 与 `POST /api/v1/bindings` 的精确请求体字段（因为服务端开启 `DisallowUnknownFields()`）。

---

## 8. 建议落地顺序（MVP → 进阶）

1. **MVP（1–2 天）**：在 AstrBot 写插件接入 SBU 只读接口（`/status`、`/dashboard`、`/players`、`/inventory`、`/bindings`），同时把它们注册为 LLM Tools（可先只读，零风险）。
2. **第二步**：接入 `POST /api/v1/ws/ticket` → `GET /api/v1/ws`，监听 `player.joined` / `player.left` / `node.disconnected`，通过 AstrBot 自身事件/主动发送推到指定群聊。
3. **第三步**：接入绑定写入（`/bindings`）、图片渲染（`/renders` → 下载图片直接发）以及受限指令动作（`chat.send` / `tps.read`），同时在 SBU 补齐 **Scoped API Key（P0）** 后再开放管理类动作（`command.execute`、`player.kick`）。
4. **第四步（按需）**：若希望机器人在 SBU 统一托管并借用 AstrBot 的 AI 对话，再实现方案 B（SBU → `POST /api/v1/chat` + `POST /api/v1/file`）。
