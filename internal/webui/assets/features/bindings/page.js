import { h, reactive } from '../../shared/vue.js';
import { date, downloadJSON } from '../../shared/format.js';
import { grid, section, field, table, select, help, row, badge, empty } from '../../components/ui.js';
import { definePage, usePage } from '../../composables/page.js';
import { featureAPI } from './api.js';

export default definePage(context => {
  const view = usePage(context);
  const { button, pager, notify } = view;
  const api = featureAPI(view.signal);
  const s = reactive({
    bindings: [], offset: 0, filter: '', kindFilter: 'all',
    playerName: '', playerUUID: '', ownerKind: 'whitelist',
    ownerPlatform: 'qq.numeric', ownerScope: 'global', ownerID: '',
    connections: [], connectionID: ''
  });
  const identityKinds = [
    { value: 'whitelist', label: '仅加入白名单' },
    { value: 'numeric', label: '绑定 OneBot QQ 账号' },
    { value: 'official', label: '绑定 QQ 官方群 / 私聊账号' },
    { value: 'channel', label: '绑定 QQ 官方频道账号' },
    { value: 'custom', label: '自定义平台身份' }
  ];
  function ownerKind(value) {
    s.ownerKind = value;
    s.ownerID = '';
    if (value === 'numeric') { s.ownerPlatform = 'qq.numeric'; s.ownerScope = 'global'; }
    if (value === 'official' || value === 'channel') {
      s.ownerPlatform = value === 'official' ? 'qq.official' : 'qq.channel';
      s.ownerScope = s.connections.find(item => item.id === s.connectionID)?.account_id || '';
    }
    if (value === 'custom') { s.ownerPlatform = ''; s.ownerScope = ''; }
  }
  async function load() {
    // The current config file may be invalid while Core still has an active
    // snapshot. Optional identity suggestions must not block whitelist access.
    try {
      s.connections = ((await api.connections()).config.connections || []).filter(item => item.type === 'qq.official');
    } catch (error) {
      if (view.signal.aborted || error.code === 'UNAUTHORIZED') throw error;
      s.connections = [];
    }
    s.bindings = [];
    if (context.state.network) s.bindings = (await api.list(context.state.network, s.offset)).items;
    // Deleting the last record on a page should return to a populated page.
    if (context.state.network && !s.bindings.length && s.offset > 0) {
      s.offset = Math.max(0, s.offset - 100);
      s.bindings = (await api.list(context.state.network, s.offset)).items;
    }
  }
  const visible = () => s.bindings.filter(item => {
    if (s.kindFilter === 'bound' && !item.owner || s.kindFilter === 'whitelist' && item.owner) return false;
    return [item.player.name, item.player.uuid, item.owner?.platform, item.owner?.scope, item.owner?.id]
      .filter(Boolean).join(' ').toLowerCase().includes(s.filter.trim().toLowerCase());
  });
  async function add() {
    const network = view.network();
    if (!network) throw new Error('请先选择游戏网络');
    if (!s.playerName || s.playerName.trim() !== s.playerName) throw new Error('请输入玩家名，保留名称大小写；开头和结尾不能包含空格');
    const body = {
      network_id: context.state.network,
      player: { name: s.playerName, uuid: s.playerUUID.trim(), identity_mode: network.identity_mode }
    };
    if (s.ownerKind !== 'whitelist') {
      if (!s.ownerID.trim() || !s.ownerPlatform.trim() || !s.ownerScope.trim()) throw new Error('绑定账号必须同时填写平台、作用域和账号 ID');
      body.owner = { platform: s.ownerPlatform.trim(), scope: s.ownerScope.trim(), id: s.ownerID.trim() };
      if (s.ownerKind === 'numeric' && !/^[1-9][0-9]*$/.test(body.owner.id)) throw new Error('OneBot QQ 账号须为数字 QQ 号');
    }
    await api.add(body);
    s.playerName = s.playerUUID = s.ownerID = '';
    s.offset = 0;
    await load();
    notify('记录已添加。');
  }
  return {
    view,
    load,
    dirty: () => !!(s.playerName || s.playerUUID || s.ownerID),
    render() {
      return [
        section('绑定与白名单', [
          row([
            select('游戏网络', context.state.network, context.state.networks, value => view.run(async () => {
              if ((s.playerName || s.playerUUID || s.ownerID) && !confirm('将当前待添加记录的目标切换到这个网络？')) return;
              context.state.network = value;
              s.offset = 0;
              await load();
            })),
            field('筛选当前页', s.filter, value => s.filter = value, { placeholder: '玩家、UUID 或账号身份' }),
            select('记录类型', s.kindFilter, [{ value: 'all', label: '全部记录' }, { value: 'bound', label: '已绑定账号' }, { value: 'whitelist', label: '无账号白名单' }], value => s.kindFilter = value)
          ]),
          !context.state.network ? empty('还没有游戏网络', '请先添加服务器节点并重启 Core。') : null,
          table(['玩家', '身份', '账号', '加入时间', '操作'], visible().map(item => [
            h('div', [h('strong', item.player.name), item.player.uuid ? help(item.player.uuid) : null]),
            badge(item.owner ? '已绑定' : '白名单', item.owner ? 'success' : ''),
            item.owner ? h('div', [h('code', item.owner.id), help(item.owner.platform + ' / ' + item.owner.scope)]) : '无社交账号',
            date(item.created_at),
            button('撤销', async () => {
              if (!confirm('撤销 ' + item.player.name + ' 的白名单 / 绑定？启用踢人规则时会尝试踢出玩家。')) return;
              await api.remove(item.network_id, item.player.name);
              await load();
              notify('记录已撤销。');
            }, { danger: true })
          ]), '当前页没有符合条件的记录'),
          pager(s.offset, s.bindings.length, async offset => { s.offset = offset; await load(); }),
          help('每页最多 100 条。筛选和导出只包含当前页；账号身份包含平台、作用域与不透明 ID。'),
          button('导出当前页', () => downloadJSON('bindings.json', { network_id: context.state.network, items: visible() }), { disabled: !s.bindings.length })
        ]),
        section('添加记录', [
          help('当前网络：' + (context.state.network || '未选择') + ' · 身份模式：' + (view.network()?.identity_mode || '—')),
          grid([
            field('玩家名', s.playerName, value => s.playerName = value, { hint: '与游戏内名称完全一致，保留大小写。' }),
            field('UUID（可选）', s.playerUUID, value => s.playerUUID = value),
            select('准入方式', s.ownerKind, identityKinds, ownerKind)
          ]),
          s.ownerKind !== 'whitelist' ? grid([
            ['official', 'channel'].includes(s.ownerKind) && s.connections.length ? select('使用应用作用域', s.connectionID, s.connections.map(item => ({ value: item.id, label: item.id + ' · AppID ' + item.account_id })), value => {
              s.connectionID = value;
              s.ownerScope = s.connections.find(item => item.id === value)?.account_id || '';
            }) : null,
            field('平台', s.ownerPlatform, value => s.ownerPlatform = value, { readonly: s.ownerKind !== 'custom', placeholder: '与适配器输出的平台完全一致' }),
            field('作用域', s.ownerScope, value => s.ownerScope = value, { readonly: s.ownerKind === 'numeric', placeholder: '与适配器输出的作用域完全一致' }),
            field('账号 ID', s.ownerID, value => s.ownerID = value)
          ]) : null,
          ['official', 'channel'].includes(s.ownerKind) ? help('QQ 官方作用域固定为应用 AppID，账号只使用 author.id。群 / 私聊与频道身份分开保存；应用选择来自配置文件，请核对与当前运行连接一致。') : null,
          s.ownerKind === 'custom' ? help('请使用适配器实际返回的平台、作用域与 ID。不同平台身份相互独立，不按名称或数字相同自动合并。') : null,
          row([
            button('添加到当前网络', add, { primary: true, disabled: !context.state.network || !s.playerName }),
            button('清空草稿', () => { s.playerName = s.playerUUID = s.ownerID = ''; }, { disabled: !(s.playerName || s.playerUUID || s.ownerID) })
          ])
        ])
      ];
    }
  };
});
