import { h, reactive } from '../../shared/vue.js';
import { json, clone, date, safeLink } from '../../shared/format.js';
import { help, row, grid, section, pre, area, select, table, choices, badge, empty } from '../../components/ui.js';
import { definePage, usePage } from '../../composables/page.js';
import { featureAPI } from './api.js';

const capabilityNames = {
  events: '订阅事件', commands: '注册命令', timers: '定时运行', storage: '保存插件数据',
  'bindings.read': '读取绑定', 'bindings.write': '修改绑定与白名单',
  'players.read': '读取玩家资料', 'inventory.read': '读取背包快照',
  'messages.send': '发送机器人消息', 'render.request': '生成图片', 'render.provider': '提供渲染数据',
  'game.chat.send': '发送游戏消息', 'game.player.kick': '踢出玩家', 'game.command.execute': '执行控制台命令',
  'game.inventory.read': '采集背包', 'game.tps.read': '读取 TPS',
  'game.permission.check': '查询权限', 'game.placeholder.resolve': '解析占位符'
};
const emptyGrant = () => ({ capabilities: [], networks: [], routes: [], nodes: [] });
const stateNames = { running: '运行中', disabled: '已停用', failed: '运行失败', starting: '启动中', stopped: '已停止' };

export default definePage(context => {
  const view = usePage(context);
  const { button, upload, notify } = view;
  const api = featureAPI(view.signal);
  const s = reactive({
    plugins: [], plugin: null, version: '', configuration: '{}', grant: emptyGrant(),
    provider: '', request: '{}', result: null, original: ''
  });
  const draft = () => json([s.version, s.configuration, s.grant]);
  const dirty = () => !!s.plugin && draft() !== s.original;
  const selectedVersion = () => s.plugin?.versions.find(item => item.revision === s.version);
  const allowedNetworks = () => context.state.networks.filter(network => s.grant.networks.includes(network.id));
  const nodes = () => allowedNetworks().flatMap(network => network.nodes.map(node => ({ value: node.id, label: node.id + ' · ' + network.id })));
  const routes = () => [...new Set(allowedNetworks().flatMap(network => network.routes))].map(id => ({ id }));
  async function load() {
    s.plugins = (await api.list()).items;
  }
  async function choose(id) {
    if (dirty() && !confirm('重新读取或切换插件会丢弃未保存的配置与授权。继续？')) return;
    const plugin = await api.get(id);
    s.plugin = plugin;
    s.version = plugin.active_revision || plugin.versions.at(-1)?.revision || '';
    s.configuration = json(plugin.configuration ?? {});
    s.grant = { ...emptyGrant(), ...clone(plugin.grant || {}) };
    for (const key of Object.keys(emptyGrant())) s.grant[key] ||= [];
    s.provider = '';
    s.result = null;
    s.original = draft();
  }
  function changeNetworks(values) {
    s.grant.networks = values;
    const activeNodes = new Set(nodes().map(item => item.value));
    const activeRoutes = new Set(routes().map(item => item.id));
    s.grant.nodes = s.grant.nodes.filter(id => activeNodes.has(id));
    s.grant.routes = s.grant.routes.filter(id => activeRoutes.has(id));
  }
  function changeVersion(value) {
    s.version = value;
    const declared = selectedVersion()?.manifest.capabilities || [];
    s.grant.capabilities = s.grant.capabilities.filter(capability => declared.includes(capability));
    s.provider = '';
    s.result = null;
  }
  function parseJSON(text, label) {
    let value;
    try { value = JSON.parse(text); } catch { throw new Error(label + '必须是有效的 JSON'); }
    return value;
  }
  return {
    view,
    load,
    dirty,
    render() {
      const plugin = s.plugin;
      const version = selectedVersion();
      const source = safeLink(version?.manifest.project_url);
      return [
        section('本地插件', [
          help('导入你信任的插件 ZIP。插件初次导入后停用，选择能力和目标范围后再启用；插件配置由各插件自己的 schema 校验。'),
          upload('导入插件 ZIP', '.zip', false, async files => {
            if (files[0].size > 64 * 1024 * 1024) throw new Error('插件包不能超过 64 MiB');
            if (dirty() && !confirm('导入后需要重新读取插件。继续并放弃当前未保存的配置与授权？')) return;
            const result = await api.import(files[0]);
            await load();
            // The explicit decision above covers a replacement of this draft.
            s.plugin = null;
            await choose(result.id);
            notify('插件包已导入，请核对版本和授权。');
          }),
          !s.plugins.length ? empty('尚未导入插件', 'ZIP 根目录需要 plugin.json 和清单声明的 JavaScript 入口。') : null,
          table(['插件', '运行状态', '丢弃事件', '最后错误', '操作'], s.plugins.map(item => [
            item.id,
            badge(stateNames[item.state] || item.state || '已停用', item.state === 'running' ? 'success' : item.last_error ? 'danger' : ''),
            item.dropped || 0,
            item.last_error || '—',
            button(item.id === plugin?.id ? '重新读取' : '管理', () => choose(item.id))
          ]))
        ]),
        plugin ? section('插件管理 · ' + plugin.id, [
          help('插件在 Core 进程中执行。停用后可以切换版本、修改配置和授权；未选择的能力与范围不会授予。'),
          h('fieldset', { class: 'page-fields', disabled: !!plugin.enabled }, [
            select('包版本', s.version, plugin.versions.map(item => ({ value: item.revision, label: item.manifest.version + ' · ' + date(item.imported_at) })), changeVersion),
            version ? help(version.manifest.name + ' · 作者：' + version.manifest.author + ' · 许可：' + version.manifest.license) : null,
            source ? h('p', [h('a', { href: source, target: '_blank', rel: 'noopener noreferrer' }, '插件项目来源')]) : null,
            choices('允许的能力', s.grant.capabilities, (version?.manifest.capabilities || []).map(id => ({ value: id, label: (capabilityNames[id] || id) + ' (' + id + ')' })), value => s.grant.capabilities = value),
            choices('允许的游戏网络', s.grant.networks, context.state.networks, changeNetworks),
            grid([
              choices('允许的节点', s.grant.nodes, nodes(), value => s.grant.nodes = value),
              choices('允许的消息路由', s.grant.routes, routes(), value => s.grant.routes = value)
            ]),
            help('先选择网络，再选择该网络内的节点和路由。列表使用当前运行配置，保存后尚未重启的连接不会出现在这里。'),
            area('插件配置 JSON', s.configuration, value => s.configuration = value, 10),
            version?.manifest.config_schema ? h('details', [
              h('summary', '查看插件配置要求'),
              pre(version.manifest.config_schema)
            ]) : null
          ]),
          version ? h('details', [
            h('summary', '命令与数据提供器声明'),
            pre({ commands: version.manifest.commands || [], providers: version.manifest.providers || [] })
          ]) : null,
          row([
            button('按所选权限启用', async () => {
              const configuration = parseJSON(s.configuration, '插件配置');
              s.plugin = await api.enable(plugin.id, plugin.revision, { version_revision: s.version, grant: clone(s.grant), configuration });
              s.original = draft();
              await load();
              notify('插件已启用。');
            }, { primary: true, disabled: !!plugin.enabled || !version }),
            button('停用', async () => {
              s.plugin = await api.disable(plugin.id, plugin.revision);
              await load();
              notify('插件已停用，可以修改配置与授权。');
            }, { disabled: !plugin.enabled }),
            button('卸载包', async () => {
              if (!confirm('卸载 ' + plugin.id + ' 的插件包？插件数据和最后配置会保留。')) return;
              await api.remove(plugin.id, plugin.revision);
              s.plugin = null;
              await load();
              notify('插件包已卸载。');
            }, { danger: true, disabled: !!plugin.enabled })
          ])
        ]) : null,
        plugin && version?.manifest.providers?.length ? section('插件数据提供器', [
          select('提供器', s.provider, version.manifest.providers.map(id => ({ id })), value => { s.provider = value; s.result = null; }),
          area('请求 JSON', s.request, value => { s.request = value; s.result = null; }),
          button('读取数据', async () => {
            s.result = null;
            s.result = await api.provider(plugin.id, s.provider, parseJSON(s.request, '请求'));
          }, { disabled: !s.provider || plugin.state !== 'running' || s.version !== plugin.active_revision }),
          s.result !== null ? pre(s.result) : null,
          button('用于模板预览', () => {
            context.state.previewData = s.result;
            setTimeout(() => context.navigate('templates'), 0);
          }, { disabled: s.result === null })
        ]) : null
      ];
    }
  };
});
