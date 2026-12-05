import { h, reactive, shallowRef, watch, onMounted, onBeforeUnmount, nextTick } from '../shared/vue.js';
import { groups, routes, findRoute } from './routes.js';
import { icon } from '../components/icon.js';
import { badge, help, field, row } from '../components/ui.js';
import { modal } from '../components/modal.js';
import { useTheme } from '../components/theme.js';

export default {
  props: ['context'],
  setup(props) {
    const ctx = props.context;
    const theme = useTheme();
    const viewport = window.matchMedia('(max-width: 820px)');
    const state = reactive({
      route: findRoute('overview'),
      search: '',
      collapsed: {},
      compact: false,
      mobile: false,
      narrow: viewport.matches,
      error: '',
      loading: false,
      newToken: '',
      confirmToken: '',
      tokenBusy: false,
      tokenError: '',
      tokenReveal: false,
      changedNotice: '',
      tasksOpen: false
    });
    const page = shallowRef(null);
    let navigation = 0;
    let disposed = false;
    const narrow = () => state.narrow;
    const resize = event => {
      state.narrow = event.matches;
      if (!event.matches) state.mobile = false;
    };
    const closeMenu = () => {
      state.mobile = false;
      nextTick(() => document.getElementById('menu-toggle')?.focus());
    };
    async function focusSearch() {
      state.compact = false;
      if (narrow()) state.mobile = true;
      await nextTick();
      document.getElementById('nav-search')?.focus();
    }
    watch(() => state.mobile, value => {
      document.body.classList.toggle('navigation-open', value);
      if (value) nextTick(() => document.getElementById('nav-search')?.focus());
    });
    async function navigate(id, fromHash = false) {
      const route = findRoute(id);
      if (!route) {
        state.error = '找不到该页面，请从导航选择功能。';
        history.replaceState(null, '', '#/' + state.route.id);
        return;
      }
      if (page.value && route.id === state.route.id) {
        navigation++;
        state.loading = false;
        state.mobile = false;
        if (!fromHash && location.hash !== '#/' + id) history.pushState(null, '', '#/' + id);
        return;
      }
      if (ctx.isDirty() && !confirm('当前页面有未保存的修改或正在处理的操作。离开页面？')) {
        if (fromHash) history.replaceState(null, '', '#/' + state.route.id);
        return;
      }
      const ticket = ++navigation;
      state.loading = true;
      state.error = '';
      try {
        const module = await route.load();
        if (ticket !== navigation || disposed) return;
        page.value = module.default;
        state.route = route;
        state.mobile = false;
        state.tasksOpen = false;
        if (location.hash !== '#/' + id) history.pushState(null, '', '#/' + id);
        document.title = route.title + ' · ShitBotUltra';
        await nextTick();
        document.getElementById('page-title')?.focus();
      } catch (error) {
        if (ticket === navigation && !disposed) {
          state.error = '页面加载失败：' + error.message;
          history.replaceState(null, '', '#/' + state.route.id);
        }
      } finally {
        if (ticket === navigation && !disposed) state.loading = false;
      }
    }
    const hash = () => navigate(location.hash.replace(/^#\/?/, '') || 'overview', true);
    const leaving = event => {
      if (ctx.isDirty()) {
        event.preventDefault();
        event.returnValue = '';
      }
    };
    function keyboard(event) {
      const editable = event.target instanceof HTMLElement && (event.target.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(event.target.tagName));
      if (((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k') || (event.key === '/' && !editable)) {
        event.preventDefault();
        focusSearch();
      } else if (event.key === 'Escape' && state.mobile) {
        event.preventDefault();
        closeMenu();
      } else if (event.key === 'Escape' && state.tasksOpen) {
        event.preventDefault();
        state.tasksOpen = false;
      } else if (event.key === 'Tab' && state.mobile && narrow()) {
        const elements = [...document.querySelectorAll('#sidebar a[href], #sidebar button:not(:disabled), #sidebar input:not(:disabled)')].filter(element => element.offsetParent !== null);
        const first = elements[0];
        const last = elements[elements.length - 1];
        if (!first) return;
        const outside = !document.getElementById('sidebar')?.contains(document.activeElement);
        if (event.shiftKey && (document.activeElement === first || outside)) {
          event.preventDefault();
          last.focus();
        } else if (!event.shiftKey && (document.activeElement === last || outside)) {
          event.preventDefault();
          first.focus();
        }
      }
    }
    const onDocClick = event => {
      if (state.tasksOpen && !event.target.closest?.('.topbar-task-wrap')) state.tasksOpen = false;
    };
    onMounted(() => {
      ctx.setNavigate(navigate);
      hash();
      window.addEventListener('hashchange', hash);
      window.addEventListener('beforeunload', leaving);
      window.addEventListener('keydown', keyboard);
      window.addEventListener('click', onDocClick);
      viewport.addEventListener('change', resize);
    });
    onBeforeUnmount(() => {
      disposed = true;
      navigation++;
      window.removeEventListener('hashchange', hash);
      window.removeEventListener('beforeunload', leaving);
      window.removeEventListener('keydown', keyboard);
      window.removeEventListener('click', onDocClick);
      viewport.removeEventListener('change', resize);
      document.body.classList.remove('navigation-open');
      ctx.setNavigate(() => {});
    });
    const logout = () => {
      if (!ctx.isDirty() || confirm('退出将丢弃未保存的页面草稿。继续？')) ctx.logout();
    };
    function generateStrongToken() {
      const bytes = new Uint8Array(24);
      crypto.getRandomValues(bytes);
      const hex = Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('');
      state.newToken = hex;
      state.confirmToken = hex;
      state.tokenReveal = true;
      state.tokenError = '';
    }
    async function submitAdminToken(event) {
      event?.preventDefault();
      if (state.tokenBusy) return;
      const next = state.newToken.trim();
      const confirmNext = state.confirmToken.trim();
      if (next.length < 8 || next.length > 4096 || /[\r\n\0]/.test(next)) {
        state.tokenError = '新管理 Token 长度须为 8 至 4096 字符，不能包含换行或空字符。';
        return;
      }
      if (next === 'admin123') {
        state.tokenError = '新管理 Token 不能继续使用默认值 admin123。';
        return;
      }
      if (next !== confirmNext) {
        state.tokenError = '两次输入的新 Token 不一致。';
        return;
      }
      state.tokenBusy = true;
      state.tokenError = '';
      try {
        const applied = await ctx.changeAdminToken(next);
        state.newToken = '';
        state.confirmToken = '';
        state.tokenReveal = false;
        state.changedNotice = applied;
      } catch (error) {
        state.tokenError = error.message || '修改管理 Token 失败';
      } finally {
        state.tokenBusy = false;
      }
    }
    function navigationGroups() {
      const query = state.search.trim().toLowerCase();
      const matched = routes.filter(route => !query || (route.title + route.description + route.id).toLowerCase().includes(query));
      if (!matched.length) return h('p', { class: 'nav-no-results muted', role: 'status' }, '没有匹配的功能');
      return groups.map(group => {
        const items = matched.filter(route => route.group === group.id);
        if (!items.length) return null;
        return h('div', { class: 'nav-group', key: group.id }, [
          h('button', {
            class: 'nav-group-label',
            type: 'button',
            'aria-expanded': query ? true : !state.collapsed[group.id],
            onClick: () => state.collapsed[group.id] = !state.collapsed[group.id]
          }, [h('span', group.label), h('span', { 'aria-hidden': 'true' }, state.collapsed[group.id] && !query ? '+' : '−')]),
          !state.collapsed[group.id] || query || state.compact ? items.map(route => h('a', {
            key: route.id,
            href: '#/' + route.id,
            class: ['nav-item', state.route.id === route.id && 'active'],
            title: route.title,
            'aria-label': route.title,
            'aria-current': state.route.id === route.id ? 'page' : undefined,
            onClick: event => {
              event.preventDefault();
              navigate(route.id);
            }
          }, [icon(route.icon), h('span', route.title)])) : null
        ]);
      });
    }
    const browserPhaseLabel = phase => ({
      idle: '空闲', downloading: '下载中', extracting: '解压中',
      probing: '探测版本', ready: '已就绪', failed: '失败', canceled: '已取消'
    })[phase] || phase || '空闲';
    function taskCenterControl() {
      const bt = ctx.state.browser?.task || {};
      const up = ctx.state.updates || {};
      const browserBusy = ['downloading', 'extracting', 'probing'].includes(bt.phase);
      const updateBusy = ['checking', 'downloading', 'verifying', 'staging', 'applying'].includes(up.phase);
      const activeCount = (browserBusy ? 1 : 0) + (updateBusy ? 1 : 0);
      const label = browserBusy
        ? `浏览器 ${Math.round(bt.progress || 0)}%`
        : updateBusy ? '系统更新中' : '任务中心';
      return h('div', { class: 'topbar-task-wrap' }, [
        h('button', {
          class: ['topbar-task-button', activeCount > 0 && 'active'],
          type: 'button',
          'aria-expanded': state.tasksOpen,
          'aria-label': '下载与任务中心',
          onClick: () => state.tasksOpen = !state.tasksOpen
        }, [icon('download'), h('span', label)]),
        state.tasksOpen ? h('div', { class: 'topbar-popover', role: 'dialog', 'aria-label': '下载与任务中心' }, [
          h('div', { class: 'topbar-popover-head' }, [
            h('strong', '下载与后台任务'),
            badge(activeCount ? `${activeCount} 项进行中` : '全部空闲', activeCount ? 'accent' : '')
          ]),
          h('div', { class: 'topbar-popover-item' }, [
            h('div', { class: 'topbar-popover-row' }, [
              h('strong', 'ChromeHeadlessShell'),
              badge(browserPhaseLabel(bt.phase), bt.phase === 'ready' ? 'success' : bt.phase === 'failed' ? 'danger' : browserBusy ? 'warning' : '')
            ]),
            browserBusy ? h('progress', { class: 'progress', value: Math.round(bt.progress || 0), max: 100 }) : null,
            help(bt.message || (ctx.state.browser?.managed?.installed ? `已安装 ${ctx.state.browser.managed.browser_version || ctx.state.browser.managed.version}` : '尚未下载专用浏览器')),
            h('button', { class: 'text-link', type: 'button', onClick: () => { state.tasksOpen = false; navigate('rendering'); } }, '前往图片渲染与浏览器管理 ↗')
          ]),
          h('div', { class: 'topbar-popover-item' }, [
            h('div', { class: 'topbar-popover-row' }, [
              h('strong', 'Core 软件更新'),
              badge(up.available ? `发现新版本 ${up.latest_version}` : (up.phase || '空闲'), up.available ? 'accent' : '')
            ]),
            help(up.message || (up.current_version ? `当前版本 ${up.current_version}` : '暂无后台更新任务')),
            h('button', { class: 'text-link', type: 'button', onClick: () => { state.tasksOpen = false; navigate('updates'); } }, '前往版本与更新 ↗')
          ])
        ]) : null
      ]);
    }
    return () => {
      const running = ctx.state.status.state === 'running';
      const currentGroup = groups.find(group => group.id === state.route.group);
      return h('div', { class: ['shell', state.mobile && 'menu-open', state.compact && 'compact'] }, [
        h('a', {
          href: '#main-content',
          class: 'skip-link',
          onClick: event => {
            event.preventDefault();
            document.getElementById('main-content')?.focus();
          }
        }, '跳到主要内容'),
        state.mobile ? h('button', { class: 'sidebar-backdrop', 'aria-label': '关闭导航', tabindex: -1, onClick: closeMenu }) : null,
        h('aside', {
          class: 'sidebar',
          id: 'sidebar',
          role: state.mobile && narrow() ? 'dialog' : undefined,
          'aria-modal': state.mobile && narrow() ? 'true' : undefined,
          'aria-label': '控制台导航'
        }, [
          h('div', { class: 'brand' }, [
            h('span', { class: 'brand-mark', 'aria-hidden': 'true' }, [h('img', { src: '/logo.png', alt: '', width: 28, height: 28 })]),
            h('div', { class: 'brand-name' }, ['ShitBotUltra', h('small', 'CORE CONSOLE')])
          ]),
          h('label', { class: 'nav-search' }, [
            icon('search'),
            h('input', {
              id: 'nav-search',
              type: 'search',
              placeholder: '查找功能',
              'aria-label': '搜索导航，快捷键 Ctrl K',
              value: state.search,
              onInput: event => state.search = event.target.value
            }),
            h('kbd', { 'aria-hidden': 'true' }, '/')
          ]),
          h('nav', { 'aria-label': '主要导航' }, navigationGroups()),
          h('div', { class: 'sidebar-bottom' }, [
            h('div', { class: 'sidebar-instance' }, [
              h('span', { class: ['instance-dot', !running && 'warning'], 'aria-hidden': 'true' }),
              h('strong', running ? 'Core 运行中' : ctx.state.status.state || '读取状态中'),
              h('small', ctx.state.status.version || '版本未提供')
            ]),
            h('button', { class: 'ghost sidebar-logout', type: 'button', onClick: logout }, [icon('logout'), '退出连接']),
            h('button', {
              class: 'ghost sidebar-collapse',
              type: 'button',
              title: state.compact ? '展开导航' : '收起导航',
              'aria-label': state.compact ? '展开导航' : '收起导航',
              'aria-expanded': !state.compact,
              onClick: () => state.compact = !state.compact
            }, icon(state.compact ? 'expand' : 'collapse'))
          ])
        ]),
        h('div', { class: 'workspace', inert: state.mobile && narrow() || undefined }, [
          h('header', { class: 'topbar' }, [
            h('div', { class: 'breadcrumb' }, [
              h('button', {
                id: 'menu-toggle',
                class: 'menu-toggle icon-button',
                type: 'button',
                'aria-label': '打开导航',
                'aria-controls': 'sidebar',
                'aria-expanded': state.mobile,
                onClick: () => state.mobile = true
              }, icon('menu')),
              h('span', currentGroup?.label || '控制台'),
              icon('chevron'),
              h('strong', state.route.title)
            ]),
            h('div', { class: 'topbar-actions' }, [
              badge(ctx.state.streamState === '已连接' ? '事件流已连接' : ctx.state.streamState, ctx.state.streamState === '已连接' ? 'success' : 'warning'),
              taskCenterControl(),
              h('span', { class: 'topbar-divider', 'aria-hidden': 'true' }),
              h('button', {
                class: 'icon-button',
                type: 'button',
                title: '搜索功能 · Ctrl K',
                'aria-label': '搜索功能',
                onClick: focusSearch
              }, icon('search')),
              h('button', {
                class: 'icon-button',
                type: 'button',
                title: theme.state.value === 'dark' ? '切换浅色主题' : '切换深色主题',
                'aria-label': theme.state.value === 'dark' ? '切换浅色主题' : '切换深色主题',
                onClick: theme.toggle
              }, icon(theme.state.value === 'dark' ? 'sun' : 'moon')),
              h('button', { class: 'icon-button topbar-about', type: 'button', title: '关于项目', 'aria-label': '关于项目', onClick: () => navigate('about') }, icon('info')),
              h('span', { class: 'avatar', title: '管理员', 'aria-label': '管理员' }, '管')
            ])
          ]),
          h('main', { id: 'main-content', tabindex: -1, 'aria-busy': state.loading }, [
            h('div', { class: 'page-heading' }, [
              h('div', [
                h('span', { class: 'eyebrow' }, 'SHITBOTULTRA / ' + state.route.id.toUpperCase()),
                h('h1', { id: 'page-title', tabindex: -1 }, state.route.title),
                help(state.route.description)
              ]),
              h('button', { type: 'button', disabled: state.loading || !page.value, onClick: () => ctx.refreshPage() }, [icon('refresh'), '刷新'])
            ]),
            ctx.state.restartRequired ? h('p', { class: 'notice warning', role: 'status' }, '配置已保存，等待宿主重启后生效。连接状态与业务操作仍使用当前运行配置。') : null,
            state.changedNotice ? h('div', { class: 'notice', role: 'status' }, [
              h('strong', '管理 Token 已更新并保存：'),
              h('p', ['请妥善保存新 Token（已同步写入 ', h('code', 'secrets/admin.token'), '）：', h('code', state.changedNotice)]),
              h('div', { class: 'actions' }, [
                h('button', { type: 'button', onClick: () => navigator.clipboard?.writeText(state.changedNotice) }, '复制 Token'),
                h('button', { type: 'button', onClick: () => state.changedNotice = '' }, '我已保存')
              ])
            ]) : null,
            ctx.state.configurationError ? h('p', { class: 'notice error', role: 'alert' }, ctx.state.configurationError) : null,
            state.error ? h('p', { class: 'notice error', role: 'alert' }, state.error) : null,
            state.loading ? h('p', { class: 'loading', role: 'status' }, '正在加载页面…') : null,
            page.value ? h('div', { inert: state.loading || undefined }, [h(page.value, { context: ctx, key: state.route.id })]) : null,
            h('footer', { class: 'app-footer' }, [
              h('span', 'ShitBot-Team and contributors'),
              h('a', { href: '#/about', onClick: event => {
                event.preventDefault();
                navigate('about');
              } }, 'ShitBotUltra · AGPL-3.0-only')
            ])
          ])
        ]),
        ctx.state.mustChangeToken ? modal({
          title: '安全设置：修改默认管理员 Token',
          subtitle: ctx.state.publicListener
            ? '检测到当前正在非本机地址监听（开放公网），必须立即更换默认 Token（admin123）。'
            : '首次进入 WebUI 必须修改默认管理员 Token（admin123），以保护管理接口安全。',
          size: 'sm',
          dismissible: false,
          busy: state.tokenBusy,
          error: state.tokenError,
          body: [
            h('form', { id: 'force-token-form', onSubmit: submitAdminToken }, [
              h('div', { class: 'input-inline' }, [
                field('新管理 Token *', state.newToken, value => state.newToken = value, {
                  type: state.tokenReveal ? 'text' : 'password',
                  placeholder: '至少 8 位字符，不能为 admin123',
                  required: true,
                  autofocus: true
                }),
                h('button', { type: 'button', disabled: state.tokenBusy, onClick: generateStrongToken }, '随机生成')
              ]),
              field('确认新 Token *', state.confirmToken, value => state.confirmToken = value, {
                type: state.tokenReveal ? 'text' : 'password',
                placeholder: '再次输入新管理 Token',
                required: true
              }),
              h('div', { class: 'actions' }, [
                h('button', { type: 'button', disabled: state.tokenBusy, onClick: () => state.tokenReveal = !state.tokenReveal }, state.tokenReveal ? '隐藏字符' : '显示字符'),
                help('更新后将直接写入 secrets/admin.token，后续刷新登录或开放公网请使用新 Token。')
              ])
            ])
          ],
          footer: [
            h('button', { type: 'button', onClick: () => ctx.logout(), disabled: state.tokenBusy }, '退出登录'),
            h('button', { type: 'submit', form: 'force-token-form', class: 'primary', disabled: state.tokenBusy || !state.newToken.trim() || !state.confirmToken.trim() }, state.tokenBusy ? '正在保存…' : '保存新 Token 并继续')
          ]
        }) : null
      ]);
    };
  }
};
