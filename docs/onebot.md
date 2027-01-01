# 接入普通 QQ 群（OneBot v11）

如果你在用 NapCat、Lagrange、SnowLuma、LLBot 等 OneBot v11 协议端，按下面方式把 QQ 群接到 ShitBotUltra。不要把同一个机器人 QQ 号同时登在 ShitBotUltra 和 AstrBot 等其他机器人框架上，会掉线或重复回复。

## 配置步骤

1. 在 OneBot 协议端里开启正向 WebSocket 服务端（不是反向客户端），记下监听地址（如 `ws://127.0.0.1:3001`）和 Token。ShitBotUltra 会主动连过去并用请求头 `Authorization: Bearer <token>` 鉴权，不要在地址末尾拼 `?access_token=...`。
2. 在网页后台“连接与路由 → 机器人适配器 → 新建连接”选 OneBot v11，填入连接地址、机器人 QQ 号和相同的 Token。远程连接默认用 `wss://`。
3. 保存后重启一次 ShitBotUltra（命令行 `Ctrl+C` 再启动，桌面版从托盘右键退出再打开）。
4. 到“消息路由”新建路由，选刚才的连接，会话类型选 `group`，填数字 QQ 群号，勾选目标服务器节点，再按需开启聊天转发、命令和通知。

## `config.yaml` 示例

```yaml
connections:
  - id: main-bot
    type: onebot.v11
    enabled: true
    endpoint: ws://127.0.0.1:3001
    token: file:onebot.token           # secrets/onebot.token 里填协议端 Token
    account_id: '123456789'            # 机器人 QQ 号
    allow_insecure_remote: false

routes:
  - id: main-group
    connection_id: main-bot
    conversation:
      platform: qq.numeric
      scope: global
      kind: group
      id: '987654321'                  # 目标 QQ 群号
    node_ids: [survival]
    to_game: true
    to_bot: true
    commands: true
    notifications: true
    unbind_on_leave: false
    bot_prefix: '[游戏] '
    game_prefix: '[群聊] '
```

连不上时先确认协议端开的是正向 WebSocket 服务端、端口没被防火墙拦住、地址末尾没带 `?access_token=...`，以及两边 Token 是否一致。跨机部署如果确实只能在受信任内网走明文 `ws://`，再把该连接的 `allow_insecure_remote` 改为 `true`。

遇到 ShitBotUltra 自身的问题请到 [GitHub Issues](https://github.com/ShitBot-Team/ShitBotUltra/issues) 反馈，不要去第三方协议端群里问。
