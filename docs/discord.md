# 接入 Discord 机器人

ShitBotUltra 内置 Discord 机器人支持，填 Bot Token 和 Application / Bot ID 就能连上频道、子区（Thread）和私信。

## 配置步骤

1. 打开 [Discord 开发者后台](https://discord.com/developers/applications) 创建或打开应用，在 Bot 页面记下 Bot Token 和纯数字的 Application / Bot ID。
2. 在 Bot 页面往下拉打开 `Message Content Intent`，然后点底部的 Save Changes 保存。不开这个开关机器人收不到聊天内容和指令。
3. 到 OAuth2 → URL Generator 勾选 `bot`，权限勾选 `View Channels`、`Send Messages`、`Send Messages in Threads`、`Attach Files`、`Read Message History`，打开生成的链接把机器人邀请进你的服务器。
4. 在网页后台“机器人适配器 → 新建连接”选 Discord，填 Bot ID 和 Token（接口地址留空即可）。
5. 保存后重启一次 ShitBotUltra，在目标频道发一条消息，再去“消息路由”下拉框选这个频道或子区。

## `config.yaml` 示例

```yaml
connections:
  - id: dc-main
    type: discord
    enabled: true
    endpoint: ''
    account_id: '123456789012345678'   # Bot / Application ID
    token: file:discord.token
    options:
      intents: 37377                   # 已包含频道与私信收发文字所需权限
      shard: [0, 1]                    # 单机保持 [0, 1]
```

## 注意事项

每个 Discord 机器人的绑定按 Bot ID 独立保存，不会和 QQ 绑定混在一起。因为 Discord 成员离开事件只区分整个服务器、不区分单个频道，路由的 `unbind_on_leave` 必须保持 `false`。

单条纯文字上限 2000 字符；图片支持 PNG、JPEG、GIF、WEBP，单张最大 10 MB。发送中途断网或接口报错时会标记结果未知，不会自动重发。
