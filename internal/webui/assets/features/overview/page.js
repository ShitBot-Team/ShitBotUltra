import { h, reactive } from '../../shared/vue.js';
import { definePage, usePage } from '../../composables/page.js';
import { coreAPI } from '../../api/core.js';
import { date, duration } from '../../shared/format.js';
import { icon } from '../../components/icon.js';
import { section, table, help, badge, empty, statusBadge } from '../../components/ui.js';

const protocolName = type => ({ 'onebot.v11': 'OneBot v11', 'qq.official': 'QQ 官方机器人', 'discord': 'Discord' })[type] || type;
const eventNames = {
  'node.connected': '游戏节点已连接',
  'node.disconnected': '游戏节点已断开',
  'adapter.error': '机器人连接异常',
  'config.saved': '配置已保存',
  'bindings.changed': '玩家绑定已更新',
  'players.changed': '玩家状态已更新',
  'delivery.failed': '消息未确认送达',
  'kick.unconfirmed': '玩家踢出结果未确认',
  'update.changed': '更新任务状态变化',
  'webui.changed': '控制台状态变化',
  'rendering.browser': 'ChromeHeadlessShell 状态更新',
  'template.imported': '图片模板已导入',
  'template.published': '图片模板已发布',
  'plugin.state': '扩展插件状态变化',
  'tasks.changed': '定时任务已更新',
  'tasks.paused': '定时任务调度变化',
  'import.completed': '数据迁移导入完成',
  'import.restored': '迁移回滚完成',
  'conversation.observed': '发现新聊天会话',
  'render.failed': '图片渲染失败',
  'connections': '连接状态已更新',
  'reset': '事件流已重新同步'
};

export default definePage(context => {
  const view = usePage(context);
  const api = coreAPI(view.signal);
  const s = reactive({ summary: null });
  async function load() {
    const [summary] = await Promise.all([api.dashboard(), context.refresh()]);
    s.summary = summary;
  }
  const link = (id, title) => h('button', { class: 'text-link', type: 'button', onClick: () => context.navigate(id) }, [title, icon('arrow')]);
  const jump = (id, title, detail, kind) => h('button', { class: 'shortcut', type: 'button', onClick: () => context.navigate(id) }, [
    icon(kind),
    h('span', [h('strong', title), h('small', detail)]),
    h('span', { 'aria-hidden': 'true' }, '↗')
  ]);
  const heading = (title, kind, id, action) => h('div', { class: 'dashboard-card-heading' }, [
    h('h2', [icon(kind), title]),
    id ? link(id, action || '管理') : null
  ]);
  const card = (title, kind, children, target, action) => h('section', { class: 'card' }, [
    heading(title, kind, target, action),
    ...children
  ]);
  function connectionRow(item, game) {
    return h('div', { class: 'status-row', key: (game ? 'node:' : 'adapter:') + item.id }, [
      h('span', { class: 'status-symbol' }, icon(game ? 'server' : 'plug')),
      h('div', { class: 'status-copy' }, [
        h('strong', item.id),
        h('small', game ? [item.platform || 'Minecraft', item.network_id].filter(Boolean).join(' · ') : protocolName(item.type))
      ]),
      statusBadge(game ? item.connected ? 'connected' : 'offline' : item.state)
    ]);
  }
  return {
    view,
    load,
    render() {
      const data = s.summary;
      const live = context.state;
      const nodes = live.connections.nodes || [];
      const adapters = live.connections.adapters || [];
      const connectedNodes = nodes.filter(node => node.connected).length;
      const connectedAdapters = adapters.filter(adapter => adapter.state === 'connected').length;
      const offlineNodes = nodes.length - connectedNodes;
      const offlineAdapters = adapters.length - connectedAdapters;
      const elapsed = live.status.started_at ? Math.max(0, Math.floor((Date.now() - new Date(live.status.started_at).getTime()) / 1000)) : NaN;
      const events = live.events.filter(event => event.type !== 'connections').slice(0, 5);
      const metrics = [
        ['已知玩家', data?.counts.players, '当前运行网络内的玩家记录', 'users', ''],
        ['在线玩家', data?.counts.online, '最近一次统计的在线会话', 'activity', 'success'],
        ['已绑定玩家', data?.counts.bound, '已关联社交身份的玩家', 'link', ''],
        ['在线服务器', data ? connectedNodes + ' / ' + nodes.length : undefined, '已连接节点 / 已配置节点', 'server', offlineNodes ? 'warning' : 'success']
      ];
      const steps = data ? [
        { title: '添加游戏节点', text: data.nodes ? '已配置 ' + data.nodes + ' 个节点' : '设置游戏网络、节点与连接凭据', complete: data.nodes > 0, route: 'nodes' },
        { title: '连接机器人', text: data.enabled_adapters ? '已启用 ' + data.enabled_adapters + ' 个适配器' : '配置 OneBot 或 QQ 官方应用', complete: data.enabled_adapters > 0, route: 'adapters' },
        { title: '设置消息路由', text: data.routes ? '已配置 ' + data.routes + ' 条路由' : '关联目标会话、节点与命令权限', complete: data.routes > 0, route: 'routes' }
      ] : [];
      return [
        h('section', { class: 'overview-hero' }, [
          h('div', [
            h('span', { class: 'eyebrow' }, 'YOUR CORE, CONNECTED'),
            h('h2', '服务器与群聊，都在这里。'),
            help('查看运行状态，管理玩家数据，安排每一天的自动化。')
          ]),
          h('div', { class: 'overview-hero-info' }, [
            statusBadge(live.status.state),
            h('small', Number.isFinite(elapsed) ? elapsed < 60 ? 'Core 刚刚启动' : '已运行 ' + duration(elapsed) : '启动时间未提供')
          ])
        ]),
        h('div', { class: 'metrics', 'aria-label': '运行统计' }, metrics.map(([label, value, detail, kind, tone]) => h('article', { class: ['metric', tone], key: label }, [
          h('div', { class: 'metric-label' }, [h('span', label), h('span', { class: 'metric-icon' }, icon(kind))]),
          value === undefined ? h('span', { class: 'metric-skeleton', 'aria-label': '等待统计数据' }) : h('strong', String(value)),
          h('small', detail)
        ]))),
        data && steps.some(step => !step.complete) ? h('section', { class: 'card setup-card' }, [
          h('div', { class: 'card-heading' }, [
            h('h2', '开始连接你的服务器'),
            help('先完成配置，再重启 Core 使设置生效。下方步骤以当前运行配置为准。')
          ]),
          h('div', { class: 'step-list' }, steps.map((step, index) => h('div', { class: ['setup-step', step.complete && 'complete'], key: step.route }, [
            h('strong', { 'aria-label': step.complete ? '已配置' : '步骤 ' + (index + 1) }, step.complete ? icon('check') : String(index + 1)),
            h('div', [h('h3', step.title), help(step.text)]),
            link(step.route, step.complete ? '查看设置' : '前往配置')
          ])))
        ]) : null,
        offlineNodes || offlineAdapters ? h('div', { class: 'notice warning dashboard-alert', role: 'status' }, [
          h('p', [
            offlineNodes ? offlineNodes + ' 个游戏节点尚未连接' : '',
            offlineNodes && offlineAdapters ? '，' : '',
            offlineAdapters ? offlineAdapters + ' 个已启用机器人尚未连接' : '',
            '。'
          ].join('')),
          h('div', { class: 'actions' }, [
            offlineNodes ? link('nodes', '查看节点') : null,
            offlineAdapters ? link('adapters', '查看机器人') : null
          ])
        ]) : null,
        h('div', { class: 'dashboard-grid' }, [
          h('div', [
            card('游戏网络', 'server', [
              h('p', { class: 'dashboard-description' }, '按游戏网络查看玩家与白名单，连接状态随事件流更新。'),
              data?.networks.length ? [
                table(['网络', '玩家', '在线', '已绑定', '无账号名单', '节点'], data.networks.map(network => [
                  h('span', { class: 'network-name' }, [
                    h('strong', network.id),
                    h('small', ({ offline: '离线身份', online: '正版身份', forwarded: '代理转发身份' })[network.identity_mode] || network.identity_mode)
                  ]),
                  h('span', { class: 'network-count' }, String(network.counts.players)),
                  h('span', { class: 'network-count online' }, String(network.counts.online)),
                  String(network.counts.bound),
                  String(network.counts.whitelist_only),
                  badge(network.connected + ' / ' + network.nodes, network.connected === network.nodes ? 'success' : 'warning')
                ])),
                h('div', { class: 'network-card-meta' }, [
                  h('span', '历史未入名单玩家 ' + data.counts.unlisted),
                  h('span', '统计读取于 ' + date(data.generated_at))
                ]),
                help('玩家按“网络 + 玩家名”计数；跨网络不合并。')
              ] : data ? empty('还没有游戏网络', '添加服务器节点并设置网络后，即可在这里查看玩家数据。', link('nodes', '添加服务器')) : help('正在读取游戏网络…')
            ], 'players', '查看玩家'),
            card('连接状态', 'activity', [
              h('div', { class: 'connection-columns' }, [
                h('div', [
                  h('h3', { class: 'connection-heading' }, ['游戏节点', h('span', connectedNodes + ' / ' + nodes.length)]),
                  nodes.length ? h('div', { class: 'status-list' }, nodes.slice(0, 6).map(node => connectionRow(node, true))) : h('p', { class: 'connection-empty' }, '还没有配置游戏节点'),
                  nodes.length > 6 ? link('nodes', '查看全部 ' + nodes.length + ' 个节点') : null
                ]),
                h('div', [
                  h('h3', { class: 'connection-heading' }, ['机器人', h('span', connectedAdapters + ' / ' + adapters.length)]),
                  adapters.length ? h('div', { class: 'status-list' }, adapters.slice(0, 6).map(adapter => connectionRow(adapter, false))) : h('p', { class: 'connection-empty' }, '还没有启用机器人连接'),
                  data ? h('p', { class: 'snapshot-note' }, '配置 ' + data.adapters + ' 个 · 当前启用 ' + adapters.length + ' 个') : null,
                  link('adapters', '管理机器人')
                ])
              ])
            ], 'nodes', '管理节点')
          ]),
          h('div', [
            card('常用操作', 'dashboard', [
              h('p', { class: 'dashboard-description' }, '从配置到日常管理，一步到达。'),
              h('div', { class: 'shortcut-grid' }, [
                jump('bindings', '绑定与白名单', '管理玩家准入', 'link'),
                jump('routes', '消息路由', '连接游戏与会话', 'route'),
                jump('tasks', '定时任务', '安排自动执行', 'clock'),
                jump('rendering', 'Chrome 渲染器', live.rendering.enabled ? '渲染器已启用' : '一键下载与配置浏览器', 'image')
              ])
            ]),
            card('实例信息', 'info', [
              h('p', { class: 'dashboard-description' }, '当前连接的 Core 运行实例。'),
              h('dl', { class: 'detail-list' }, [
                h('dt', 'Core 版本'), h('dd', live.status.version || '未提供'),
                h('dt', '启动时间'), h('dd', date(live.status.started_at)),
                h('dt', '渲染服务'), h('dd', badge(live.rendering.enabled ? '已启用' : (live.browser?.managed?.installed ? '已安装未启用' : '未配置'), live.rendering.enabled ? 'success' : '')),
                h('dt', '消息路由'), h('dd', data?.routes ?? '—'),
                h('dt', '自定义命令'), h('dd', data?.commands ?? '—')
              ])
            ], 'about', '关于'),
            card('最近动态', 'clock', [
              events.length ? events.map(event => h('div', { class: ['event-item', /error|failed|disconnected|unconfirmed/.test(event.type) && 'warning'], key: event.id }, [
                h('span', { class: 'event-dot', 'aria-hidden': 'true' }),
                h('div', [
                  h('strong', eventNames[event.type] || event.type),
                  h('small', date(event.time))
                ])
              ])) : empty('等待新的动态', '节点连接、配置保存等事件会显示在这里。')
            ], 'events', '全部事件')
          ])
        ]),
        data ? h('p', { class: 'snapshot-note' }, '玩家统计是读取时的快照，使用右上角“刷新”获取最新数据。') : null
      ];
    }
  };
});
