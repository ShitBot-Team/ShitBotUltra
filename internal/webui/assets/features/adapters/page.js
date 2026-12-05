import { h } from '../../shared/vue.js';
import { collectionPage } from '../../components/collection-editor.js';
import { icon } from '../../components/icon.js';
import { field, grid, check, badge, section, table, help, row, empty } from '../../components/ui.js';

const types = [
  {
    id: 'onebot.v11',
    title: 'OneBot v11 客户端',
    tag: 'OneBot v11',
    subtitle: 'NapCat / Lagrange / LLOneBot 等正向 WebSocket 协议端',
    icon: 'plug'
  },
  {
    id: 'qq.official',
    title: 'QQ 官方机器人',
    tag: 'QQ Official',
    subtitle: 'QQ 开放平台 AppID / AppSecret 官方群与频道接口',
    icon: 'shield'
  },
  {
    id: 'discord',
    title: 'Discord 机器人',
    tag: 'Discord',
    subtitle: 'Discord Bot Token · 频道、子区与私信 Gateway',
    icon: 'link'
  }
];
const intentOptions = [
  { value: 33554432, label: 'QQ群 @ 消息与 C2C 私聊' },
  { value: 1073741824, label: '频道 @ 消息（公域）' },
  { value: 4096, label: '频道私信' }
];
const discordIntentOptions = [
  { value: 1, label: '服务器基础信息（GUILDS）' },
  { value: 512, label: '频道消息事件（GUILD_MESSAGES）' },
  { value: 4096, label: '私信消息事件（DIRECT_MESSAGES）' },
  { value: 32768, label: '消息正文内容权限（MESSAGE_CONTENT）' }
];
const stateLabels = { online: '已连接', connected: '已连接', connecting: '连接中', reconnecting: '重连中', offline: '未连接', stopped: '已停止' };
const localID = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;
const secretRef = /^(?:file:|env:)[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;
const hasIntent = (value, bit) => Number.isSafeInteger(value) && Math.floor(value / bit) % 2 === 1;

function connectionName(type) {
  return types.find(item => item.id === type)?.title || type;
}

function changeType(connection, type) {
  if (!type || type === connection.type) return;
  Object.assign(connection, {
    type, account_id: '', token: '', _rawSecret: '', _generateSecret: false, allow_insecure_remote: false,
    endpoint: (type === 'qq.official' || type === 'discord') ? '' : 'ws://127.0.0.1:3001',
    options: type === 'qq.official'
      ? { sandbox: false, intents: 33554432 }
      : type === 'discord'
        ? { intents: 37377, shard: [0, 1] }
        : {}
  });
}

function typeSelectorCards(connection, persisted, helpers) {
  return [
    h('div', { class: 'field' }, [
      h('span', '选择适配器类型'),
      h('div', { class: 'type-card-grid' }, types.map(item => {
        const active = connection.type === item.id;
        return h('button', {
          key: item.id,
          type: 'button',
          class: ['type-card', active && 'active'],
          disabled: persisted && !active,
          onClick: () => {
            if (persisted) return;
            changeType(connection, item.id);
            helpers?.setType(item.id);
          }
        }, [
          h('span', { class: 'type-card-icon' }, icon(item.icon)),
          h('div', { class: 'type-card-copy' }, [
            h('strong', item.title),
            row([badge(item.tag, 'accent')]),
            h('small', item.subtitle)
          ]),
          active ? h('span', { class: 'type-card-check', 'aria-hidden': 'true' }, icon('check')) : null
        ]);
      }))
    ])
  ];
}

function officialFields(connection) {
  const options = connection.options || {};
  const intents = options.intents === 0 ? 33554432 : options.intents ?? 33554432;
  const changeOption = (key, value) => connection.options = { ...(connection.options || {}), [key]: value };
  return [
    h('div', { class: 'form-section' }, [
      h('h3', '官方应用设置'),
      check('使用沙盒环境', !!options.sandbox, value => changeOption('sandbox', value)),
      help('生产环境与沙盒的开放会话和成员范围由 QQ 开放平台控制。AppSecret 会自动保存为独立凭据文件。'),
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
    ])
  ];
}

function discordFields(connection) {
  const options = connection.options || {};
  const intents = options.intents === 0 ? 37377 : options.intents ?? 37377;
  const changeOption = (key, value) => connection.options = { ...(connection.options || {}), [key]: value };
  return [
    h('div', { class: 'form-section' }, [
      h('h3', 'Discord 应用设置'),
      h('div', { class: 'choice-list' }, discordIntentOptions.map(item => check(item.label, hasIntent(intents, item.value), checked => {
        const current = Number.isSafeInteger(intents) ? intents : 0;
        changeOption('intents', current + (checked ? 1 : -1) * item.value);
      }))),
      help('默认勾选所需频道/私信与 Message Content 权限；请确保在 Discord Developer Portal 启用了 Message Content Intent。'),
      h('details', [
        h('summary', '高级连接设置'),
        field('API 地址（留空使用官方默认值）', connection.endpoint, value => connection.endpoint = value, { placeholder: 'https://discord.com' }),
        field('Gateway Intents 位掩码', options.intents ?? 37377, value => changeOption('intents', value), { type: 'number', min: 1, max: 2147483647, step: 1 }),
        grid([
          field('分片编号', options.shard?.[0] ?? 0, value => changeOption('shard', [value, options.shard?.[1] ?? 1]), { type: 'number', min: 0, step: 1 }),
          field('分片总数', options.shard?.[1] ?? 1, value => changeOption('shard', [options.shard?.[0] ?? 0, value]), { type: 'number', min: 1, max: 1024, step: 1 })
        ])
      ])
    ])
  ];
}

function secretInputBlock(connection) {
  const isOfficial = connection.type === 'qq.official';
  const isDiscord = connection.type === 'discord';
  const hideGen = isOfficial || isDiscord;
  const label = isOfficial ? 'AppSecret / 凭据引用' : isDiscord ? 'Bot Token / 凭据引用' : 'Access Token / 凭据引用';
  const displayValue = connection._generateSecret
    ? '（保存时将自动生成 64 位随机密钥并保存为 file: 凭据）'
    : (connection._rawSecret || connection.token || '');
  return [
    h('div', { class: 'input-inline' }, [
      field(label, displayValue, value => {
        connection._generateSecret = false;
        const trimmed = value.trim();
        if (trimmed.startsWith('file:') || trimmed.startsWith('env:') || trimmed === '') {
          connection.token = trimmed;
          connection._rawSecret = '';
        } else {
          connection._rawSecret = trimmed;
        }
      }, {
        type: (connection._rawSecret && !connection._generateSecret) ? 'password' : 'text',
        readonly: !!connection._generateSecret,
        placeholder: isOfficial ? '直接粘贴 32 位以上 AppSecret，或填写 file:qq-main.secret' : isDiscord ? '直接粘贴 Discord Bot Token，或填写 file:discord.token' : '直接填写密钥，填写 file:... 引用，或点右侧随机生成',
        hint: '支持直接填写 32–4096 字符密钥（自动创建加密凭据文件）、填写 file:/env: 引用。'
      }),
      !hideGen ? h('button', {
        type: 'button',
        onClick: () => {
          connection._generateSecret = !connection._generateSecret;
          connection._rawSecret = '';
        }
      }, connection._generateSecret ? '取消生成' : '随机生成') : null
    ])
  ];
}

export default collectionPage({
  section: 'connections',
  title: '机器人适配器',
  singular: '适配器',
  modalSize: 'lg',
  hint: '点击“新建适配器”选择协议卡片并完成配置。保存配置并在 Core 重启后生效。',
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
    id: '', type: 'onebot.v11', enabled: true,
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
      if (!secretRef.test(connection.token)) throw new Error(`连接 ${connection.id} 需要有效的凭据（可直接填写密钥、随机生成或填写 file:/env: 引用）`);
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
      if (connection.type === 'discord') {
        if (!/^[1-9][0-9]{5,22}$/.test(connection.account_id)) throw new Error(`连接 ${connection.id} 需要填写 Discord 机器人/应用数字 ID`);
        const options = connection.options || {};
        if (!Number.isSafeInteger(options.intents ?? 37377) || (options.intents ?? 37377) <= 0 || (options.intents ?? 37377) > 2147483647) throw new Error(`连接 ${connection.id} 的 Gateway Intents 需要为 1–2147483647 的整数`);
        if (options.shard && (options.shard.length !== 2 || !Number.isInteger(options.shard[0]) || !Number.isInteger(options.shard[1]) || options.shard[0] < 0 || options.shard[1] < 1 || options.shard[1] > 1024 || options.shard[0] >= options.shard[1])) throw new Error(`连接 ${connection.id} 的分片编号需小于分片总数（1–1024），且从 0 开始`);
        if (connection.endpoint) {
          let address;
          try { address = new URL(connection.endpoint); } catch { throw new Error(`连接 ${connection.id} 的 API 地址无效`); }
          if (address.protocol !== 'https:' || address.username || address.password || address.search || address.hash || !['', '/'].includes(address.pathname)) throw new Error(`连接 ${connection.id} 的 Discord API 地址需要 HTTPS 域名`);
        }
      }
    }
  },
  modalTop: (connection, config, persisted, context, helpers) => typeSelectorCards(connection, persisted, helpers),
  fields: (connection, config, persisted) => [
    grid([
      field('连接 ID *', connection.id, value => connection.id = value, { readonly: persisted, placeholder: 'qq-main', hint: '用于消息路由引用；保存后保持稳定。' }),
      field(connection.type === 'qq.official' ? '应用 AppID *' : connection.type === 'discord' ? '应用 / 机器人 ID *' : '机器人 QQ 号 *', connection.account_id, value => connection.account_id = value, {
        readonly: persisted && (connection.type === 'qq.official' || connection.type === 'discord'),
        placeholder: connection.type === 'qq.official' ? '开放平台中的数字 AppID' : connection.type === 'discord' ? 'Discord 开发者后台 Application ID' : '机器人数字 QQ 号',
        hint: (connection.type === 'qq.official' || connection.type === 'discord') ? '作为平台身份作用域；更换应用需同时迁移相关路由。' : ''
      })
    ]),
    ...secretInputBlock(connection),
    check('启用此连接', connection.enabled, value => connection.enabled = value),
    ...(connection.type === 'qq.official' ? officialFields(connection) : connection.type === 'discord' ? discordFields(connection) : [
      field('正向 WebSocket 地址 *', connection.endpoint, value => connection.endpoint = value, { placeholder: 'ws://127.0.0.1:3001', hint: '由 OneBot 实现（如 NapCat / Lagrange）提供。' }),
      check('允许远程明文连接 (ws)', connection.allow_insecure_remote, value => connection.allow_insecure_remote = value),
      help('本机连接可使用 ws；跨机器连接优先使用 wss。')
    ])
  ],
  extra: (context, view) => section('当前运行的适配器', [
    context.state.connections.adapters.length
      ? table(['连接', '状态', '能力', '丢弃事件', '最后错误'], context.state.connections.adapters.map(item => [
        item.id,
        badge(stateLabels[item.state] || item.state, item.state === 'online' || item.state === 'connected' ? 'success' : ''),
        (item.capabilities || []).join(' / ') || '—', item.dropped || 0, item.last_error || '—'
      ]))
      : empty('还没有运行中的连接', '点击上方“新建适配器”添加配置并启用，重启 Core 后生效。'),
    row([
      view.button('前往设置消息路由', () => context.navigate('routes'))
    ])
  ])
});
