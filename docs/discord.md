# Discord 机器人接入指南

Core 内置独立的 `discord` 适配器，基于 Discord Gateway v10 WebSocket 与 REST API v10 直接收发服务器频道、子区（Thread）与私信消息。

---

## 接入步骤

1. 打开 [Discord Developer Portal](https://discord.com/developers/applications) 创建或选择一个应用，进入 **Bot** 页面获取 **Bot Token** 与 **Application / Bot ID**（纯数字 Snowflake）。
2. 如需识别群聊聊天文本与 `/指令`，务必在 Bot 设置中开启 **Message Content Intent**（对应位值 `32768`）。
3. 在控制台 **机器人适配器 -> 新建连接**（或桌面端相应配置界面）选择 **Discord 机器人**：
   - **账号（Account ID）**：填入数字 Application / Bot ID。
   - **凭据（Token）**：粘贴 Bot Token（自动存为 `secrets/` 下的 `file:...` 引用）。
   - **API 来源**：默认留空自动使用 `https://discord.com`。
4. 保存配置并重启宿主；机器人在目标频道收到第一条消息后，即可在 **消息路由** 的活跃会话下拉框中直接选中对应频道 / 子区 ID。

示例配置（`config.yaml` 节选）：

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

---

## 使用特性与限制

- **会话与身份隔离**：统一使用 `platform: discord`、`scope: <Bot/Application ID>` 隔离每个机器人的绑定身份；会话 `kind` 区分普通频道 `channel`、子区 `thread` 与私信 `private`。
- **防误解绑保护**：Discord 成员离群事件仅带服务器（Guild）维度而非特定频道，为避免误伤跨频道成员，**Discord 路由禁止启用 `unbind_on_leave`**。
- **消息与图片能力**：支持纯文本（单条上限 2000 字符）、图片 URL Embed 与 PNG / JPEG / GIF / WEBP 上传（单张上限 10 MiB）；命令被动回复在 60 分钟 / 4096 条缓存期内关联原消息。发送遇到 HTTP 5xx 或传输中断时标记 `RESULT_UNKNOWN` 且不自动重发。
