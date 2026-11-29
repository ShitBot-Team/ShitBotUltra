import { h } from '../../shared/vue.js';
import { collectionPage } from '../../components/collection-editor.js';
import { field, grid, check, badge, section, table, help, select, row, empty } from '../../components/ui.js';

const types = [
  { id: 'onebot.v11', label: 'OneBot v11 · 正向 WebSocket' },
  { id: 'qq.official', label: 'QQ 官方机器人 · AppID / AppSecret' }
];
const intentOptions = [
  { value: 33554432, label: 'QQ群 @ 消息与 C2C 私聊' },
  { value: 1073741824, label: '频道 @ 消息（公域）' },
  { value: 4096, label: '频道私信' }
];
const stateLabels = { online: '已连接', connected: '已连接', connecting: '连接中', reconnecting: '重连中', offline: '未连接', stopped: '已停止' };
const localID = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;
const secretRef = /^(?:file:|env:)[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;
const hasIntent = (value, bit) => Number.isSafeInteger(value) && Math.floor(value / bit) % 2 === 1;

function connectionName(type) {
  return types.find(item => item.id === type)?.label || type;
}

function changeType(connection, type) {
  if (!type || type === connection.type) return;
  Object.assign(connection, {
    type, account_id: '', token: '', allow_insecure_remote: false,
    endpoint: type === 'qq.official' ? '' : 'ws://127.0.0.1:3001',
    options: type === 'qq.official' ? { sandbox: false, intents: 33554432 } : {}
  });
}

function officialFields(connection) {
  const options = connection.options || {};
  const intents = options.intents === 0 ? 33554432 : options.intents ?? 33554432;
  const changeOption = (key, value) => connection.options = { ...(connection.options || {}), [key]: value };
  return [
    h('div', { class: 'form-section' }, [
      h('h3', '官方应用设置'),
      check('使用沙盒环境', !!options.sandbox, value => changeOption('sandbox', value)),
      help('生产环境与沙盒的开放会话和成员范围由 QQ 开放平台控制。AppSecret 只通过凭据引用读取。'),
      h('div', { class: 'choice-list' }, intentOptions.map(item => check(item.label, hasIntent(intents, item.value), checked => {
        const current = Number.isSafeInteger(intents) ? intents : 0;
        changeOption('intents', current + (checked ? 1 : -1) * item.value);
      }))),
      help('事件权限需在开放平台申请；勾选只声明订阅。默认只订阅 QQ 群与 C2C。'),
      h('details', [
        h('summary', '高级连接设置'),
        field('API 地址（留空使用官方默认值）', connection.endpoint, value => connection.endpoint = value, { placeholder: 'https://api.bot.qq.com' }),
        field('事件 Intents 位掩码', options.intents ?? 33554432, value => changeOption('intents', value), { type: 'number', min: 0, max: 4294967295, step: 1, hint: '0 使用默认群/C2C事件；频道全部消息（512）需申请私域权限。' }),
        grid([
          field('分片编号', options.shard?.[0] ?? 0, value => changeOption('shard', [value, options.shard?.[1] ?? 1]), { type: 'number', min: 0, step: 1 }),
          field('分片总数', options.shard?.[1] ?? 1, value => changeOption('shard', [options.shard?.[0] ?? 0, value]), { type: 'number', min: 1, max: 1024, step: 1 })
        ]),
        help('单个 Core 保持默认 0 / 1。多分片需自行部署对应实例，避免同一分片重复登录。')
      ])
    ]),
    h('div', { class: 'form-section' }, [
      h('h3', '先连接，再配置会话路由'),
      h('ol', { class: 'step-list' }, [
        h('li', { class: 'setup-step' }, '在“配置与凭据”创建 AppSecret 凭据，填入这里的凭据引用。'),
        h('li', { class: 'setup-step' }, '填写 AppID、选择事件范围并启用连接；保存后重启 Core。'),
        h('li', { class: 'setup-step' }, '在“消息路由”中选择此连接，填写群、C2C 或频道对应的会话 ID。')
      ]),
      help('QQ 官方身份使用应用作用域，和 OneBot 的数字 QQ 号分开。群命令关联当前消息回复；定时通知与游戏转发属于主动发送，需相应权限和配额。群/C2C 事件只读取 author.id，不使用 member_openid 替代。')
    ])
  ];
}

export default collectionPage({
  section: 'connections',
  title: '机器人连接',
  singular: '连接',
  hint: '选择协议并填写专用设置。保存的是配置文件，当前连接会在重启 Core 后切换。',
  headers: ['连接', '协议', '应用 / 账号', '配置', '运行状态'],
  cells: (connection, context) => {
    const status = context.state.connections.adapters.find(item => item.id === connection.id);
    return [
      connection.id, connectionName(connection.type), connection.account_id || '待填写',
      badge(connection.enabled ? '启用' : '停用', connection.enabled ? 'success' : ''),
      badge(status ? stateLabels[status.state] || status.state : '未运行', status?.state === 'online' || status?.state === 'connected' ? 'success' : '')
    ];
  },
  create: () => ({
    id: '', type: 'onebot.v11', enabled: false,
    endpoint: 'ws://127.0.0.1:3001', token: '', account_id: '',
    allow_insecure_remote: false, options: {}
  }),
  validate: connections => {
    if (connections.length > 64) throw new Error('最多可配置 64 个机器人连接');
    const ids = new Set();
    for (const connection of connections) {
      if (!localID.test(connection.id) || ids.has(connection.id)) throw new Error('连接 ID 需要唯一，使用 1–64 位字母、数字、点、下划线或短横线，且以字母或数字开头');
      ids.add(connection.id);
      if (!connection.enabled) continue;
      if (!secretRef.test(connection.token)) throw new Error(`连接 ${connection.id} 需要有效的 file: 或 env: 凭据引用`);
      if (connection.type === 'onebot.v11') {
        if (!/^[1-9][0-9]{4,19}$/.test(connection.account_id)) throw new Error(`连接 ${connection.id} 需要填写机器人的数字 QQ 号`);
        let address;
        try { address = new URL(connection.endpoint); } catch { throw new Error(`连接 ${connection.id} 的 WebSocket 地址无效`); }
        if (!['ws:', 'wss:'].includes(address.protocol) || address.username || address.password || address.search || address.hash) throw new Error(`连接 ${connection.id} 需要不含凭据、查询参数或片段的 ws / wss 地址`);
      }
      if (connection.type === 'qq.official') {
        if (!/^[1-9][0-9]*$/.test(connection.account_id)) throw new Error(`连接 ${connection.id} 需要填写官方应用的数字 AppID`);
        const options = connection.options || {};
        if (!Number.isSafeInteger(options.intents ?? 33554432) || (options.intents ?? 33554432) < 0 || (options.intents ?? 33554432) > 4294967295) throw new Error(`连接 ${connection.id} 的事件 Intents 需要为 0–4294967295 的整数`);
        if (options.shard && (options.shard.length !== 2 || !Number.isInteger(options.shard[0]) || !Number.isInteger(options.shard[1]) || options.shard[0] < 0 || options.shard[1] < 1 || options.shard[1] > 1024 || options.shard[0] >= options.shard[1])) throw new Error(`连接 ${connection.id} 的分片编号需小于分片总数（1–1024），且从 0 开始`);
        if (connection.endpoint) {
          let address;
          try { address = new URL(connection.endpoint); } catch { throw new Error(`连接 ${connection.id} 的 API 地址无效`); }
          if (address.protocol !== 'https:' || address.username || address.password || address.search || address.hash || !['', '/'].includes(address.pathname)) throw new Error(`连接 ${connection.id} 的官方 API 地址需要 HTTPS 域名，不包含额外路径、凭据或查询参数`);
        }
      }
    }
  },
  fields: (connection, config, persisted) => [
    grid([
      field('连接 ID', connection.id, value => connection.id = value, { readonly: persisted, placeholder: 'qq-main', hint: '用于路由引用；保存后保持稳定。' }),
      persisted
        ? field('适配器协议', connectionName(connection.type), () => {}, { readonly: true })
        : select('适配器协议', connection.type, types, value => changeType(connection, value)),
      field(connection.type === 'qq.official' ? '应用 AppID' : '机器人账号 ID', connection.account_id, value => connection.account_id = value, {
        readonly: persisted && connection.type === 'qq.official',
        placeholder: connection.type === 'qq.official' ? '开放平台中的 AppID' : '机器人数字 QQ 号',
        hint: connection.type === 'qq.official' ? '作为官方身份作用域；更换应用需同时迁移相关路由。' : ''
      }),
      field(connection.type === 'qq.official' ? 'AppSecret 凭据引用' : 'Access Token 凭据引用', connection.token, value => connection.token = value, { placeholder: 'file:qq-main.secret', hint: '先在“配置与凭据”创建文件凭据，或使用 env:环境变量名。' })
    ]),
    check('启用此连接', connection.enabled, value => connection.enabled = value),
    ...(connection.type === 'qq.official' ? officialFields(connection) : [
      field('正向 WebSocket 地址', connection.endpoint, value => connection.endpoint = value, { placeholder: 'ws://127.0.0.1:3001', hint: '由 OneBot 实现提供，与 Core 管理页面地址不同。' }),
      check('允许远程明文连接', connection.allow_insecure_remote, value => connection.allow_insecure_remote = value),
      help('本机连接可使用 ws；跨机器连接优先使用 wss。自定义适配器的其他设置可在配置原文中维护。')
    ])
  ],
  extra: (context, view) => section('当前运行的适配器', [
    context.state.connections.adapters.length
      ? table(['连接', '状态', '能力', '丢弃事件', '最后错误'], context.state.connections.adapters.map(item => [
        item.id,
        badge(stateLabels[item.state] || item.state, item.state === 'online' || item.state === 'connected' ? 'success' : ''),
        (item.capabilities || []).join(' / ') || '—', item.dropped || 0, item.last_error || '—'
      ]))
      : empty('还没有运行中的连接', '添加连接、创建凭据并启用后，保存配置并重启 Core。'),
    row([
      view.button('创建凭据', () => context.navigate('config')),
      view.button('设置消息路由', () => context.navigate('routes'))
    ])
  ])
});
