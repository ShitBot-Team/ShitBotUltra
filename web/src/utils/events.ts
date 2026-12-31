import type { AppEvent } from '@/types/api';

export type EventLevel = 'info' | 'warn' | 'error';

export const eventLabels: Record<string, string> = {
  'core.started': 'Core 服务端已启动',
  connections: '连接状态快照',
  'node.connected': '游戏节点已上线',
  'node.disconnected': '游戏节点已断开',
  'node.incompatible': '游戏节点版本不兼容',
  'node.outdated': '游戏节点版本可更新',
  'adapter.error': '机器人连接异常',
  'config.saved': '配置已保存',
  'tasks.reloaded': '定时任务已重载',
  'tasks.changed': '定时任务已更新',
  'tasks.paused': '定时调度已暂停',
  'bindings.changed': '玩家绑定已更新',
  'blacklist.changed': '群组黑名单已更新',
  'players.changed': '玩家状态已更新',
  'delivery.failed': '消息投递失败',
  'kick.unconfirmed': '踢出结果未确认',
  'render.failed': '图片渲染失败',
  'rendering.browser': '无头浏览器状态更新',
  'browser.download.changed': '无头浏览器任务更新',
  'update.changed': '更新任务状态变化',
  'webui.changed': '控制台开关已变更',
  'admin_token.changed': '管理 Token 已更新',
  'template.imported': '图片模板已导入',
  'template.published': '图片模板已发布',
  'plugin.state': '扩展插件状态变更',
  'import.completed': '白名单导入完成',
  'import.restored': '导入记录已回滚',
  'conversation.observed': '发现新聊天会话',
  'password.reset': '玩家密码重置',
  'password.changed': '玩家密码修改',
  reset: '实时通道已重新同步',
};

const phaseLabels: Record<string, string> = {
  idle: '空闲',
  checking: '检查中',
  available: '发现新版本',
  up_to_date: '已是最新',
  downloading: '下载中',
  extracting: '解压中',
  probing: '探测版本中',
  ready: '已就绪',
  handing_off: '移交宿主中',
  handed_off: '宿主已接管',
  failed: '失败',
  canceled: '已取消',
};

export function eventLabel(type: string, data?: unknown): string {
  const obj = asRecord(data);
  if (type === 'password.reset' && obj?.status === 'failed') return '玩家密码重置失败';
  if (type === 'password.changed' && obj?.status === 'failed') return '玩家密码修改失败';
  return eventLabels[type] || type;
}

export function eventLevel(type: string, data?: unknown): EventLevel {
  const lower = (type || '').toLowerCase();
  const obj = asRecord(data);

  if (
    lower === 'adapter.error' ||
    lower === 'delivery.failed' ||
    lower === 'render.failed' ||
    lower === 'node.incompatible' ||
    lower.includes('error') ||
    lower.includes('failed')
  ) {
    return 'error';
  }
  if (lower === 'rendering.browser' || lower === 'browser.download.changed') {
    const task = asRecord(obj?.task);
    if (task?.phase === 'failed') return 'error';
    if (task?.phase === 'canceled') return 'warn';
  }
  if (lower === 'update.changed') {
    if (obj?.last_error || obj?.phase === 'failed') return 'error';
  }
  if ((lower === 'password.reset' || lower === 'password.changed') && obj?.status === 'failed') {
    return 'error';
  }
  if (lower === 'config.saved' && obj?.restart_required === true) {
    return 'warn';
  }
  if (
    lower === 'node.disconnected' ||
    lower === 'node.outdated' ||
    lower === 'kick.unconfirmed' ||
    lower === 'tasks.paused' ||
    lower.includes('disconnect') ||
    lower.includes('unconfirmed') ||
    lower.includes('warn') ||
    lower.includes('paused')
  ) {
    return 'warn';
  }
  return 'info';
}

export function eventLevelLabel(level: EventLevel): string {
  if (level === 'error') return 'ERROR';
  if (level === 'warn') return 'WARN';
  return 'INFO';
}

export function eventLevelTone(level: EventLevel): 'danger' | 'warning' | 'accent' {
  if (level === 'error') return 'danger';
  if (level === 'warn') return 'warning';
  return 'accent';
}

function asRecord(value: unknown): Record<string, unknown> | null {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}

function shortValue(value: unknown): string {
  if (value === null || value === undefined || value === '') return '';
  if (typeof value === 'boolean') return value ? '是' : '否';
  if (typeof value === 'number') return String(value);
  if (typeof value === 'string') return value.length > 48 ? value.slice(0, 47) + '…' : value;
  return '';
}

export function eventSummary(event: Pick<AppEvent, 'type' | 'data'>): string {
  const obj = asRecord(event.data);
  if (!obj) {
    return event.data === null || event.data === undefined ? '无附加数据' : String(event.data).slice(0, 100);
  }

  switch (event.type) {
    case 'connections': {
      const nodes = Array.isArray(obj.nodes) ? obj.nodes : [];
      const adapters = Array.isArray(obj.adapters) ? obj.adapters : [];
      const onlineNodes = nodes.filter(n => asRecord(n)?.connected === true).length;
      const onlineAdapters = adapters.filter(a => {
        const st = asRecord(a)?.state;
        return st === 'connected' || st === 'online';
      }).length;
      return `游戏节点 ${onlineNodes}/${nodes.length} 在线 · 机器人 ${onlineAdapters}/${adapters.length} 已连接`;
    }
    case 'config.saved':
      return obj.restart_required === true
        ? '配置已保存，需重启 Core 服务端生效'
        : '配置已热更新生效';
    case 'tasks.reloaded':
      return obj.revision ? `任务已同步 · 版本 ${shortValue(obj.revision).slice(0, 12)}` : '已同步最新定时任务';
    case 'webui.changed':
      return obj.enabled === true ? 'WebUI 页面服务已启用' : 'WebUI 页面服务已停用';
    case 'admin_token.changed':
      return obj.has_custom_admin_token === true ? '已启用自定义管理 Token' : '已恢复默认管理 Token';
    case 'rendering.browser':
    case 'browser.download.changed': {
      const task = asRecord(obj.task);
      const phase = typeof task?.phase === 'string' ? phaseLabels[task.phase] || task.phase : '';
      const msg = typeof task?.message === 'string' ? task.message : '';
      return msg || phase || '浏览器状态已更新';
    }
    case 'update.changed': {
      if (typeof obj.last_error === 'string' && obj.last_error) return `错误：${obj.last_error}`;
      const phase = typeof obj.phase === 'string' ? phaseLabels[obj.phase] || obj.phase : '';
      const ver = typeof obj.current_version === 'string' ? obj.current_version : '';
      return [phase, ver && `当前 ${ver}`].filter(Boolean).join(' · ') || '更新状态已变更';
    }
    case 'core.started':
      return obj.version ? `Core 版本：${shortValue(obj.version)}` : '服务启动完成';
    case 'node.incompatible':
    case 'node.outdated': {
      const compat = asRecord(obj.compatibility);
      const parts = [
        shortValue(obj.node_id) && `节点：${shortValue(obj.node_id)}`,
        shortValue(obj.mc_api_version) && `MC API ${shortValue(obj.mc_api_version)}`,
        typeof obj.protocol_version === 'number' && `协议 v${obj.protocol_version}`,
        shortValue(compat?.message),
      ].filter(Boolean);
      return parts.join(' · ') || '请检查节点版本兼容性';
    }
    default:
      break;
  }

  const fieldNames: Array<[string, string]> = [
    ['player_name', '玩家'],
    ['node_id', '节点'],
    ['network_id', '群组'],
    ['connection_id', '机器人连接'],
    ['plugin_id', '插件'],
    ['template_id', '模板'],
    ['task_id', '任务'],
    ['state', '状态'],
    ['status', '结果'],
    ['added', '新增'],
    ['error_code', '错误码'],
    ['id', '标识'],
  ];
  const parts: string[] = [];
  for (const [key, label] of fieldNames) {
    const val = shortValue(obj[key]);
    if (val) parts.push(`${label}：${val}`);
  }
  if (parts.length) return parts.join(' · ');

  const keys = Object.keys(obj);
  if (!keys.length) return '无附加数据';
  return keys.slice(0, 3).map(k => `${k}: ${shortValue(obj[k]) || '…'}`).join(' · ');
}
