import { h } from '../../shared/vue.js';
import { collectionPage } from '../../components/collection-editor.js';
import { field, grid, select, check, choices, table, section, badge, help, empty, row } from '../../components/ui.js';

export const actions = [
  'chat.send', 'player.kick', 'command.execute', 'inventory.read',
  'tps.read', 'permission.check', 'placeholder.resolve'
];
const actionLabels = {
  'chat.send': '游戏聊天与广播', 'player.kick': '踢出玩家',
  'command.execute': '执行控制台命令', 'inventory.read': '读取背包',
  'tps.read': '读取服务器性能', 'permission.check': '检查玩家权限',
  'placeholder.resolve': '解析占位符'
};
const modes = [
  { id: 'online', label: '正版验证 · online' },
  { id: 'forwarded', label: '代理转发 · forwarded' },
  { id: 'offline', label: '离线身份 · offline' }
];
const localID = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;
const secretRef = /^(?:file:|env:)[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;

function nodeTokenBlock(node) {
  const displayValue = node._generateSecret
    ? '（保存时将自动生成 64 位随机节点令牌并保存为 file: 凭据）'
    : (node._rawSecret || node.token || '');
  return h('div', { class: 'input-inline' }, [
    field('节点身份令牌 (Token) *', displayValue, value => {
      node._generateSecret = false;
      const trimmed = value.trim();
      if (trimmed.startsWith('file:') || trimmed.startsWith('env:') || trimmed === '') {
        node.token = trimmed;
        node._rawSecret = '';
      } else {
        node._rawSecret = trimmed;
      }
    }, {
      type: (node._rawSecret && !node._generateSecret) ? 'password' : 'text',
      readonly: !!node._generateSecret,
      placeholder: '输入 32+ 位密钥、file:node.token 引用，或点右侧随机生成',
      hint: '每个游戏节点需独立凭据，游戏端插件配置同一值即可连接。'
    }),
    h('button', {
      type: 'button',
      onClick: () => {
        node._generateSecret = !node._generateSecret;
        node._rawSecret = '';
      }
    }, node._generateSecret ? '取消生成' : '随机生成')
  ]);
}

export default collectionPage({
  section: 'nodes', title: '服务器节点', singular: '服务器节点',
  modalSize: 'lg',
  hint: '点击“新建服务器节点”在弹窗中填写配置。每个身份网络须恰好设置一个“玩家会话权威”节点。',
  headers: ['节点', '网络 / 服务器', '身份模式', '职责', '当前连接'],
  cells: (node, context) => {
    const status = context.state.connections.nodes.find(item => item.id === node.id);
    return [
      node.id, node.network_id + ' / ' + node.server_id,
      modes.find(item => item.id === node.identity_mode)?.label || node.identity_mode,
      [node.session_authority && '会话权威', node.login_gate && '登录检查'].filter(Boolean).join(' / ') || '动作节点',
      badge(status?.connected ? '在线' : '未连接', status?.connected ? 'success' : '')
    ];
  },
  create: config => {
    const peer = (config.nodes || [])[0];
    return {
      id: '', network_id: peer?.network_id || 'main', server_id: '', token: '',
      _generateSecret: true,
      identity_mode: peer?.identity_mode || 'offline',
      session_authority: !peer, login_gate: true,
      actions: ['chat.send', 'player.kick', 'inventory.read', 'tps.read']
    };
  },
  validate: (nodes, config) => {
    if (nodes.length > 256) throw new Error('最多可配置 256 个服务器节点');
    const ids = new Set();
    const tokens = new Set([config.http?.admin_token]);
    const networks = new Map();
    for (const node of nodes) {
      if (![node.id, node.network_id, node.server_id].every(value => localID.test(value)) || ids.has(node.id)) throw new Error('节点、网络、服务器 ID 需为 1–64 位字母、数字、点、下划线或短横线；节点 ID 不可重复');
      ids.add(node.id);
      if (!secretRef.test(node.token) || tokens.has(node.token)) throw new Error(`节点 ${node.id} 需要独立的凭据（点“随机生成”或填写 file:/env: 引用），且不能与其他节点或管理凭据相同`);
      tokens.add(node.token);
      const network = networks.get(node.network_id) || { mode: node.identity_mode, authorities: 0 };
      if (network.mode !== node.identity_mode) throw new Error(`网络 ${node.network_id} 中所有节点的身份模式需要一致`);
      if (node.session_authority) network.authorities++;
      networks.set(node.network_id, network);
    }
    for (const [id, network] of networks) if (network.authorities !== 1) throw new Error(`网络 ${id} 必须有且只有一个“玩家会话权威”节点`);
  },
  fields: (node, config, persisted) => [
    grid([
      field('节点 ID *', node.id, value => node.id = value, { readonly: persisted, placeholder: 'lobby-node' }),
      field('网络 ID *', node.network_id, value => node.network_id = value, { placeholder: 'main', hint: '共享玩家身份、绑定与白名单的服务器使用同一网络。' }),
      field('服务器 ID *', node.server_id, value => node.server_id = value, { placeholder: 'lobby' }),
      select('玩家身份模式', node.identity_mode, modes, value => { if (value) node.identity_mode = value; })
    ]),
    nodeTokenBlock(node),
    h('div', { class: 'form-section' }, [
      h('h3', '玩家会话与准入'),
      check('作为网络玩家会话的权威来源', node.session_authority, value => node.session_authority = value),
      check('执行登录准入检查', node.login_gate, value => node.login_gate = value),
      help('单服通常启用两项；代理网络应选择真正掌握全网玩家会话的节点作为唯一权威来源。登录拦截需要游戏端实现 login.authorize。')
    ]),
    h('div', { class: 'form-section' }, [
      h('h3', '允许的游戏动作'),
      choices('Core 可请求的动作', node.actions, actions.map(id => ({ id, label: actionLabels[id] + ' · ' + id })), value => node.actions = value),
      help('实际可用动作取配置授权与游戏端声明能力的交集。')
    ])
  ],
  extra: (context, view) => section('当前运行的节点', [
    context.state.connections.nodes.length ? table(
      ['节点', '平台', '连接状态', '游戏端声明的能力'],
      context.state.connections.nodes.map(node => [
        node.id, node.platform || '—', badge(node.connected ? '在线' : '离线', node.connected ? 'success' : ''),
        (node.capabilities || []).map(id => actionLabels[id] || id).join(' / ') || '—'
      ])
    ) : empty('还没有游戏节点连接', '保存节点配置并重启 Core，再在游戏端填写 Bridge 地址、节点 ID 与凭据。'),
    row([view.button('前往设置消息路由', () => context.navigate('routes'))]),
    help('此处显示运行状态；新增或修改节点后，在 Core 重启前仍使用旧的运行配置。')
  ])
});
