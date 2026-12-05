import { h, reactive } from '../../shared/vue.js';
import { date, downloadJSON } from '../../shared/format.js';
import { grid, section, field, table, select, help, row, badge, empty } from '../../components/ui.js';
import { modal } from '../../components/modal.js';
import { icon } from '../../components/icon.js';
import { definePage, usePage } from '../../composables/page.js';
import { featureAPI } from './api.js';

export default definePage(context => {
  const view = usePage(context);
  const { button, pager, notify } = view;
  const api = featureAPI(view.signal);
  const s = reactive({
    bindings: [], offset: 0, filter: '', kindFilter: 'all',
    connections: [],
    modal: null
  });
  const identityKinds = [
    { value: 'whitelist', label: '仅加入白名单' },
    { value: 'numeric', label: '绑定 OneBot QQ 账号' },
    { value: 'official', label: '绑定 QQ 官方群 / 私聊账号' },
    { value: 'channel', label: '绑定 QQ 官方频道账号' },
    { value: 'discord', label: '绑定 Discord 账号' },
    { value: 'custom', label: '自定义平台身份' }
  ];

  function scopedConnections(kind) {
    const targetType = kind === 'discord' ? 'discord' : 'qq.official';
    return s.connections.filter(item => item.type === targetType);
  }

  function openAddModal() {
    s.modal = {
      busy: false,
      error: '',
      playerName: '',
      playerUUID: '',
      ownerKind: 'whitelist',
      ownerPlatform: 'qq.numeric',
      ownerScope: 'global',
      ownerID: '',
      connectionID: ''
    };
  }

  function changeOwnerKind(dlg, value) {
    dlg.ownerKind = value;
    dlg.ownerID = '';
    if (value === 'numeric') { dlg.ownerPlatform = 'qq.numeric'; dlg.ownerScope = 'global'; dlg.connectionID = ''; }
    if (value === 'official' || value === 'channel' || value === 'discord') {
      const list = scopedConnections(value);
      const conn = list[0];
      dlg.ownerPlatform = value === 'official' ? 'qq.official' : value === 'channel' ? 'qq.channel' : 'discord';
      dlg.connectionID = conn?.id || '';
      dlg.ownerScope = conn?.account_id || '';
    }
    if (value === 'custom') { dlg.ownerPlatform = ''; dlg.ownerScope = ''; dlg.connectionID = ''; }
  }

  async function load() {
    try {
      s.connections = ((await api.connections()).config.connections || []).filter(item => item.type === 'qq.official' || item.type === 'discord');
    } catch (error) {
      if (view.signal.aborted || error.code === 'UNAUTHORIZED') throw error;
      s.connections = [];
    }
    s.bindings = [];
    if (context.state.network) s.bindings = (await api.list(context.state.network, s.offset)).items;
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

  async function submitModal() {
    const dlg = s.modal;
    if (!dlg || dlg.busy) return;
    dlg.error = '';
    const network = view.network();
    if (!network) { dlg.error = '请先选择游戏网络'; return; }
    if (!dlg.playerName || dlg.playerName.trim() !== dlg.playerName) {
      dlg.error = '请输入玩家名，保留名称大小写；开头和结尾不能包含空格';
      return;
    }
    const body = {
      network_id: context.state.network,
      player: { name: dlg.playerName, uuid: dlg.playerUUID.trim(), identity_mode: network.identity_mode }
    };
    if (dlg.ownerKind !== 'whitelist') {
      if (!dlg.ownerID.trim() || !dlg.ownerPlatform.trim() || !dlg.ownerScope.trim()) {
        dlg.error = '绑定账号必须同时填写平台、作用域和账号 ID';
        return;
      }
      body.owner = { platform: dlg.ownerPlatform.trim(), scope: dlg.ownerScope.trim(), id: dlg.ownerID.trim() };
      if (dlg.ownerKind === 'numeric' && !/^[1-9][0-9]*$/.test(body.owner.id)) {
        dlg.error = 'OneBot QQ 账号须为数字 QQ 号';
        return;
      }
    }
    dlg.busy = true;
    try {
      await api.add(body);
      s.modal = null;
      s.offset = 0;
      await load();
      notify('已添加绑定 / 白名单记录。');
    } catch (error) {
      dlg.error = error.message || '添加失败';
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
        section('绑定与白名单', [
          h('div', { class: 'panel-toolbar' }, [
            row([
              select('游戏网络', context.state.network, context.state.networks, value => view.run(async () => {
                context.state.network = value;
                s.offset = 0;
                await load();
              })),
              field('筛选当前页', s.filter, value => s.filter = value, { type: 'search', placeholder: '玩家名或账号 ID' }),
              select('记录类型', s.kindFilter, [{ value: 'all', label: '全部记录' }, { value: 'bound', label: '已绑定账号' }, { value: 'whitelist', label: '无账号白名单' }], value => s.kindFilter = value)
            ]),
            button([icon('add'), '添加白名单 / 绑定'], openAddModal, { primary: true, disabled: !context.state.network })
          ]),
          !context.state.network ? empty('还没有游戏网络', '请先添加服务器节点并重启 Core。') : null,
          table(['玩家', '身份', '账号', '加入时间', '操作'], visible().map(item => [
            h('strong', { title: item.player.uuid ? 'UUID: ' + item.player.uuid : undefined }, item.player.name),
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
          help('每页最多 100 条。筛选和导出只包含当前页。'),
          button('导出当前页', () => downloadJSON('bindings.json', { network_id: context.state.network, items: visible() }), { disabled: !s.bindings.length })
        ]),
        dlg ? modal({
          title: '添加玩家白名单 / 绑定',
          subtitle: '目标网络：' + (context.state.network || '未选择') + '（' + (({ offline: '离线模式', online: '正版验证', forwarded: '代理转发' })[view.network()?.identity_mode] || view.network()?.identity_mode || '—') + '）',
          busy: dlg.busy,
          error: dlg.error,
          onClose: () => { if (!dlg.busy) s.modal = null; },
          body: [
            grid([
              field('玩家名 *', dlg.playerName, value => dlg.playerName = value, { placeholder: '输入游戏内玩家 ID', autofocus: true, hint: '与游戏内名称完全一致，保留大小写。' }),
              field('UUID（可选）', dlg.playerUUID, value => dlg.playerUUID = value, { placeholder: '正版或转发模式需填写玩家 UUID' })
            ]),
            select('准入方式', dlg.ownerKind, identityKinds, value => changeOwnerKind(dlg, value)),
            dlg.ownerKind !== 'whitelist' ? grid([
              ['official', 'channel', 'discord'].includes(dlg.ownerKind) && scopedConnections(dlg.ownerKind).length
                ? select(dlg.ownerKind === 'discord' ? '使用 Discord 机器人' : '使用官方应用', dlg.connectionID, scopedConnections(dlg.ownerKind).map(item => ({ value: item.id, label: item.id + ' · ID ' + item.account_id })), value => {
                  dlg.connectionID = value;
                  dlg.ownerScope = s.connections.find(item => item.id === value)?.account_id || '';
                })
                : null,
              field('身份平台 *', dlg.ownerPlatform, value => dlg.ownerPlatform = value, { readonly: dlg.ownerKind !== 'custom', placeholder: '与适配器输出平台一致' }),
              field('作用域 / AppID *', dlg.ownerScope, value => dlg.ownerScope = value, { readonly: dlg.ownerKind === 'numeric', placeholder: 'global、AppID 或 Bot ID' }),
              field('社交账号 ID *', dlg.ownerID, value => dlg.ownerID = value, { placeholder: dlg.ownerKind === 'numeric' ? '输入数字 QQ 号' : dlg.ownerKind === 'discord' ? '输入 Discord 用户数字 ID' : '输入对应账号或 OpenID' })
            ]) : null,
            ['official', 'channel', 'discord'].includes(dlg.ownerKind) ? help(dlg.ownerKind === 'discord' ? 'Discord 作用域为 Bot/Application ID，账号使用发送者数字 User ID。' : 'QQ 官方作用域为应用 AppID，账号使用 author.id，与数字 QQ 号相互独立。') : null
          ],
          footer: [
            h('button', { type: 'button', disabled: dlg.busy, onClick: () => s.modal = null }, '取消'),
            h('button', { type: 'button', class: 'primary', disabled: dlg.busy || !dlg.playerName, onClick: submitModal }, dlg.busy ? '添加中…' : '确认添加')
          ]
        }) : null
      ];
    }
  };
});
