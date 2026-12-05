import { h, reactive, watch } from '../../shared/vue.js';
import { definePage, usePage } from '../../composables/page.js';
import { useSettings } from '../../composables/settings.js';
import { date } from '../../shared/format.js';
import { icon } from '../../components/icon.js';
import { section, help, field, grid, badge, row, select, switchRow, banner } from '../../components/ui.js';
import { renderingAPI } from './api.js';

const localID = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;
const templateFields = [
  ['online_template', '在线玩家列表'], ['profile_template', '玩家资料'],
  ['inventory_template', '玩家背包'], ['performance_template', '服务器性能']
];
const sourceCards = [
  { id: 'npmmirror', title: '国内镜像 (npmmirror)', tag: '推荐 · 加速', subtitle: '适合国内网络环境，快速拉取 Chrome for Testing 官方镜像包。', icon: 'download' },
  { id: 'official', title: 'Google 官方源', tag: 'Chrome for Testing', subtitle: '直连 Google 存储桶与 Chrome for Testing 清单。', icon: 'shield' },
  { id: 'custom', title: '自定义 HTTPS 地址', tag: 'ZIP 直链', subtitle: '填写企业内网或私有镜像提供的 ChromeHeadlessShell ZIP 地址。', icon: 'link' }
];
const taskPhases = {
  idle: ['空闲', ''],
  downloading: ['正在下载', 'warning'],
  extracting: ['安全解压中', 'warning'],
  probing: ['CDP 版本探测中', 'warning'],
  ready: ['安装完成', 'success'],
  failed: ['下载 / 安装失败', 'danger'],
  canceled: ['已取消', '']
};

export default definePage(context => {
  const view = usePage(context);
  const api = renderingAPI(view.signal);
  const state = reactive({
    templates: [],
    browser: null,
    versions: [],
    versionsSource: '',
    source: 'npmmirror',
    version: 'stable',
    customURL: '',
    customSHA256: '',
    autoApply: true,
    probeResult: null
  });

  const settings = useSettings(context, view, 'rendering', {
    onLoad: async () => {
      const [templatesResult, browserResult] = await Promise.all([
        api.templates(),
        api.browserState().catch(() => context.state.browser)
      ]);
      state.templates = templatesResult.items || [];
      if (browserResult) {
        state.browser = browserResult;
        context.state.browser = browserResult;
      }
    },
    validate: rendering => {
      if (!!rendering.browser_path !== !!rendering.browser_version) throw new Error('浏览器路径与精确版本需要同时填写，或同时留空');
      for (const [key, name, min, max] of [['concurrency', '并发数', 1, 4], ['queue_size', '队列长度', 1, 64], ['timeout_seconds', '任务超时', 1, 120]]) {
        if (!Number.isInteger(rendering[key]) || rendering[key] < min || rendering[key] > max) throw new Error(`${name}需要是 ${min}–${max} 范围内的整数`);
      }
      for (const [key, name] of templateFields) if (!localID.test(rendering[key])) throw new Error(`${name}模板需要有效的模板 ID`);
    }
  });

  watch(() => context.state.browser, value => {
    if (!value) return;
    const prevPhase = state.browser?.task?.phase;
    state.browser = value;
    if (prevPhase && prevPhase !== value.task?.phase && value.task?.phase === 'ready' && !settings.dirty()) {
      view.run(() => settings.load()).catch(() => {});
    }
  });

  function options(value) {
    const items = state.templates.filter(item => item.published).map(item => ({ id: item.id, label: item.id }));
    if (value && !items.some(item => item.id === value)) items.unshift({ id: value, label: value + ' · 当前值，未找到已发布版本' });
    return items;
  }

  function browserSnapshot() {
    return state.browser || context.state.browser || {
      platform: '', supported: true, runtime_enabled: false,
      managed: { installed: false }, task: { phase: 'idle', progress: 0, downloaded_bytes: 0, total_bytes: 0 }
    };
  }

  async function refreshBrowser() {
    const fresh = await api.browserState();
    state.browser = fresh;
    context.state.browser = fresh;
    context.state.rendering = {
      ...context.state.rendering,
      enabled: !!fresh.runtime_enabled,
      browser_path: fresh.runtime_browser_path || '',
      browser_version: fresh.runtime_browser_version || ''
    };
  }

  async function fetchVersions() {
    if (state.source === 'custom') return;
    const list = await api.browserVersions(state.source);
    state.versions = list.items || [];
    state.versionsSource = list.source;
    const rec = state.versions.find(item => item.recommended) || state.versions[0];
    if (rec && (!state.version || state.version === 'stable')) state.version = rec.version;
    view.notify(state.versions.length ? `已获取 ${state.versions.length} 个可用 ChromeHeadlessShell 版本。` : '未找到当前平台的预编译版本。');
  }

  async function startDownload() {
    const payload = state.source === 'custom'
      ? {
        source: 'custom',
        download_url: state.customURL.trim(),
        version: state.version === 'stable' ? 'custom' : state.version.trim(),
        sha256: state.customSHA256.trim(),
        apply: state.autoApply
      }
      : {
        source: state.source,
        version: (state.version || 'stable').trim(),
        sha256: state.customSHA256.trim(),
        apply: state.autoApply
      };
    const next = await api.downloadBrowser(payload);
    state.browser = next;
    context.state.browser = next;
    view.notify('ChromeHeadlessShell 下载任务已启动。');
  }

  async function cancelDownload() {
    const next = await api.cancelDownload();
    state.browser = next;
    context.state.browser = next;
    view.notify('已发送取消下载请求。');
  }

  async function probePath(targetPath, fillDraft = true) {
    const result = await api.probeBrowser(targetPath);
    state.probeResult = result;
    if (fillDraft && settings.state.draft) {
      settings.state.draft.browser_path = result.executable;
      settings.state.draft.browser_version = result.product;
    }
    view.notify('探测成功：' + result.product);
  }

  async function applyConfigNow(browserPath, browserVersion) {
    if (settings.dirty() && !confirm('直接应用将保存浏览器路径和版本并刷新当前草稿，未保存的其它改动会被重置。继续？')) return;
    const res = await api.applyBrowser(settings.state.revision, {
      browser_path: browserPath || '',
      browser_version: browserVersion || ''
    });
    await refreshBrowser();
    await settings.load();
    view.notify(res.live_enabled ? '已保存配置并立即启用图片渲染。' : '已保存配置。');
  }

  async function uninstallManaged() {
    if (!confirm('确认卸载 Core 托管的 ChromeHeadlessShell？如果配置文件当前指向该浏览器，将同步清空路径并关闭渲染。')) return;
    const next = await api.uninstallBrowser();
    state.browser = next;
    context.state.browser = next;
    state.probeResult = null;
    await settings.load();
    view.notify('已卸载托管 ChromeHeadlessShell。');
  }

  return {
    view, load: settings.load, dirty: settings.dirty,
    render() {
      const rendering = settings.state.draft;
      if (!rendering) return [help('正在读取配置…')];
      const bs = browserSnapshot();
      const managed = bs.managed || { installed: false };
      const task = bs.task || { phase: 'idle', progress: 0 };
      const downloading = ['downloading', 'extracting', 'probing'].includes(task.phase);
      const [phaseText, phaseTone] = taskPhases[task.phase] || [task.phase || '空闲', ''];
      const configMatchesManaged = managed.installed &&
        bs.configured_browser_path === managed.executable &&
        bs.configured_browser_version === managed.browser_version &&
        bs.runtime_enabled;

      return [
        section('ChromeHeadlessShell 专用浏览器', [
          row([
            badge(bs.runtime_enabled ? '运行渲染：已启用' : '运行渲染：未启用', bs.runtime_enabled ? 'success' : 'warning'),
            badge(managed.installed ? `专用浏览器：${managed.version}` : '专用浏览器：未安装', managed.installed ? 'success' : ''),
            bs.platform ? badge(`目标平台：${bs.platform}`, bs.supported ? 'accent' : 'warning') : null
          ]),
          !bs.supported ? banner('warning', `当前平台 (${bs.platform}) 暂不提供官方预编译 ChromeHeadlessShell`, '你仍可使用“自定义 HTTPS ZIP 地址”下载自编译包，或在下方手动配置系统 Chromium / Chrome 路径。') : null,
          h('div', { class: 'browser-hero-card' }, [
            h('div', { class: 'browser-hero-meta' }, [
              h('span', { class: 'browser-hero-icon', 'aria-hidden': 'true' }, icon('image')),
              h('div', { class: 'browser-hero-copy' }, [
                h('div', { class: 'browser-hero-title' }, [
                  h('strong', 'ChromeHeadlessShell'),
                  badge(managed.installed ? '已安装' : '未安装', managed.installed ? 'success' : '')
                ]),
                managed.installed
                  ? [
                    help(`版本：${managed.version} · CDP 标识：${managed.browser_version || '未知'}`),
                    help(`位置：${managed.executable}${managed.installed_at ? ' · 安装于 ' + date(managed.installed_at) : ''}`)
                  ]
                  : help('Core 内置的轻量专用无头浏览器方案。一键下载解压到 data/browsers/ 后自动探测精确版本并启用图片渲染。')
              ])
            ]),
            row([
              managed.installed && !configMatchesManaged
                ? view.button('应用并启用', () => applyConfigNow('', ''), { primary: true, disabled: downloading })
                : null,
              managed.installed
                ? view.button('重新探测版本', () => probePath('', true), { disabled: downloading })
                : null,
              managed.installed
                ? view.button('卸载浏览器', uninstallManaged, { danger: true, disabled: downloading })
                : null
            ])
          ]),
          task.phase && task.phase !== 'idle' ? h('div', { class: 'browser-progress-box' }, [
            h('div', { class: 'browser-progress-head' }, [
              row([
                badge(phaseText, phaseTone),
                task.version ? badge(task.version) : null,
                task.source ? badge(task.source) : null
              ]),
              h('strong', `${Math.round(task.progress || 0)}%`)
            ]),
            h('progress', { class: 'progress', value: Math.round(task.progress || 0), max: 100 }),
            help(task.message || task.error || '正在处理…'),
            downloading ? row([
              view.button('取消下载', cancelDownload, { danger: true })
            ]) : null
          ]) : null,
          h('div', { class: 'form-section' }, [
            h('h3', '下载与安装'),
            h('div', { class: 'type-card-grid' }, sourceCards.map(item => {
              const active = state.source === item.id;
              return h('button', {
                key: item.id,
                type: 'button',
                class: ['type-card', active && 'active'],
                disabled: downloading,
                onClick: () => {
                  state.source = item.id;
                  if (item.id === 'custom' && state.version === 'stable') state.version = 'custom';
                  if (item.id !== 'custom' && state.version === 'custom') state.version = 'stable';
                }
              }, [
                h('span', { class: 'type-card-icon' }, icon(item.icon)),
                h('div', { class: 'type-card-copy' }, [
                  h('strong', item.title),
                  row([badge(item.tag, active ? 'accent' : '')]),
                  h('small', item.subtitle)
                ]),
                active ? h('span', { class: 'type-card-check', 'aria-hidden': 'true' }, icon('check')) : null
              ]);
            })),
            state.source === 'custom'
              ? grid([
                field('HTTPS ZIP 下载地址 *', state.customURL, value => state.customURL = value, {
                  placeholder: 'https://example.com/chrome-headless-shell-linux64.zip',
                  hint: '仅允许安全 HTTPS 地址；需包含对应平台的 chrome-headless-shell 可执行文件。'
                }),
                field('版本标识（可选）', state.version, value => state.version = value, {
                  placeholder: '142.0.7444.59 或 custom'
                })
              ])
              : [
                h('div', { class: 'input-inline' }, [
                  field('目标版本号（默认 stable 自动获取最新稳定版）', state.version, value => state.version = value, {
                    placeholder: 'stable 或例如 142.0.7444.59',
                    hint: '可保持 stable 一键下载，或先点击右侧获取官方/镜像清单中的具体版本。'
                  }),
                  view.button('获取可用版本', fetchVersions, { disabled: downloading || !bs.supported })
                ]),
                state.versions.length ? select(
                  `已加载清单（${state.versionsSource} · ${state.versions.length} 个版本）`,
                  state.versions.some(item => item.version === state.version) ? state.version : '',
                  state.versions.map(item => ({
                    value: item.version,
                    label: `${item.version} · ${item.channel || 'Release'}${item.recommended ? '（推荐）' : ''}`
                  })),
                  value => { if (value) state.version = value; },
                  '从列表快速选择版本'
                ) : null
              ],
            h('details', [
              h('summary', '高级校验选项（SHA-256 校验，可选）'),
              field('预期 ZIP 包 SHA-256（64 位十六进制，留空跳过）', state.customSHA256, value => state.customSHA256 = value, {
                placeholder: '可选：输入预期的 64 位小写十六进制 SHA-256 摘要'
              })
            ]),
            switchRow('安装完成后自动写入配置并立即启用', '无需手动复制路径与 CDP 版本号，安装通过后即可直接预览和发送渲染图片。', state.autoApply, value => state.autoApply = value, downloading),
            row([
              view.button(
                downloading ? '下载与安装进行中…' : '一键下载并安装 ChromeHeadlessShell',
                startDownload,
                { primary: true, disabled: downloading || (!bs.supported && state.source !== 'custom') }
              ),
              view.button('刷新状态', refreshBrowser)
            ])
          ])
        ], '由 Core 直接托管并校验，解决路径配置与手动查找精确版本的繁琐问题。'),

        section('手动浏览器路径与版本探测', [
          settings.toolbar(),
          row([
            badge(bs.runtime_enabled ? '当前运行配置：已启用' : '当前运行配置：未启用', bs.runtime_enabled ? 'success' : ''),
            badge(rendering.browser_path ? '配置文件：已设置浏览器' : '配置文件：未设置浏览器')
          ]),
          help('如果不使用上方托管 ChromeHeadlessShell，也可以填写本机 Chrome / Chromium 路径并点击“探测浏览器版本”自动识别精确 product 字符串。'),
          grid([
            field('浏览器可执行文件路径', rendering.browser_path, value => rendering.browser_path = value, {
              placeholder: 'data/browsers/.../chrome-headless-shell 或系统 Chrome / Chromium 路径',
              hint: '支持绝对路径或相对 Core 配置目录的相对路径。'
            }),
            field('浏览器精确版本', rendering.browser_version, value => rendering.browser_version = value, {
              placeholder: 'HeadlessChrome/142.0.7444.59 或 Chrome/实际版本号',
              hint: '必须与 CDP Browser.getVersion 返回的 product 一致。'
            })
          ]),
          row([
            view.button('探测当前路径版本 (CDP Probe)', () => probePath(rendering.browser_path, true), { disabled: downloading }),
            view.button('应用并立即热启用', () => applyConfigNow(rendering.browser_path, rendering.browser_version), {
              disabled: downloading || !rendering.browser_path || !rendering.browser_version
            })
          ]),
          state.probeResult ? banner('success', `已识别浏览器：${state.probeResult.product}`, `解析路径：${state.probeResult.resolved_path}`) : null
        ]),

        section('队列与资源', [
          grid([
            field('并发渲染任务', rendering.concurrency, value => rendering.concurrency = value, { type: 'number', min: 1, max: 4, step: 1 }),
            field('等待队列长度', rendering.queue_size, value => rendering.queue_size = value, { type: 'number', min: 1, max: 64, step: 1 }),
            field('单个任务超时（秒）', rendering.timeout_seconds, value => rendering.timeout_seconds = value, { type: 'number', min: 1, max: 120, step: 1 })
          ]),
          help('较高的并发需要更多内存。队列满或渲染失败时，会向机器人回复文字结果；并发与超时限额修改后需重启 Core。')
        ]),

        section('默认图片模板', [
          grid(templateFields.map(([key, name]) => select(name, rendering[key], options(rendering[key]), value => { if (value) rendering[key] = value; }))),
          help('选择已发布的模板。当前值缺少已发布版本时会保留显示，可到模板管理导入并发布。'),
          view.button('前往图片模板管理', () => context.navigate('templates'))
        ])
      ];
    }
  };
});
