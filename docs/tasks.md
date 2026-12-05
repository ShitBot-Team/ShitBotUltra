# 定时任务指南

Core 内置轻量级定时任务调度器，可以按固定秒数间隔或指定每日时间自动向群聊发送公告、在游戏内广播提示或执行游戏节点命令（最多可配置 128 个任务）。

> 如果只需要控制插件内部逻辑的周期轮询，可以使用插件自己的 `tick()`；针对跨群通知和服内动作的任务推荐直接配置在 `config.yaml` 的 `tasks` 中，方便在 WebUI 统一查看调度时间与历史执行结果。

---

## 配置示例

在 `config.yaml` 的 `tasks` 数组中添加条目（或在 WebUI **命令与扩展 -> 定时任务** 可视化配置，保存后重启生效）：

```yaml
tasks:
  - id: daily-notice
    name: 每日晚间提醒
    enabled: false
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
```

### 字段与调度规则

- **`interval` 模式**：间隔范围 `60–604800` 秒，按 Unix Epoch 对齐触发（例如 `3600` 秒会在每个整点触发），重启不会打乱原有整点节奏。
- **`daily` 模式**：必须明确写 IANA 时区名（如 `Asia/Shanghai`），Core 已内置标准时区数据库，精简容器或 Windows 也可精确触发，不依赖系统本地时区设置；停机期间错过的历史时刻不会在开机后补发。
- **动作类型**：
  - `bot.message`：通过指定 `route_id` 主动向机器人会话发送纯文本消息（要求对应连接已启用）。
  - `chat.send` / `command.execute`：向对应 `node_id` 广播游戏内聊天或运行控制台命令（要求节点配置允许该动作且当前在线；命令正文开头不带 `/`）。
- **正文限制**：名称上限 128 字节；正文需为 1–2000 字节可见文本，不支持多行或控制字符，也不会被操作系统 Shell 执行。

---

## 执行记录与手动触发

- **非重试与去重保证**：每个预定时刻最多尝试执行一次（由 4 个并发 worker 与 64 槽队列处理）。如果遇到同一任务上一次未结束、队列已满或延迟超过 30 秒，会直接记为 `skipped`，避免故障恢复后瞬间连发大量旧消息。若发送途中遇到断连/超时无法确定对方是否已收到，状态会记录为 `unknown`，请人工核对后再决定是否手动补发。
- **手动立即运行**：可在 WebUI 或通过 `POST /api/v1/tasks/{id}/run` 手动测试运行（使用客户端生成的幂等 `request_id` 与运行快照 `revision`，同一任务有 10 秒防连点冷却，且不会影响下一次定时时间）。
- **记录保留策略**：只记录任务摘要、触发时间、状态和受限错误码（不存消息正文与密钥），最多保留 30 天（已完成旧记录超过 10000 条自动滚动清理）。

---

## 管理 API 参考

全部路径以 `/api/v1` 为前缀，需携带管理 Bearer Token：

| 方法与路径 | 说明 |
| --- | --- |
| `GET /tasks` | 获取运行中任务清单、下次执行时间、暂停原因与运行 `revision` |
| `POST /tasks/{id}/run` | 幂等触发一次已启用任务，返回 `request_id` 与运行状态 |
| `GET /task-runs?task_id=...&limit=100&offset=0` | 分页查看历史执行记录（包含已移除任务的历史） |
| `GET /task-runs/{id}` | 按 `request_id` 查询单次任务最终状态 |
