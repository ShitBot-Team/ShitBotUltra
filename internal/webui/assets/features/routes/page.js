import { h, reactive } from '../../shared/vue.js';
import { collectionPage } from '../../components/collection-editor.js';
import { field, grid, select, check, help, badge, row, section, table, empty } from '../../components/ui.js';
import { date } from '../../shared/format.js';
import { routesAPI } from './api.js';

const officialSources = [
  { id: 'group', label: 'QQ群 · @ 消息' },
  { id: 'c2c', label: 'C2C · 用户私聊' },
  { id: 'channel', label: '频道 · 子频道消息' },
  { id: 'dm', label: '频道 · 私信会话' }
];
const sources = {
  group: { platform: 'qq.official', kind: 'group', label: '群 group_openid', placeholder: '官方事件中的 group_openid' },
  c2c: { platform: 'qq.official', kind: 'private', label: '用户 ID', placeholder: '官方事件中的 author.id' },
  channel: { platform: 'qq.channel', kind: 'channel', label: '子频道 ID', placeholder: '官方事件中的 channel_id' },
  dm: { platform: 'qq.channel', kind: 'private', label: '频道私信会话 ID', placeholder: '私信事件中的 guild_id' }
};
const localID = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;
const opaqueID = value => typeof value === 'string' && value.length > 0 && new TextEncoder().encode(value).length <= 256 && value === value.trim() && !/[\x00-\x1f\x7f-\x9f]/.test(value);
const officialSource = conversation => conversation.platform === 'qq.channel'
  ? conversation.kind === 'private' ? 'dm' : 'channel'
  : conversation.kind === 'private' ? 'c2c' : 'group';

function selectConnection(route, connection) {
  route.connection_id = connection?.id || '';
  if (!connection) return;
  if (connection.type === 'qq.official') {
    route.conversation = { platform: 'qq.official', scope: connection.account_id || '', id: '', kind: 'group' };
    route.to_bot = false;
    route.notifications = false;
    route.unbind_on_leave = false;
  } else if (connection.type === 'discord') {
    route.conversation = { platform: 'discord', scope: connection.account_id || '', id: '', kind: 'channel' };
    route.unbind_on_leave = false;
  } else {
    route.conversation = { platform: 'qq.numeric', scope: 'global', id: '', kind: 'group' };
  }
}

function setOfficialSource(route, connection, source) {
  if (!sources[source]) return;
  const { platform, kind } = sources[source];
  route.conversation = { platform, kind, scope: connection.account_id || '', id: '' };
}

export default collectionPage((context, view) => {
  const api = routesAPI(view.signal);
  const observed = reactive({ items: [] });
  const conversationKey = conversation => JSON.stringify([conversation.platform, conversation.scope, conversation.kind, conversation.id]);
  async function loadObserved() {
    observed.items = (await api.conversations()).items || [];
  }
  return {
    section: 'routes', title: '消息路由', singular: '路由',
    load: loadObserved,
    hint: '先选机器人连接和消息来源，再选择同一游戏网络中的节点。标识区分大小写，请使用平台事件中的原始 ID。',
    headers: ['路由', '机器人连接', '会话', '目标节点', '开启功能'],
    cells: route => [
      route.id, route.connection_id,
      [badge(route.conversation.kind), h('span', ' ' + route.conversation.id)],
      (route.node_ids || []).join(', '),
      [route.to_game && '到游戏', route.to_bot && '到机器人', route.commands && '命令', route.notifications && '通知'].filter(Boolean).join(' / ') || '关闭'
    ],
    create: config => {
      const route = {
        id: '', connection_id: '',
        conversation: { platform: 'qq.numeric', scope: 'global', id: '', kind: 'group' },
        node_ids: [], to_game: true, to_bot: true, commands: true,
        notifications: true, unbind_on_leave: false, bot_prefix: '', game_prefix: ''
      };
      selectConnection(route, (config.connections || []).find(item => item.enabled) || (config.connections || [])[0]);
      return route;
    },
    validate: (routes, config) => {
      const ids = new Set();
      const encoder = new TextEncoder();
      for (const route of routes) {
        if (!localID.test(route.id) || ids.has(route.id)) throw new Error('路由 ID 需唯一，使用 1–64 位字母、数字、点、下划线或短横线');
        ids.add(route.id);
        const connection = (config.connections || []).find(item => item.id === route.connection_id);
        if (!connection) throw new Error(`路由 ${route.id} 需要选择有效的机器人连接`);
        if (!opaqueID(route.conversation.id) || !opaqueID(route.conversation.scope) || !opaqueID(route.conversation.platform)) throw new Error(`路由 ${route.id} 的会话 ID、平台与作用域不能为空、超长或包含控制字符`);
        if (connection.type === 'qq.official') {
          if (!['qq.official', 'qq.channel'].includes(route.conversation.platform) || route.conversation.scope !== connection.account_id) throw new Error(`路由 ${route.id} 的官方身份作用域必须等于该连接的 AppID`);
          if (route.unbind_on_leave) throw new Error(`路由 ${route.id}：官方机器人没有可用于当前路由的普通成员退群事件，请关闭退群自动解绑`);
        }
        if (connection.type === 'discord') {
          if (route.conversation.platform !== 'discord' || route.conversation.scope !== connection.account_id || !['channel', 'thread', 'private'].includes(route.conversation.kind)) throw new Error(`路由 ${route.id} 的 Discord 会话作用域必须等于该连接的机器人 ID`);
          if (route.unbind_on_leave) throw new Error(`路由 ${route.id}：Discord 路由不支持按频道自动退群解绑，请关闭该开关`);
        }
        if (!route.node_ids?.length) throw new Error(`路由 ${route.id} 至少需要一个目标节点`);
        const networks = new Set();
        const nodeIDs = new Set();
        for (const id of route.node_ids) {
          const node = (config.nodes || []).find(item => item.id === id);
          if (!node || nodeIDs.has(id)) throw new Error(`路由 ${route.id} 引用了不存在或重复的节点`);
          nodeIDs.add(id);
          networks.add(node.network_id);
        }
        if (networks.size > 1) throw new Error(`路由 ${route.id} 只能选择同一个身份网络的节点`);
        if (encoder.encode(route.bot_prefix || '').length > 256 || encoder.encode(route.game_prefix || '').length > 256) throw new Error(`路由 ${route.id} 的消息前缀不能超过 256 UTF-8 字节`);
      }
    },
    fields: (route, config, persisted) => {
      const connection = (config.connections || []).find(item => item.id === route.connection_id);
      const isOfficial = connection?.type === 'qq.official';
      const isDiscord = connection?.type === 'discord';
      const isOneBot = connection?.type === 'onebot.v11';
      const lockedPlatform = isOfficial || isOneBot || isDiscord;
      const source = sources[officialSource(route.conversation)];
      const nodes = config.nodes || [];
      const network = nodes.find(item => route.node_ids.includes(item.id))?.network_id;
      const candidates = observed.items.filter(item => {
        if (item.connection_id !== route.connection_id) return false;
        if (isOfficial) return ['qq.official', 'qq.channel'].includes(item.conversation.platform) && item.conversation.scope === connection.account_id;
        if (isDiscord) return item.conversation.platform === 'discord' && item.conversation.scope === connection.account_id;
        if (isOneBot) return item.conversation.platform === 'qq.numeric' && item.conversation.scope === 'global';
        return true;
      });
      return [
        grid([
          field('路由 ID', route.id, value => route.id = value, { readonly: persisted, placeholder: 'qq-main-lobby' }),
          select('机器人连接', route.connection_id, (config.connections || []).map(item => ({ id: item.id, label: item.id + (item.enabled ? '' : ' · 未启用') })), value => selectConnection(route, (config.connections || []).find(item => item.id === value))),
          select('从已收到的会话填写', conversationKey(route.conversation), candidates.map(item => ({
            value: conversationKey(item.conversation),
            label: `${item.conversation.kind} · ${item.conversation.id}`
          })), value => {
            const item = candidates.find(item => conversationKey(item.conversation) === value);
            if (item) route.conversation = { ...item.conversation };
          }, candidates.length ? '选择会话，自动填写平台与 ID' : '暂无会话，请先向机器人发送消息'),
          isOfficial
            ? select('消息来源', officialSource(route.conversation), officialSources, value => setOfficialSource(route, connection, value))
            : select('会话类型', route.conversation.kind, (isOneBot ? ['group', 'private'] : isDiscord ? ['channel', 'thread', 'private'] : ['group', 'private', 'channel', 'thread']).map(id => ({ id, label: ({ group: '群聊', private: '私聊', channel: '频道', thread: '子区 / 线程' })[id] })), value => {
              if (!value) return;
              route.conversation.kind = value;
              route.conversation.id = '';
            }),
          field(isOfficial ? source.label : route.conversation.kind === 'private' ? (isDiscord ? '私信频道 ID' : '私聊用户 ID') : (isDiscord ? 'Discord 频道 / 子区 ID' : '群 / 会话 ID'), route.conversation.id, value => route.conversation.id = value, {
            placeholder: isOfficial ? source.placeholder : isDiscord ? 'Discord 频道 / 私信频道数字 ID' : 'OneBot 使用数字 QQ 号或群号',
            hint: isOfficial ? '官方开放 ID 与数字 QQ 号不同，不要填写群号或 member_openid。' : ''
          }),
          field('身份平台', route.conversation.platform, value => route.conversation.platform = value, { readonly: lockedPlatform }),
          field('身份作用域', route.conversation.scope, value => route.conversation.scope = value, { readonly: lockedPlatform, hint: (isOfficial || isDiscord) ? '由连接的机器人/应用 ID 决定。' : '' })
        ]),
        !connection ? help('请先在“机器人适配器”创建连接。') : null,
        help('不知道会话 ID 时，先启用连接并重启 Core，在目标群 @ 机器人或发送私聊，再点击下方“刷新收到的会话”。未建立路由也能发现会话。'),
        isOfficial ? help('当前官方适配器通过 WebSocket 接收事件。群和 C2C 的命令回复关联触发消息；游戏转发和定时通知属于主动发送，仍受 QQ 平台权限与配额限制。此适配器不提供普通成员退群自动解绑。') : null,
        h('div', { class: 'form-section' }, [
          h('h3', '目标游戏节点'),
          network ? badge('身份网络 · ' + network) : help('选择第一个节点后，其余节点限定为同一身份网络。'),
          nodes.length ? h('div', { class: 'choice-list' }, nodes.map(node => check(
            node.id + ' · ' + node.network_id + ' / ' + node.server_id,
            route.node_ids.includes(node.id),
            checked => route.node_ids = checked ? [...route.node_ids, node.id] : route.node_ids.filter(id => id !== node.id),
            !!network && node.network_id !== network && !route.node_ids.includes(node.id)
          ))) : help('暂无节点，请先在“服务器管理”配置游戏节点。'),
          help('跨网络路由会混淆玩家身份，因此一条路由只连接同一身份网络。')
        ]),
        h('div', { class: 'form-section' }, [
          h('h3', '转发与命令'),
          grid([
            check('机器人消息转发到游戏', route.to_game, value => route.to_game = value),
            check('游戏消息转发到机器人', route.to_bot, value => route.to_bot = value),
            check('允许会话命令', route.commands, value => route.commands = value),
            check('发送玩家与服务器通知', route.notifications, value => route.notifications = value),
            check('退出会话时解除绑定', route.unbind_on_leave, value => route.unbind_on_leave = value, (isOfficial || isDiscord) && !route.unbind_on_leave)
          ]),
          grid([
            field('机器人 → 游戏前缀', route.bot_prefix, value => route.bot_prefix = value, { placeholder: '[QQ] ' }),
            field('游戏 → 机器人前缀', route.game_prefix, value => route.game_prefix = value, { placeholder: '[MC] ' })
          ])
        ])
      ];
    },
    extra: () => section('最近收到消息的会话', [
      row([
        view.button('刷新收到的会话', loadObserved),
        view.button('管理机器人连接', () => context.navigate('adapters')),
        view.button('管理游戏节点', () => context.navigate('nodes'))
      ]),
      observed.items.length ? table(['连接', '来源', '会话 ID', '作用域', '最近消息'], observed.items.slice(0, 12).map(item => [
        item.connection_id,
        item.conversation.platform + ' / ' + item.conversation.kind,
        item.conversation.id, item.conversation.scope, date(item.last_seen_at)
      ])) : empty('尚未发现会话', '在机器人连接成功后，到目标群 @ 机器人或发送私聊消息，再刷新此处。'),
      help('只展示当前 Core 会话中收到有效消息的最近会话，最多保留 256 条。选择器按连接与应用作用域筛选；已保存的路由不受此临时列表影响。')
    ])
  };
});
