import { h } from '../../shared/vue.js';
import { collectionPage } from '../../components/collection-editor.js';
import { field, area, grid, select, check, help, choices, badge } from '../../components/ui.js';

const roles = [
  { id: 'owner', label: '群主 / 所有者 · owner' },
  { id: 'moderator', label: '管理员（含群主）· moderator' },
  { id: 'member', label: '成员（含管理员）· member' }
];
const reserved = new Set(['bind', 'unbind', 'bindings', 'online', 'help', 'profile', 'inventory', 'tps']);
const localID = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;
const encoder = new TextEncoder();

export default collectionPage({
  section: 'commands', key: 'name', title: '会话快捷命令', singular: '命令',
  hint: '把受限的会话指令映射到游戏控制台命令。目标节点需允许 command.execute，消息路由需开启会话命令。',
  headers: ['名称', '目标节点', '模板', '可用角色', '冷却'],
  cells: command => [
    '/' + command.name, command.node_id, command.template,
    (command.roles || []).length ? command.roles.map(id => roles.find(role => role.id === id)?.label || id).join(' / ') : badge('所有角色', 'warning'),
    command.cooldown_seconds + ' 秒'
  ],
  create: config => ({
    name: '', node_id: (config.nodes || []).find(node => node.actions?.includes('command.execute'))?.id || '',
    template: '', arguments: [], roles: ['moderator'], require_binding: true, cooldown_seconds: 10
  }),
  validate: (commands, config) => {
    if (commands.length > 256) throw new Error('最多可配置 256 个快捷命令');
    const ids = new Set();
    for (const command of commands) {
      const argumentsList = command.arguments || [];
      if (!localID.test(command.name) || ids.has(command.name) || reserved.has(command.name)) throw new Error(`命令名 ${command.name || '（空）'} 无效、重复或与内置命令重名`);
      ids.add(command.name);
      if (!(config.nodes || []).some(node => node.id === command.node_id && node.actions?.includes('command.execute'))) throw new Error(`命令 ${command.name} 需要选择允许执行控制台命令的节点`);
      if (!command.template?.trim() || encoder.encode(command.template).length > 2048 || /[\r\n\x00]/.test(command.template)) throw new Error(`命令 ${command.name} 的模板不能为空、包含换行或超过 2048 UTF-8 字节`);
      if (!Number.isInteger(command.cooldown_seconds) || command.cooldown_seconds < 1 || command.cooldown_seconds > 86400) throw new Error(`命令 ${command.name} 的冷却时间需为 1–86400 秒`);
      if (argumentsList.length > 16 || argumentsList.some(pattern => encoder.encode(pattern).length > 512)) throw new Error(`命令 ${command.name} 最多支持 16 个参数，每条正则最多 512 UTF-8 字节`);
      for (const match of command.template.matchAll(/\{([^{}]+)\}/g)) {
        if (match[1] === 'player' && command.require_binding) continue;
        if (!argumentsList.some((_, index) => match[1] === String(index))) throw new Error(`命令 ${command.name} 的占位符 ${match[0]} 缺少对应参数规则；{player} 需要开启绑定要求`);
      }
    }
  },
  fields: (command, config, persisted) => [
    grid([
      field('命令名', command.name, value => command.name = value, { readonly: persisted, placeholder: 'hello', hint: '不填写开头的 /；用户通过 /命令名 参数 调用。' }),
      select('目标节点', command.node_id, (config.nodes || []).filter(node => node.actions?.includes('command.execute')).map(node => ({ id: node.id, label: node.id + ' · ' + node.server_id })), value => command.node_id = value),
      field('游戏控制台命令模板', command.template, value => command.template = value, { placeholder: 'say {player} {0}', hint: '{0}、{1} 按顺序取参数；{player} 来自已绑定的玩家。' }),
      field('同一发送者的冷却（秒）', command.cooldown_seconds, value => command.cooldown_seconds = value, { type: 'number', min: 1, max: 86400, step: 1 })
    ]),
    !(config.nodes || []).some(node => node.actions?.includes('command.execute')) ? help('没有允许 command.execute 的节点，请先在“服务器管理”中启用对应动作权限。') : null,
    h('div', { class: 'form-section' }, [
      h('h3', '参数与绑定'),
      check('要求发送者恰好绑定一个玩家', command.require_binding, value => command.require_binding = value),
      area('参数正则（每行一条，按参数顺序）', (command.arguments || []).join('\n'), value => command.arguments = value ? value.split('\n') : [], 4),
      help('例如 [A-Za-z0-9_]{1,16} 限制一个玩家名参数。Core 使用 Go RE2 校验整段参数；不填写规则表示此命令不接受参数。')
    ]),
    h('div', { class: 'form-section' }, [
      h('h3', '会话角色权限'),
      choices('允许执行的角色', command.roles, [
        ...roles,
        ...(command.roles || []).filter(id => !roles.some(role => role.id === id)).map(id => ({ id, label: id + ' · 自定义 / 历史角色' }))
      ], value => command.roles = value),
      (command.roles || []).includes('admin') ? h('div', [
        help('旧配置中的 admin 不会匹配内置适配器。OneBot 与官方 QQ 都将管理员归一为 moderator。'),
        h('button', { type: 'button', onClick: () => command.roles = Array.from(new Set(command.roles.map(role => role === 'admin' ? 'moderator' : role))) }, '将 admin 改为 moderator')
      ]) : null,
      help(command.roles?.length ? 'OneBot 可提供群角色；官方机器人只信任事件明确提供的角色，没有角色信息时按普通成员处理。' : '未选择角色时，所有发送者都可调用；参数规则与绑定要求仍然生效。')
    ]),
    help('bind、unbind、bindings、online、help、profile、inventory、tps 为内置命令，不可重名。')
  ]
});
