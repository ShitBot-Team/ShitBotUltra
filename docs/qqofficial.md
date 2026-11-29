# QQ 官方机器人

2026-11-29：新增独立 `qq.official` 适配器，使用 AppID / AppSecret 获取应用 AccessToken，经官方 WebSocket Gateway 接收事件。只做源码与协议静态审查，按维护者要求未编译、运行测试或连接真实机器人。

## 接入

1. 在 [QQ 开放平台](https://q.qq.com/)创建机器人，取得 **AppID** 和 **AppSecret**，申请所需群聊、单聊或频道权限，并确认该应用允许 WebSocket 接入。此版本接收方式是 WebSocket，没有 Webhook 回调地址。
2. 在控制台“配置与凭据”创建凭据，如 `qq-app-secret`，内容填写 AppSecret。连接配置只保存 `file:qq-app-secret` 或 `env:QQ_APP_SECRET` 引用。不要填写已废弃的机器人 Token，不要把 AppSecret 写入 `options`。
3. 在“机器人适配器”新增 QQ 官方连接，账号填写 **AppID**。API 地址留空自动使用 `https://api.bot.qq.com`；沙盒开关启用时默认 `https://sandbox.api.sgroup.qq.com`。它是 HTTPS API 地址，不是 OneBot WebSocket 地址。自定义 HTTPS API 来源应由管理员信任；访问凭据只向固定官方接口请求，API 请求会向该来源发送 AccessToken。
4. 配置路由的会话 ID 为事件里的群 OpenID / 用户 ID / 子频道 ID，不能填写数字 QQ 号或群号。保存连接和路由后重启 Core 宿主生效。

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
      intents: 33554432
      shard: [0, 1]

routes:
  - id: official-group
    connection_id: official-bot
    conversation:
      platform: qq.official
      scope: '102000000'
      kind: group
      id: '事件中的group_openid'
    node_ids: [survival]
    to_game: true
    to_bot: false
    commands: true
    notifications: false
    unbind_on_leave: false
    bot_prefix: '[QQ] '
    game_prefix: '[MC] '
```

上例引用的 `survival` 必须是已有 Minecraft 节点。`to_bot` / `notifications` 可按需要开启，发送成功仍取决于平台主动消息权限、接收方设置和配额。

## 事件与身份

| 场景 | 事件 | Platform | Scope | 会话 Kind / ID |
| --- | --- | --- | --- | --- |
| QQ 群聊 | `GROUP_AT_MESSAGE_CREATE`、有权限时的 `GROUP_MESSAGE_CREATE` | `qq.official` | AppID | `group` / `group_openid` |
| QQ 单聊 | `C2C_MESSAGE_CREATE` | `qq.official` | AppID | `private` / `author.id` |
| 频道子频道 | `AT_MESSAGE_CREATE`、私域全量 `MESSAGE_CREATE` | `qq.channel` | AppID | `channel` / `channel_id` |
| 频道私信 | `DIRECT_MESSAGE_CREATE` | `qq.channel` | AppID | `private` / 事件中的 `guild_id`，即私信会话 ID |

发送者唯一身份只取 **`author.id`**。不取 `member_openid`、`user_openid` 或 `union_openid`，不与 OneBot 的 `qq.numeric/global` 自动合并。缺少 `author.id` 的旧格式事件会被拒绝，不能静默生成另一种身份。QQ 群/C2C 与频道的用户 ID 也分开保存。

群内显示名优先 `member_nickname`，再用 `username`；频道使用 `member.nick`，缺少昵称时显示 ID。群 `member_role` 的 `owner` 对应 `owner/moderator/member`，`admin` 对应 `moderator/member`，其他情况仅 `member`。频道按已知系统角色识别创建者、管理员和子频道管理员，不因未知自定义角色升级权限。

新官方群消息通常已去掉机器人提及；适配器额外清理正文开头匹配当前机器人 ID 的 `<@...>` / `<@!...>`。官方群被动回复由平台处理提及，插件提供的同一发送者提及段会省略，文本中的原始提及语法也会清理，避免重复显示。

`Event.ID` 用于业务去重；存在 `message_scene.ext` 的 `msg_idx` 或 `msg_seq` 时，使用原消息 ID 加该区分项的稳定摘要。`Event.MessageID` 保留原 `d.id`；回复通过 `Event.ReplyID()` 取得原生消息 ID，不把摘要发给 QQ API。场景的 `auth_token` 不进入标准事件或管理日志。

## 订阅选项

| Options 字段 | 默认值 | 作用 |
| --- | --- | --- |
| `sandbox` | `false` | API 地址留空时选择沙盒来源 |
| `intents` | `33554432`，`1 << 25` | 群聊和 C2C；仅订阅应用已获授权的事件 |
| `shard` | `[0, 1]` | `[分片编号, 总分片数]`；编号从 0 开始，必须小于总数 |

频道 @ 消息位是 `1073741824`（`1 << 30`），频道私信位是 `4096`（`1 << 12`），私域频道全量消息位是 `512`（`1 << 9`）。多个位相加或按位或合并。默认只请求群/C2C 权限，避免因多申请未授权 Intent 导致整条连接失败。群全量事件仍属于群/C2C 的订阅位，但需要开发者后台另行开启相应接收权限。

多分片部署必须运行完整分片集合，并按平台连接配额部署；一个连接只消费其配置分片，不会自动冒充其他分片。选项严格拒绝未知字段和无效分片范围。

## 发送与失败处理

- 文本、单张 PNG/JPEG 与被动回复经过同一适配器。群/C2C 图片先请求 `/files` 并明确 `srv_send_msg: false`，得到 `file_info` 后才发送一次富媒体消息；本地图片直接上传上限为 **5 MiB**。频道支持图片 URL 或 `file_image` multipart 上传，本地上限 **16 MiB**。超过上限或不支持的格式会返回明确错误，不私自外传到图片托管站。
- Core 的命令、图片和插件命令回复显式携带原消息 `ReplyTo`。适配器保存最多 4096 个有期限的回复上下文，核对会话及原消息，原生 `msg_seq` 在同一消息下原子递增。未提供 `ReplyTo` 的游戏转发、通知和定时任务按**主动消息**发送，不借用最近收到的消息伪装回复。
- 按 2026-11 官方文档，群/C2C 被动回复有效期为 **60 分钟**，频道/频道私信为 **5 分钟**。单聊一条消息通常最多回复 4 次，群通常 5 次；满足特定开发者群管理条件的群为 50 次。平台决定实际权限与次数；适配器不假定每位普通群主都获得 50 次额度。
- 本版本提供标准文本和一张图片，不实现 Markdown、交互按钮、流式输出、视频/语音/文件、大文件分片上传、撤回或跨会话私聊回复群消息。官方群/C2C 的任意其他成员提及会返回不支持；频道支持同应用频道身份的提及。
- 发送使用有界并发、HTTP 超时与响应体限额。收到 HTTP 429 后按 `Retry-After` 暂停新发送；错误码公开数字，不输出响应正文、消息场景令牌、AppSecret 或 AccessToken。
- 消息发送不自动重试。POST 之后发生传输中断、无法解码成功响应或服务端 5xx 时返回 `ErrUnknownResult`，Core 不继续补发替代文字，以免图片其实已送达后又重复发送。只有在图片渲染尚未进入适配器时，Core 才自动降级为文字。

访问凭据在有效期内复用，在接近到期的官方轮换窗口刷新；刷新任务与 WebSocket 心跳分开管理。网关按 Hello 周期发送带最新已接收序列的心跳，检查 ACK；断线按指数退避和随机抖动重连，通过 Session / Seq 恢复事件。接收端队列忙时保留已接受的游标并重新连接，由平台决定能否补发。

`4008` / `4009` 关闭保留 Resume；`4006` / `4007` 和 `4900` 至 `4913` 清除会话后重新 Identify。无效协议、分片、Intent、无权限 Intent、下架或封禁等明确不可重试关闭码保留 `failed` 状态，管理员修改配置/权限后重启。管理页显示 `QQ_API_<code>_HTTP_<status>`、`QQ_GATEWAY_<code>`、`QQ_HEARTBEAT_TIMEOUT` 等脱敏诊断。

官方群/C2C 没有可供本实现可靠使用的普通成员退群事件。`GROUP_DEL_ROBOT` 只表示机器人离群，`FRIEND_DEL` 只表示好友关系变化；频道成员事件也不能据其 `guild_id` 推断具体子频道路由。因此不声明 `member.events`，官方连接路由必须关闭 `unbind_on_leave`，不会误删整群绑定。

## 协议核对来源

本实现独立编写，没有引入腾讯 SDK 代码或新运行依赖。2026-11-29 核对的主要依据：

- [接口调用与鉴权](https://bot.q.qq.com/wiki/develop/api-v2/dev-prepare/interface-framework/api-use.html)、[事件订阅与通知](https://bot.q.qq.com/wiki/develop/api-v2/dev-prepare/interface-framework/event-emit.html)
- [群 @ 消息与 author.id / member_role](https://bot.q.qq.com/wiki/develop/api-v2/autogen/event/group_at_message_create.html)、[群全量消息](https://bot.q.qq.com/wiki/develop/api-v2/autogen/event/group_message_create.html)、[单聊事件](https://bot.q.qq.com/wiki/develop/api-v2/autogen/event/c2c_message_create.html)
- [消息收发概述与当前时效规则](https://bot.q.qq.com/wiki/develop/api-v2/server-inter/message/overview.html)、[发送群聊消息](https://bot.q.qq.com/wiki/develop/api-v2/autogen/api/v2_groups_group_openid_messages.post.html)、[发送单聊消息](https://bot.q.qq.com/wiki/develop/api-v2/autogen/api/v2_users_user_openid_messages.post.html)
- [群文件上传](https://bot.q.qq.com/wiki/develop/api-v2/autogen/api/v2_groups_group_openid_files.post.html)、[单聊文件上传](https://bot.q.qq.com/wiki/develop/api-v2/autogen/api/v2_users_user_openid_files.post.html)、[频道消息发送](https://bot.q.qq.com/wiki/develop/api-v2/server-inter/channel/message/send.html)
- [腾讯官方 botgo](https://github.com/tencent-connect/botgo)，阅读基线 `fe31c0dfe469001e0f783d2f07e7de7bd08b403f`，用于对照鉴权、Intent、发送结构和生命周期。旧 SDK 的历史域名不覆盖当前官方文档的新地址。
- [腾讯官方 Node SDK](https://github.com/tencent-connect/qqbot-nodejs)，阅读基线 `68ff9c547927b46a25f3776194bc160753c99ede`，核对新版 Identify / Resume 均使用 `QQBot ACCESS_TOKEN`，并识别 API 的 `code` / `err_code` 错误字段。

上述资料用于静态协议核对，不表示应用已经获批权限或完成真实环境验收。维护者仍需在自己的机器人上确认群/C2C/频道身份、权限、收发、重连和图片效果。
