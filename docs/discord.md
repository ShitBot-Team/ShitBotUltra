# Discord 机器人适配器

2026-12-05：新增独立 `discord` 适配器（`internal/adapter/discord/`），使用 Bot Token 通过 Discord Gateway v10 WebSocket 与 REST API v10 收发频道、子区与私信消息。

## 接入配置

1. 在 [Discord Developer Portal](https://discord.com/developers/applications) 创建应用与机器人，复制 **Application / Bot ID**（数字 Snowflake）与 **Bot Token**。
2. 若需要接收并转发聊天正文与 `/命令`，需在后台启用 **Message Content Intent**（对应 Intent 位 `32768`）。
3. 在 WebUI“机器人适配器”或 Desktop“配置分区 -> 连接”中选择 **Discord 机器人** 协议卡片，填写数字应用 ID 并粘贴 Bot Token（自动保存至 `secrets/` 并在配置引用 `file:...`）。API Origin 留空默认使用 `https://discord.com`。

```yaml
connections:
  - id: dc-main
    type: discord
    enabled: true
    endpoint: ''
    account_id: '123456789012345678'
    token: file:discord.token
    options:
      intents: 37377 # GUILDS(1) | GUILD_MESSAGES(512) | DIRECT_MESSAGES(4096) | MESSAGE_CONTENT(32768)
      shard: [0, 1]
```

## 会话与能力边界

- 身份统一使用 `platform: discord`、`scope: <Bot/Application ID>`、`id: <Author User ID>`，与其他平台身份严格隔离。
- 会话 `kind` 区分 `channel`（频道）、`thread`（子区/线程）与 `private`（私信频道 ID）。
- 因 Discord 成员离群事件仅携带服务器 ID 而非单频道维度，路由禁止开启 `unbind_on_leave`。
- 支持纯文本（最长 2000 Unicode 字符）、图片 URL Embed 与 PNG/JPEG/GIF/WEBP 上传（最大 10 MiB），被动回复关联原消息且在 60 分钟有效期及 4096 条上限内验证，发送遇 HTTP 5xx 或传输中断返回 `ErrUnknownResult` 不自动重发。
