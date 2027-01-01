# 接入 QQ 官方机器人

ShitBotUltra 内置 QQ 官方机器人支持，不用另架转发程序，也不用公网域名。注意别把同一个 AppID 同时登录在 ShitBotUltra 和 AstrBot 等其他机器人程序上。

## 方式一：网页后台扫码创建

在网页后台“连接与路由 → 机器人适配器 → 新建连接”选 QQ 官方机器人（或首次启动的向导），点生成二维码用手机 QQ 扫码确认，AppID 和 AppSecret 会自动填好并保存到 `secrets/`。

受腾讯策略限制，扫码后还要用群主账号在手机 QQ 操作一次：机器人资料页 → 添加到群聊 → 群设置 → 机器人设置 → 设为「获取群内全部消息」并开启「允许机器人主动在群聊内发言」。

保存后重启一次 ShitBotUltra，去群里发一条消息，再到“消息路由”下拉框里选中这个群就行。

## 方式二：手动填写

到 [QQ 开放平台](https://q.qq.com/) 创建机器人应用，拿到 AppID 和 AppSecret（测试期间记得加测试成员或沙盒群）。在网页后台新建 QQ 官方机器人连接，账号填 AppID（不是普通 QQ 号），凭据填 AppSecret，接口地址默认留空即可，只有使用沙盒测试环境时才勾选沙盒开关。保存并重启，在目标群或频道 `@机器人` 发一句话，再到“消息路由”下拉框点选。

## `config.yaml` 示例

先把 AppSecret 写进 `secrets/qq-app-secret`（不要带多余换行）：

```yaml
connections:
  - id: official-bot
    type: qq.official
    enabled: true
    endpoint: ''
    account_id: '102000000'        # 换成你的 AppID
    token: file:qq-app-secret
    allow_insecure_remote: false
    options:
      sandbox: false
      intents: 33554432            # 只听群聊和单聊
      shard: [0, 1]                # 单机保持 [0, 1]

routes:
  - id: official-group
    connection_id: official-bot
    conversation:
      platform: qq.official
      scope: '102000000'           # 和上面的 AppID 相同
      kind: group
      id: '填网页后台下拉框里看到的 group_openid'
    node_ids: [survival]
    to_game: true
    to_bot: false                  # 确认允许主动发言后可改为 true
    commands: true
    notifications: false
    unbind_on_leave: false         # 保持 false
    bot_prefix: '[QQ] '
```

`group_openid` 不是数字群号，让群里发条消息后直接去网页后台下拉框里选最省事。

## 接频道时的 `intents`

默认 `33554432` 只接收群聊和单聊，避免申请没获批的权限被腾讯拒绝。需要接频道时，把对应值相加填入 `intents`：

| 消息类型 | 数值 | 路由 `platform` / `kind` |
| --- | --- | --- |
| QQ 群聊与单聊 | `33554432` | `qq.official` / `group` 或 `private` |
| 频道公开 `@机器人` 消息 | `1073741824` | `qq.channel` / `channel` |
| 私域频道全部消息 | `512` | `qq.channel` / `channel` |
| 频道私信 | `4096` | `qq.channel` / `private` |

## 常见限制

QQ 官方不保证推送普通成员退群事件，所以 `unbind_on_leave` 必须保持 `false`，以免误删绑定。

群里回复指令走被动回复；游戏聊天转发、进退服通知和定时公告属于主动推送，需要应用有对应权限并且群主在手机 QQ 里打开了允许机器人主动发言（然后把路由里的 `to_bot` / `notifications` 改成 `true`）。

群和单聊的被动回复窗口为 60 分钟（单聊通常每条最多回 4 次，群通常 5 次），频道为 5 分钟。图片直传上限群/单聊 5 MB，频道 16 MB（PNG / JPEG）。遇到断网或 5xx 报错时，程序会标记结果未知，不会自动补发重复文字。

连接失败时到后台看 `QQ_API_...` 或 `QQ_GATEWAY_...` 提示，常见原因就是 AppSecret 填错、应用状态异常，或 `intents` 勾了未获批的权限。详见 [QQ 开放平台文档](https://bot.q.qq.com/wiki/develop/api-v2/dev-prepare/interface-framework/api-use.html)。
