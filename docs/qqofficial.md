# QQ 官方机器人接入指南

Core 原生集成 `qq.official` 适配器，使用 **AppID + AppSecret** 直接连接 QQ 官方 WebSocket Gateway 收发群聊、单聊（C2C）、文字子频道与频道私信，不需要部署外置转发服务或暴露 Webhook 公网回调。

---

## 接入步骤

1. 在 [QQ 开放平台](https://q.qq.com/) 创建机器人应用，获取 **AppID** 与 **AppSecret**，确认已在后台开启群 / 单聊 / 频道权限并允许 WebSocket 连接。
2. 打开 WebUI **机器人适配器 -> 新建连接**（选择 **QQ 官方机器人**）：
   - **账号（Account ID）**：填写应用 AppID。
   - **凭据（Token）**：粘贴 AppSecret（控制台会自动保存至 `secrets/` 并在 `config.yaml` 中引用 `file:...`；不要将 AppSecret 填入 `options`）。
   - **API 来源**：默认留空自动匹配 `https://api.bot.qq.com`；勾选沙盒环境时默认指向 `https://sandbox.api.sgroup.qq.com`。
3. 保存连接后**重启宿主**，然后在目标群或频道内 `@机器人` 发一条测试消息，再回到 **消息路由** 即可在“最近观察到的会话”下拉框里直接选用平台返回的 OpenID / 频道 ID（官方接口不支持填普通数字 QQ 群号）。

示例配置（`config.yaml` 节选）：

```yaml
connections:
  - id: official-bot
    type: qq.official
    enabled: true
    endpoint: ''
    account_id: '102000000'
    token: file:qq-app-secret
    allow_insecure_remote: false
    options:
      sandbox: false
      intents: 33554432   # 仅订阅已获批的群与单聊权限（1 << 25）
      shard: [0, 1]

routes:
  - id: official-group
    connection_id: official-bot
    conversation:
      platform: qq.official
      scope: '102000000'
      kind: group
      id: '从最近活跃会话选择的 group_openid'
    node_ids: [survival]
    to_game: true
    to_bot: false
    commands: true
    notifications: false
    unbind_on_leave: false
    bot_prefix: '[QQ] '
    game_prefix: '[MC] '
```

---

## Intents 位掩码速查

默认 `intents` 仅开启 **群聊与单聊**（`33554432`），避免因申请未授权的事件位导致整条 WebSocket 连接被官方拒绝。需要接入频道时可按位或（`OR`）或相加叠加：

| 场景 | Intent 位值 | 对应平台 / Scope | 会话 `kind` 与 ID 来源 |
| --- | --- | --- | --- |
| QQ 群聊 & C2C 单聊 | `33554432` (`1 << 25`) | `qq.official` / AppID | 群 `group` (`group_openid`) · 单聊 `private` (`author.id`) |
| 频道公开 `@机器人` 消息 | `1073741824` (`1 << 30`) | `qq.channel` / AppID | 频道 `channel` (`channel_id`) |
| 私域频道全量消息 | `512` (`1 << 9`) | `qq.channel` / AppID | 频道 `channel` (`channel_id`) |
| 频道私信 | `4096` (`1 << 12`) | `qq.channel` / AppID | 私信 `private` (事件内私信会话 ID) |

---

## 平台规则与常见注意事项

- **身份与权限隔离**：官方适配器严格取 `author.id` 识别用户，按 AppID 隔离作用域，不会与 OneBot 数字 QQ 号隐式合并。由于官方群/频道不提供可靠的普通成员退群事件，**QQ 官方路由必须保持 `unbind_on_leave: false`**，以免出现误解绑。
- **被动回复与主动推送**：Core 对命令（含插件回复与图片结果）始终携带原消息 `ReplyTo` 并自动递增平台 `msg_seq`，无需人工维护序号；游戏聊天转发、进退服通知和定时任务属于主动消息（`to_bot` / `notifications`），是否成功发送取决于你应用实际获批的主动消息配额。
- **时效与图片限制**：按 QQ 开放平台规范，群与单聊被动回复窗口为 60 分钟（单聊单条通常最多回复 4 次、群通常 5 次），频道为 5 分钟；本地图片直传上限分别为群/C2C 5 MiB、频道 16 MiB（支持 PNG / JPEG）。遇到网络中断或平台 5xx 返回 `RESULT_UNKNOWN` 时 Core 不会自动补发重复文字。
- **断线排查参考**：若控制台出现不可恢复错误码（例如无权限 Intent 或应用封禁/下架），连接状态会保持 `failed` 并展示脱敏诊断码（如 `QQ_API_<code>_HTTP_<status>`、`QQ_GATEWAY_<code>`），请核对开放平台权限后重启宿主。

参考规范：[QQ 开放平台官方文档](https://bot.q.qq.com/wiki/develop/api-v2/dev-prepare/interface-framework/api-use.html)
