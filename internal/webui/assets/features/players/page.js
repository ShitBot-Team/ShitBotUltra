import { h, reactive } from '../../shared/vue.js';
import { date, duration, downloadJSON } from '../../shared/format.js';
import { help, row, grid, section, pre, field, select, check, table, badge, empty } from '../../components/ui.js';
import { modal } from '../../components/modal.js';
import { definePage, usePage } from '../../composables/page.js';
import { featureAPI } from './api.js';

function inventoryCards(data) {
  const slots = [];
  const collect = (list, zone) => {
    if (!Array.isArray(list)) return;
    for (const item of list) {
      if (!item || typeof item !== 'object') continue;
      slots.push({
        zone,
        slot: item.slot ?? '',
        id: item.display_name || item.name || item.id || item.material || '未知物品',
        count: item.count ?? item.amount ?? 1
      });
    }
  };
  if (Array.isArray(data)) collect(data, '物品');
  else if (data && typeof data === 'object') {
    collect(data.armor, '护甲');
    collect(data.offhand, '副手');
    collect(data.items, '背包');
    collect(data.contents, '背包');
    collect(data.ender_chest, '末影箱');
  }
  if (!slots.length) return help('已保存的背包快照中没有物品。');
  return h('div', { class: 'slot-grid' }, slots.map((item, idx) => h('div', { class: 'slot-card', key: idx }, [
    h('div', { class: 'slot-card-top' }, [
      badge(item.slot !== '' ? `${item.zone} #${item.slot}` : item.zone),
      h('strong', `× ${item.count}`)
    ]),
    h('strong', String(item.id))
  ])));
}

export default definePage(context => {
  const view = usePage(context);
  const { button, pager, notify } = view;
  const api = featureAPI(view.signal);
  const s = reactive({
    players: [], offset: 0, onlineOnly: true, filter: '',
    modal: null
  });
  const servers = () => [...new Set((view.network()?.nodes || []).map(node => node.server_id))];

  async function load() {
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
    await load();
  });

  async function openInventoryModal(playerName = '', serverId = '') {
    const serverList = servers();
    const initialServer = serverId && serverList.includes(serverId) ? serverId : (serverList.length === 1 ? serverList[0] : (serverList[0] || ''));
    const dlg = {
      busy: false,
      error: '',
      name: playerName,
      server: initialServer,
      inventory: null
    };
    s.modal = dlg;
    if (playerName && initialServer) {
      await fetchInventory(dlg);
    }
  }

  async function fetchInventory(dlg) {
    if (!context.state.network || !dlg.name || !dlg.server) {
      dlg.error = '请选择服务器并填写玩家名';
      return;
    }
    dlg.busy = true;
    dlg.error = '';
    try {
      dlg.inventory = await api.inventory(context.state.network, dlg.server, dlg.name);
      notify('已读取保存的背包快照。');
    } catch (error) {
      dlg.inventory = null;
      dlg.error = error.message || '读取背包快照失败';
    } finally {
      if (s.modal === dlg) dlg.busy = false;
    }
  }

  return {
    view,
    load,
    render() {
      const dlg = s.modal;
      return [
        section('玩家与背包', [
          h('div', { class: 'panel-toolbar' }, [
            row([
              networkPicker(),
              field('筛选当前页', s.filter, value => s.filter = value, { type: 'search', placeholder: '玩家名或节点' }),
              check('只看在线玩家', s.onlineOnly, value => {
                s.onlineOnly = value;
                s.offset = 0;
                view.run(load);
              })
            ]),
            row([
              button('查询背包快照', () => openInventoryModal('', ''), { disabled: !context.state.network }),
              button('前往添加白名单 / 绑定', () => context.navigate('bindings'), { primary: true })
            ])
          ]),
          !context.state.network ? empty('还没有游戏网络', '先添加服务器节点并重启 Core，随后可在这里查看上报的玩家。') : null,
          table(['玩家', '状态', '累计在线', '最后记录', '节点', '操作'], visible().map(player => {
            const node = view.network()?.nodes.find(item => item.id === player.node_id);
            const serverId = node?.server_id || '';
            return [
              h('strong', { title: player.player.uuid ? 'UUID: ' + player.player.uuid : undefined }, player.player.name),
              badge(player.online ? '在线' : '离线', player.online ? 'success' : ''),
              duration(player.total_seconds || 0),
              date(player.last_seen_at),
              player.node_id || '—',
              button('查看背包', () => openInventoryModal(player.player.name, serverId))
            ];
          }), s.filter ? '当前页没有符合筛选条件的玩家' : '尚未收到玩家记录'),
          pager(s.offset, s.players.length, async offset => { s.offset = offset; await load(); }),
          help('每页最多 100 条。在线状态由游戏节点上报，累计在线时长来自 Core 保存的记录。'),
          button('导出当前页', () => downloadJSON('players.json', { network_id: context.state.network, items: visible() }), { disabled: !s.players.length })
        ]),
        dlg ? modal({
          title: dlg.name ? `背包快照 · ${dlg.name}` : '查询玩家背包快照',
          subtitle: '读取服务器已保存的有效快照；实时采集请前往“远程动作”。',
          size: 'lg',
          busy: dlg.busy,
          error: dlg.error,
          onClose: () => { if (!dlg.busy) s.modal = null; },
          body: [
            grid([
              field('玩家名 *', dlg.name, value => { dlg.name = value; dlg.inventory = null; }, { placeholder: '输入准确的玩家名称' }),
              select('服务器 *', dlg.server, servers().map(id => ({ id })), value => { dlg.server = value; dlg.inventory = null; })
            ]),
            dlg.inventory ? h('div', [
              help('玩家：' + dlg.inventory.player.name + ' · 采集时间：' + date(dlg.inventory.captured_at)),
              inventoryCards(dlg.inventory.data),
              h('details', [h('summary', '查看原始快照 JSON'), pre(dlg.inventory.data)])
            ]) : empty('暂无快照展示', '选择服务器并点击下方“读取快照”。')
          ],
          footer: [
            dlg.inventory ? h('button', { type: 'button', onClick: () => downloadJSON('inventory.json', dlg.inventory) }, '导出快照') : null,
            h('button', { type: 'button', disabled: dlg.busy, onClick: () => s.modal = null }, '关闭'),
            h('button', { type: 'button', class: 'primary', disabled: dlg.busy || !dlg.name || !dlg.server, onClick: () => fetchInventory(dlg) }, dlg.busy ? '读取中…' : '读取快照')
          ]
        }) : null
      ];
    }
  };
});
