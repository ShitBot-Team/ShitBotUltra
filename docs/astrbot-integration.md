# AstrBot 对接方案

本文整理 ShitBotUltra 和 AstrBot 的分工、三种对接架构以及双方接口要点，供开发者参考。如果只是想直接安装现成插件，去看 [astrbot_plugin_shitbotultra README](https://github.com/ShitBot-Team/astrbot_plugin_shitbotultra)。

原则很简单：ShitBotUltra 负责 Minecraft 连接、登录门控、白名单、绑定、黑名单、背包/TPS 与图片渲染，AstrBot 负责 AI 对话、LLM Tools、知识库与人设。不要把同一个机器人账号或 QQ 官方 AppID 同时登录在两边。

## 三种对接架构

```mermaid
flowchart LR
  subgraph PlanA["方案 A：AstrBot 插件调 SBU（已实现）"]
    QQ1["QQ / 其他平台"] --> A1["AstrBot + SBU 插件"]
    A1 -- "HTTP + WS /api/v1/*" --> S1["ShitBotUltra Core"]
    S1 -- "Bridge v1" --> MC1["Minecraft 服务器"]
  end

  subgraph PlanB["方案 B：SBU 调 AstrBot Open API"]
    QQ2["QQ / Discord / OneBot"] --> S2["ShitBotUltra Core"]
    S2 -- "POST /api/v1/chat" --> A2["AstrBot Open API"]
    S2 -- "Bridge v1" --> MC2["Minecraft 服务器"]
  end

  subgraph PlanC["方案 C：AstrBot 自定义 Platform"]
    QQ3["QQ / Discord / OneBot"] --> S3["ShitBotUltra Core"]
    S3 <-- "双向协议映射" --> A3["AstrBot Platform 适配器"]
    S3 -- "Bridge v1" --> MC3["Minecraft 服务器"]
  end
```

| 方案 | 机器人挂在哪 | 现状与场景 |
| --- | --- | --- |
| 方案 A | AstrBot | 已实现（[astrbot_plugin_shitbotultra](https://github.com/ShitBot-Team/astrbot_plugin_shitbotultra)），已有 AstrBot 时直接用 |
| 方案 B | ShitBotUltra | 按需实现，想用 SBU 扫码创建 QQ 官方机器人并把闲聊转给 AstrBot |
| 方案 C | ShitBotUltra | 维护成本较高，要把 SBU 包装成 AstrBot 原生消息平台 |

## AstrBot Open API 速查（v4.18.0+）

默认端口 `6185`，本地文档 `http://<host>:6185/api/v1/docs`，在“设置 → OpenAPI → 创建 API Key”获取密钥。认证使用 `Authorization: Bearer abk_xxx` 或 `X-API-Key: abk_xxx`（不要放进 URL）。

常用 Scope 有 `chat`（对话/会话）、`chat:admin`（敏感，允许使用管理员 ID，不要给普通玩家）、`im`（主动发消息）、`file`（附件）、`config` / `bot` / `provider`。

核心接口：`POST /api/v1/chat`（SSE 流式对话）、`WS /api/v1/chat/ws`（双向对话）、`GET /api/v1/chat/sessions`、`POST /api/v1/file` 与 `GET /api/v1/file?attachment_id=...`（发图前要先上传拿到 `attachment_id`，不能直接填 SBU 的 `resource_id`）、`POST /api/v1/im/messages` 与 `GET /api/v1/im/bots`（按 `umo` 如 `qq_main:GroupMessage:YOUR_GROUP_OPENID` 主动发消息）。`message` 支持字符串或段数组（`plain`、`reply`、`image`、`record`、`file`、`video`，其中 `reply` 仅限 `/api/v1/chat`）。

## ShitBotUltra 管理 API 速查

完整定义见 [api/admin/v1/openapi.yaml](../api/admin/v1/openapi.yaml)。请求需满足四条规则：`Host` 在监听地址或 `http.allowed_hosts` 中（带 `Origin` 时须同源）；必带 `X-SBU-Client`（或 `sbu`）请求头，匹配 `^sbu([-/][a-zA-Z0-9_.-]{1,32})?$`（如 `sbu-astrbot`）；非本机访问必带 `Authorization: Bearer <token>` 且不能用默认口令 `admin123`；JSON 请求体上限 3 MiB 且开启 `DisallowUnknownFields()`。

| 接口 | 说明 |
| --- | --- |
| `GET /api/v1/status`、`GET /api/v1/dashboard` | 自检与总览 |
| `GET /api/v1/networks`、`GET /api/v1/groups` | 群组与在线汇总 |
| `GET /api/v1/players`、`GET /api/v1/inventory` | 玩家与背包快照 |
| `GET/POST /api/v1/bindings`、`DELETE /api/v1/bindings/{network}/{name}` | 绑定管理（保留 `platform` + `scope` + `id`） |
| `GET/POST /api/v1/groups/{id}/blacklist` | 黑名单（删除走 `DELETE .../blacklist/{name}`） |
| `POST /api/v1/nodes/{id}/actions` | 节点动作（遇 `RESULT_UNKNOWN` 别自动重试副作用动作） |
| `POST /api/v1/renders` → `GET /api/v1/renders/resources/{id}` | 渲染并下载图片 |
| `POST /api/v1/ws/ticket` → `GET /api/v1/ws` | 一次性票据订阅事件 WS（备选 `GET /api/v1/events` SSE） |
| `POST /api/v1/password-resets` | 触发密码重置（高敏感） |
| `POST /api/v1/groups/{id}/commands/simulate`、`GET .../diagnose` | 模拟/诊断群命令 |

扩展 Go 宿主可用 `runtime.Options.AdapterFactories`（勿覆盖保留名 `onebot.v11`、`qq.official`、`discord`）；内置 Goja JS 插件不能发起外网请求。

## 注意点与后续规划

同一机器人不要两边同时登录，多平台用户 ID 用命名空间隔离（如 `sbu:<platform>:<scope>:<user_id>`），别给普通玩家对话开 `chat:admin`，QQ 官方和 Discord 保持 `unbind_on_leave: false`。`command.execute` / `player.kick` 超时返回 `RESULT_UNKNOWN` 时不要自动重发。改配置带 `If-Match`（ETag），跨机部署换掉 `admin123` 并配 HTTPS。

后续可按顺序补：P0 受限作用域 API Key（Scoped Token）；P1 聚合只读接口和 HMAC 出站 Webhook；P2 内置 AstrBot 桥接（方案 B）。

## 最小 Python 调用示例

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
        # 字段须严格对照 api/admin/v1/openapi.yaml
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
