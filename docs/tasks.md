# 定时任务

定时任务用来定期发群公告、游戏内广播或执行控制台命令，最多配置 128 个。可以在网页后台“命令与扩展 → 定时任务”里填写，也可以写进 `config.yaml` 的 `tasks` 数组，保存后重启一次生效。

## 配置示例

`route_id` 在后台“连接与路由 → 消息路由”查看，`node_id` 在“连接与路由 → 服务器管理”查看：

```yaml
tasks:
  - id: daily-notice
    name: 每日晚间提醒
    enabled: false          # 改好了改为 true
    schedule:
      kind: daily
      at: '20:00'
      timezone: Asia/Shanghai
    action:
      kind: bot.message
      route_id: main-group
      text: 欢迎来到服务器，请遵守群规。

  - id: game-notice
    name: 游戏内定时广播
    enabled: false
    schedule:
      kind: interval
      every_seconds: 3600
    action:
      kind: chat.send
      node_id: survival
      text: 输入 /help 查看服务器常用指令。

  - id: auto-save
    name: 定时存档
    enabled: false
    schedule:
      kind: interval
      every_seconds: 1800
    action:
      kind: command.execute
      node_id: survival
      text: save-all        # 开头不要写 /
```

`interval` 范围为 60 到 604800 秒（7 天），按固定时间网格对齐，比如 `3600` 固定在整点触发，重启不会偏移。`daily` 要写清 IANA 时区（如 `Asia/Shanghai`），程序自带时区表；停机期间错过的时刻开机后不会补发。

`action.kind` 有三种：`bot.message`（发群公告，需要机器人有主动发言权限）、`chat.send`（游戏广播）、`command.execute`（控制台命令，命令写进 `text:`，开头不要带 `/`）。名称上限 128 字节，`text` 为 1–2000 字节单行文本。

## 测试与执行记录

在后台可以点“立即执行”测试一次，不会影响下次定时，带 10 秒冷却。每个预定时刻最多尝试一次，上一次没跑完、队列满或延迟超过 30 秒会记为 `skipped`；断网不确定对方是否收到会记为 `unknown`，可以在执行记录里查看后再决定是否手动补发。历史记录最多保留 30 天或 10000 条，只存元数据和状态码，不存消息正文。

## 管理 API

路径前缀 `/api/v1`，需带 `Authorization: Bearer <admin_token>`：

| 请求 | 说明 |
| --- | --- |
| `GET /tasks` | 查看所有任务、下次执行时间和状态 |
| `POST /tasks/{id}/run` | 幂等触发一次已启用任务 |
| `GET /task-runs?task_id=...&limit=100&offset=0` | 分页查看历史记录 |
| `GET /task-runs/{id}` | 按 `request_id` 查询单次结果 |
