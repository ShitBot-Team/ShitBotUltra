import { h, reactive } from '../../shared/vue.js';
import { date, duration, downloadJSON } from '../../shared/format.js';
import { help, row, grid, section, pre, field, select, check, table, badge, empty } from '../../components/ui.js';
import { definePage, usePage } from '../../composables/page.js';
import { featureAPI } from './api.js';

export default definePage(context => {
  const view = usePage(context);
  const { button, pager, notify } = view;
  const api = featureAPI(view.signal);
  const s = reactive({
    players: [], offset: 0, onlineOnly: true, filter: '',
    inventoryName: '', inventoryServer: '', inventory: null
  });
  const servers = () => [...new Set((view.network()?.nodes || []).map(node => node.server_id))];
  function resetInventory() {
    s.inventory = null;
    s.inventoryServer = servers().length === 1 ? servers()[0] : '';
  }
  async function load() {
    if (!servers().includes(s.inventoryServer)) resetInventory();
    s.players = [];
    if (context.state.network) {
      s.players = (await api.list(context.state.network, s.onlineOnly, s.offset)).items;
    }
  }
  const visible = () => s.players.filter(player =>
    (player.player.name + ' ' + (player.player.uuid || '') + ' ' + (player.node_id || '')).toLowerCase().includes(s.filter.trim().toLowerCase())
  );
  const networkPicker = () => view.networkPicker(async () => {
    s.offset = 0;
    s.inventoryName = '';
    resetInventory();
    await load();
  });
  async function readInventory() {
    if (!context.state.network || !s.inventoryName || !s.inventoryServer) throw new Error('请选择网络、服务器并填写玩家名');
    s.inventory = null;
    s.inventory = await api.inventory(context.state.network, s.inventoryServer, s.inventoryName);
    notify('已读取服务器保存的背包快照。');
  }
  return {
    view,
    load,
    render() {
      return [
        section('玩家资料', [
          row([
            networkPicker(),
            field('筛选当前页', s.filter, value => s.filter = value, { placeholder: '玩家名、UUID 或节点' }),
            check('只看在线玩家', s.onlineOnly, value => {
              s.onlineOnly = value;
              s.offset = 0;
              view.run(load);
            })
          ]),
          !context.state.network ? empty('还没有游戏网络', '先添加服务器节点并重启 Core，随后可在这里查看上报的玩家。') : null,
          table(['玩家', '状态', '累计在线', '最后记录', '节点', '操作'], visible().map(player => [
            h('div', [h('strong', player.player.name), player.player.uuid ? help(player.player.uuid) : null]),
            badge(player.online ? '在线' : '离线', player.online ? 'success' : ''),
            duration(player.total_seconds || 0),
            date(player.last_seen_at),
            player.node_id || '—',
            button('选择背包', () => {
              s.inventoryName = player.player.name;
              const node = view.network()?.nodes.find(item => item.id === player.node_id);
              s.inventoryServer = node?.server_id || (servers().length === 1 ? servers()[0] : '');
              s.inventory = null;
            })
          ]), s.filter ? '当前页没有符合筛选条件的玩家' : '尚未收到玩家记录'),
          pager(s.offset, s.players.length, async offset => { s.offset = offset; await load(); }),
          help('每页最多 100 条。在线状态由游戏节点上报；累计在线时长来自 Core 保存的记录。'),
          button('导出当前页', () => downloadJSON('players.json', { network_id: context.state.network, items: visible() }), { disabled: !s.players.length })
        ]),
        section('背包快照', [
          grid([
            field('玩家名', s.inventoryName, value => { s.inventoryName = value; s.inventory = null; }),
            select('服务器', s.inventoryServer, servers().map(id => ({ id })), value => { s.inventoryServer = value; s.inventory = null; })
          ]),
          row([
            button('读取快照', readInventory, { primary: true, disabled: !context.state.network || !s.inventoryName || !s.inventoryServer }),
            button('导出快照', () => downloadJSON('inventory.json', s.inventory), { disabled: !s.inventory })
          ]),
          help('读取已保存的有效快照；实时采集可前往“远程动作”，选择支持 inventory.read 的在线节点。'),
          s.inventory ? h('div', [
            help('玩家：' + s.inventory.player.name + ' · 采集时间：' + date(s.inventory.captured_at) + ' · 格式版本：' + s.inventory.format_version),
            pre(s.inventory.data)
          ]) : empty('尚未选择快照', '从玩家列表选择玩家，或输入玩家名并选择对应服务器。')
        ])
      ];
    }
  };
});
