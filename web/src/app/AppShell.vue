<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, shallowRef, watch, type Component } from 'vue';
import AppIcon from '@/components/AppIcon.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiField from '@/components/UiField.vue';
import UiModal from '@/components/UiModal.vue';
import { useTheme } from '@/composables/useTheme';
import { findRoute, groups, routes, type RouteDef } from './routes';
import type { AppContext } from '@/types/api';

const props = defineProps<{
  context: AppContext;
}>();

const ctx = props.context;
const theme = useTheme();
const viewport = window.matchMedia('(max-width: 820px)');

const state = reactive<{
  route: RouteDef;
  search: string;
  collapsed: Record<string, boolean>;
  compact: boolean;
  mobile: boolean;
  narrow: boolean;
  error: string;
  loading: boolean;
  newToken: string;
  confirmToken: string;
  tokenBusy: boolean;
  tokenError: string;
  tokenReveal: boolean;
  changedNotice: string;
  tasksOpen: boolean;
}>({
  route: findRoute('overview')!,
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
  tasksOpen: false,
});

const page = shallowRef<Component | null>(null);
let navigation = 0;
let disposed = false;

const matchedRoutes = computed(() => {
  const query = state.search.trim().toLowerCase();
  return routes.filter(
    route => !query || (route.title + route.description + route.id).toLowerCase().includes(query)
  );
});

const navGroupSections = computed(() =>
  groups
    .map(group => ({
      group,
      items: matchedRoutes.value.filter(route => route.group === group.id),
    }))
    .filter(item => item.items.length > 0)
);

const currentGroupLabel = computed(
  () => groups.find(group => group.id === state.route.group)?.label || '控制台'
);

const running = computed(() => ctx.state.status.state === 'running');
const bt = computed(() => ctx.state.browser?.task || { phase: 'idle', progress: 0 });
const up = computed(() => ctx.state.updates || {});
const browserBusy = computed(() => ['downloading', 'extracting', 'probing'].includes(bt.value.phase));
const updateBusy = computed(() => ['checking', 'downloading', 'verifying', 'staging', 'applying'].includes(up.value.phase || ''));
const activeCount = computed(() => (browserBusy.value ? 1 : 0) + (updateBusy.value ? 1 : 0));
const taskButtonLabel = computed(() =>
  browserBusy.value
    ? `浏览器 ${Math.round(bt.value.progress || 0)}%`
    : updateBusy.value
      ? '系统更新中'
      : '任务中心'
);

function browserPhaseLabel(phase?: string): string {
  const labels: Record<string, string> = {
    idle: '空闲',
    downloading: '下载中',
    extracting: '解压中',
    probing: '探测版本',
    ready: '已就绪',
    failed: '失败',
    canceled: '已取消',
  };
  return (phase && labels[phase]) || phase || '空闲';
}

function resize(event: MediaQueryListEvent) {
  state.narrow = event.matches;
  if (!event.matches) state.mobile = false;
}

function closeMenu() {
  state.mobile = false;
  nextTick(() => document.getElementById('menu-toggle')?.focus());
}

async function focusSearch() {
  state.compact = false;
  if (state.narrow) state.mobile = true;
  await nextTick();
  document.getElementById('nav-search')?.focus();
}

watch(
  () => state.mobile,
  value => {
    document.body.classList.toggle('navigation-open', value);
    if (value) nextTick(() => document.getElementById('nav-search')?.focus());
  }
);

async function navigate(id: string, fromHash = false) {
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
      const msg = error instanceof Error ? error.message : String(error);
      state.error = '页面加载失败：' + msg;
      history.replaceState(null, '', '#/' + state.route.id);
    }
  } finally {
    if (ticket === navigation && !disposed) state.loading = false;
  }
}

const onHashChange = () => {
  navigate(location.hash.replace(/^#\/?/, '') || 'overview', true);
};

const onBeforeUnload = (event: BeforeUnloadEvent) => {
  if (ctx.isDirty()) {
    event.preventDefault();
    event.returnValue = '';
  }
};

function onKeydown(event: KeyboardEvent) {
  const target = event.target;
  const editable =
    target instanceof HTMLElement &&
    (target.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName));

  if (((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k') || (event.key === '/' && !editable)) {
    event.preventDefault();
    focusSearch();
  } else if (event.key === 'Escape' && state.mobile) {
    event.preventDefault();
    closeMenu();
  } else if (event.key === 'Escape' && state.tasksOpen) {
    event.preventDefault();
    state.tasksOpen = false;
  } else if (event.key === 'Tab' && state.mobile && state.narrow) {
    const elements = Array.from(
      document.querySelectorAll<HTMLElement>(
        '#sidebar a[href], #sidebar button:not(:disabled), #sidebar input:not(:disabled)'
      )
    ).filter(element => element.offsetParent !== null);
    const first = elements[0];
    const last = elements[elements.length - 1];
    if (!first || !last) return;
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

const onDocClick = (event: MouseEvent) => {
  const target = event.target as HTMLElement | null;
  if (state.tasksOpen && !target?.closest?.('.topbar-task-wrap')) state.tasksOpen = false;
};

onMounted(() => {
  ctx.setNavigate(navigate);
  onHashChange();
  window.addEventListener('hashchange', onHashChange);
  window.addEventListener('beforeunload', onBeforeUnload);
  window.addEventListener('keydown', onKeydown);
  window.addEventListener('click', onDocClick);
  viewport.addEventListener('change', resize);
});

onBeforeUnmount(() => {
  disposed = true;
  navigation++;
  window.removeEventListener('hashchange', onHashChange);
  window.removeEventListener('beforeunload', onBeforeUnload);
  window.removeEventListener('keydown', onKeydown);
  window.removeEventListener('click', onDocClick);
  viewport.removeEventListener('change', resize);
  document.body.classList.remove('navigation-open');
  ctx.setNavigate(() => {});
});

function logout() {
  if (!ctx.isDirty() || confirm('退出将丢弃未保存的页面草稿。继续？')) ctx.logout();
}

function generateStrongToken() {
  const bytes = new Uint8Array(24);
  crypto.getRandomValues(bytes);
  const hex = Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('');
  state.newToken = hex;
  state.confirmToken = hex;
  state.tokenReveal = true;
  state.tokenError = '';
}

async function submitAdminToken() {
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
    state.tokenError = error instanceof Error ? error.message : '修改管理 Token 失败';
  } finally {
    state.tokenBusy = false;
  }
}

function skipToMain() {
  document.getElementById('main-content')?.focus();
}

function copyChangedToken() {
  navigator.clipboard?.writeText(state.changedNotice);
}
</script>

<template>
  <div :class="['shell', state.mobile && 'menu-open', state.compact && 'compact']">
    <a href="#main-content" class="skip-link" @click.prevent="skipToMain">跳到主要内容</a>
    <button
      v-if="state.mobile"
      type="button"
      class="sidebar-backdrop"
      aria-label="关闭导航"
      :tabindex="-1"
      @click="closeMenu"
    />

    <aside
      id="sidebar"
      class="sidebar"
      :role="state.mobile && state.narrow ? 'dialog' : undefined"
      :aria-modal="state.mobile && state.narrow ? 'true' : undefined"
      aria-label="控制台导航"
    >
      <div class="brand">
        <span class="brand-mark" aria-hidden="true">
          <img src="/logo.png" alt="" width="28" height="28">
        </span>
        <div class="brand-name">
          ShitBotUltra
          <small>CORE CONSOLE</small>
        </div>
      </div>

      <label class="nav-search">
        <AppIcon name="search" :size="16" />
        <input
          id="nav-search"
          type="search"
          placeholder="查找功能"
          aria-label="搜索导航，快捷键 Ctrl K"
          :value="state.search"
          @input="event => state.search = (event.target as HTMLInputElement).value"
        >
        <kbd aria-hidden="true">/</kbd>
      </label>

      <nav aria-label="主要导航">
        <p v-if="!navGroupSections.length" class="nav-no-results muted" role="status">没有匹配的功能</p>
        <div v-for="{ group, items } in navGroupSections" :key="group.id" class="nav-group">
          <button
            class="nav-group-label"
            type="button"
            :aria-expanded="state.search.trim() ? true : !state.collapsed[group.id]"
            @click="state.collapsed[group.id] = !state.collapsed[group.id]"
          >
            <span>{{ group.label }}</span>
            <span aria-hidden="true">{{ state.collapsed[group.id] && !state.search.trim() ? '+' : '−' }}</span>
          </button>
          <template v-if="!state.collapsed[group.id] || state.search.trim() || state.compact">
            <a
              v-for="route in items"
              :key="route.id"
              :href="`#/${route.id}`"
              :class="['nav-item', state.route.id === route.id && 'active']"
              :title="route.title"
              :aria-label="route.title"
              :aria-current="state.route.id === route.id ? 'page' : undefined"
              @click.prevent="navigate(route.id)"
            >
              <AppIcon :name="route.icon" :size="18" />
              <span>{{ route.title }}</span>
            </a>
          </template>
        </div>
      </nav>

      <div class="sidebar-bottom">
        <div class="sidebar-instance">
          <span :class="['instance-dot', !running && 'warning']" aria-hidden="true" />
          <strong>{{ running ? 'Core 运行中' : ctx.state.status.state || '读取状态中' }}</strong>
          <small>{{ ctx.state.status.version || '版本未提供' }}</small>
        </div>
        <button class="ghost sidebar-logout" type="button" @click="logout">
          <AppIcon name="logout" :size="16" />
          退出连接
        </button>
        <button
          class="ghost sidebar-collapse"
          type="button"
          :title="state.compact ? '展开导航' : '收起导航'"
          :aria-label="state.compact ? '展开导航' : '收起导航'"
          :aria-expanded="!state.compact"
          @click="state.compact = !state.compact"
        >
          <AppIcon :name="state.compact ? 'expand' : 'collapse'" :size="18" />
        </button>
      </div>
    </aside>

    <div class="workspace" :inert="state.mobile && state.narrow ? true : undefined">
      <header class="topbar">
        <div class="breadcrumb">
          <button
            id="menu-toggle"
            class="menu-toggle icon-button"
            type="button"
            aria-label="打开导航"
            aria-controls="sidebar"
            :aria-expanded="state.mobile"
            @click="state.mobile = true"
          >
            <AppIcon name="menu" />
          </button>
          <span>{{ currentGroupLabel }}</span>
          <AppIcon name="chevron" :size="14" />
          <strong>{{ state.route.title }}</strong>
        </div>

        <div class="topbar-actions">
          <UiBadge :tone="ctx.state.streamState === '已连接' ? 'success' : 'warning'">
            {{ ctx.state.streamState === '已连接' ? '事件流已连接' : ctx.state.streamState }}
          </UiBadge>

          <div class="topbar-task-wrap">
            <button
              :class="['topbar-task-button', activeCount > 0 && 'active']"
              type="button"
              :aria-expanded="state.tasksOpen"
              aria-label="下载与任务中心"
              @click="state.tasksOpen = !state.tasksOpen"
            >
              <AppIcon name="download" :size="15" />
              <span>{{ taskButtonLabel }}</span>
            </button>

            <div v-if="state.tasksOpen" class="topbar-popover" role="dialog" aria-label="下载与任务中心">
              <div class="topbar-popover-head">
                <strong>下载与后台任务</strong>
                <UiBadge :tone="activeCount ? 'accent' : ''">
                  {{ activeCount ? `${activeCount} 项进行中` : '全部空闲' }}
                </UiBadge>
              </div>
              <div class="topbar-popover-item">
                <div class="topbar-popover-row">
                  <strong>ChromeHeadlessShell</strong>
                  <UiBadge :tone="bt.phase === 'ready' ? 'success' : bt.phase === 'failed' ? 'danger' : browserBusy ? 'warning' : ''">
                    {{ browserPhaseLabel(bt.phase) }}
                  </UiBadge>
                </div>
                <progress v-if="browserBusy" class="progress" :value="Math.round(bt.progress || 0)" max="100" />
                <p class="muted">
                  {{ bt.message || (ctx.state.browser?.managed?.installed ? `已安装 ${ctx.state.browser.managed.browser_version || ctx.state.browser.managed.version}` : '尚未下载专用浏览器') }}
                </p>
                <button
                  class="text-link"
                  type="button"
                  @click="state.tasksOpen = false; navigate('rendering')"
                >
                  前往图片渲染与浏览器管理 ↗
                </button>
              </div>

              <div class="topbar-popover-item">
                <div class="topbar-popover-row">
                  <strong>Core 软件更新</strong>
                  <UiBadge :tone="up.available ? 'accent' : ''">
                    {{ up.available ? `发现新版本 ${up.latest_version}` : up.phase || '空闲' }}
                  </UiBadge>
                </div>
                <p class="muted">
                  {{ up.message || (up.current_version ? `当前版本 ${up.current_version}` : '暂无后台更新任务') }}
                </p>
                <button
                  class="text-link"
                  type="button"
                  @click="state.tasksOpen = false; navigate('updates')"
                >
                  前往版本与更新 ↗
                </button>
              </div>
            </div>
          </div>

          <span class="topbar-divider" aria-hidden="true" />
          <button
            class="icon-button"
            type="button"
            title="搜索功能 · Ctrl K"
            aria-label="搜索功能"
            @click="focusSearch"
          >
            <AppIcon name="search" :size="18" />
          </button>
          <button
            class="icon-button"
            type="button"
            :title="theme.state.value === 'dark' ? '切换浅色主题' : '切换深色主题'"
            :aria-label="theme.state.value === 'dark' ? '切换浅色主题' : '切换深色主题'"
            @click="theme.toggle"
          >
            <AppIcon :name="theme.state.value === 'dark' ? 'sun' : 'moon'" :size="18" />
          </button>
          <button
            class="icon-button topbar-about"
            type="button"
            title="关于项目"
            aria-label="关于项目"
            @click="navigate('about')"
          >
            <AppIcon name="info" :size="18" />
          </button>
          <span class="avatar" title="管理员" aria-label="管理员">管</span>
        </div>
      </header>

      <main id="main-content" tabindex="-1" :aria-busy="state.loading">
        <div class="page-heading">
          <div>
            <span class="eyebrow">SHITBOTULTRA / {{ state.route.id.toUpperCase() }}</span>
            <h1 id="page-title" tabindex="-1">{{ state.route.title }}</h1>
            <p class="muted">{{ state.route.description }}</p>
          </div>
          <button type="button" :disabled="state.loading || !page" @click="ctx.refreshPage()">
            <AppIcon name="refresh" :size="16" />
            刷新
          </button>
        </div>

        <p v-if="ctx.state.restartRequired" class="notice warning" role="status">
          配置已保存，等待宿主重启后生效。连接状态与业务操作仍使用当前运行配置。
        </p>

        <div v-if="state.changedNotice" class="notice" role="status">
          <strong>管理 Token 已更新并保存：</strong>
          <p>请妥善保存新 Token（已同步写入 <code>secrets/admin.token</code>）：<code>{{ state.changedNotice }}</code></p>
          <div class="actions">
            <button type="button" @click="copyChangedToken">复制 Token</button>
            <button type="button" @click="state.changedNotice = ''">我已保存</button>
          </div>
        </div>

        <p v-if="ctx.state.configurationError" class="notice error" role="alert">
          {{ ctx.state.configurationError }}
        </p>
        <p v-if="state.error" class="notice error" role="alert">{{ state.error }}</p>
        <p v-if="state.loading" class="loading" role="status">正在加载页面…</p>

        <div v-if="page" :inert="state.loading ? true : undefined">
          <component :is="page" :key="state.route.id" :context="ctx" />
        </div>

        <footer class="app-footer">
          <span>ShitBot-Team and contributors</span>
          <a href="#/about" @click.prevent="navigate('about')">ShitBotUltra · AGPL-3.0-only</a>
        </footer>
      </main>
    </div>

    <UiModal
      v-if="ctx.state.mustChangeToken"
      title="安全设置：修改默认管理员 Token"
      :subtitle="ctx.state.publicListener ? '检测到当前正在非本机地址监听（开放公网），必须立即更换默认 Token（admin123）。' : '首次进入 WebUI 必须修改默认管理员 Token（admin123），以保护管理接口安全。'"
      size="sm"
      :dismissible="false"
      :busy="state.tokenBusy"
      :error="state.tokenError"
    >
      <form id="force-token-form" @submit.prevent="submitAdminToken">
        <div class="input-inline">
          <UiField
            label="新管理 Token *"
            v-model="state.newToken"
            :type="state.tokenReveal ? 'text' : 'password'"
            placeholder="至少 8 位字符，不能为 admin123"
            :required="true"
            :autofocus="true"
          />
          <button type="button" :disabled="state.tokenBusy" @click="generateStrongToken">随机生成</button>
        </div>
        <UiField
          label="确认新 Token *"
          v-model="state.confirmToken"
          :type="state.tokenReveal ? 'text' : 'password'"
          placeholder="再次输入新管理 Token"
          :required="true"
        />
        <div class="actions">
          <button type="button" :disabled="state.tokenBusy" @click="state.tokenReveal = !state.tokenReveal">
            {{ state.tokenReveal ? '隐藏字符' : '显示字符' }}
          </button>
          <p class="muted">更新后将直接写入 secrets/admin.token，后续刷新登录或开放公网请使用新 Token。</p>
        </div>
      </form>
      <template #footer>
        <button type="button" :disabled="state.tokenBusy" @click="ctx.logout()">退出登录</button>
        <button
          type="submit"
          form="force-token-form"
          class="primary"
          :disabled="state.tokenBusy || !state.newToken.trim() || !state.confirmToken.trim()"
        >
          {{ state.tokenBusy ? '正在保存…' : '保存新 Token 并继续' }}
        </button>
      </template>
    </UiModal>
  </div>
</template>
