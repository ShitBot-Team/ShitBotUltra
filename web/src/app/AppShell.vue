<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, shallowRef, watch, type Component } from 'vue';
import { coreAPI } from '@/api/core';
import AppIcon from '@/components/AppIcon.vue';
import QuickStartModal from '@/components/QuickStartModal.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiField from '@/components/UiField.vue';
import UiModal from '@/components/UiModal.vue';
import WhatsChangedModal from '@/components/WhatsChangedModal.vue';
import WsDisconnectModal from '@/components/WsDisconnectModal.vue';
import { configurationAPI } from '@/features/config/api';
import { useTheme } from '@/composables/useTheme';
import { askConfirm, resolveConfirm, useConfirmState } from '@/composables/useConfirm';
import UiConfirmModal from '@/components/UiConfirmModal.vue';
import { findRoute, groups, routes, type RouteDef } from './routes';
import type { AppContext, ReleaseNoteEntry } from '@/types/api';

const LAST_SEEN_VERSION_KEY = 'sbu.lastSeenCoreVersion';
const QUICK_START_DISMISSED_KEY = 'sbu.quickStartDismissed';
const SIDEBAR_COLLAPSED_KEY = 'sbu.sidebarCollapsedGroups';
const SEMVER_PATTERN = /^v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/;

const props = defineProps<{
  context: AppContext;
}>();

const ctx = props.context;
const theme = useTheme();
const confirmState = useConfirmState();
const dockIds = ['overview', 'nodes', 'adapters'] as const;
const dockRoutes = dockIds.map(id => findRoute(id)!);
const dockLabels = { overview: '概览', nodes: '服务器', adapters: '机器人' } as const;

const state = reactive<{
  route: RouteDef;
  search: string;
  searchOpen: boolean;
  searchIndex: number;
  error: string;
  loading: boolean;
  newToken: string;
  confirmToken: string;
  tokenBusy: boolean;
  tokenError: string;
  tokenReveal: boolean;
  changedNotice: string;
  tasksOpen: boolean;
  appearanceOpen: boolean;
  whatsChangedOpen: boolean;
  whatsChangedLoading: boolean;
  whatsChangedError: string;
  whatsChangedFrom: string;
  whatsChangedTo: string;
  whatsChangedRepo: string;
  whatsChangedItems: ReleaseNoteEntry[];
  whatsChangedFallback: string;
  quickStartOpen: boolean;
  quickStartMode: 'prompt' | 'wizard';
}>({
  route: findRoute('overview')!,
  search: '',
  searchOpen: false,
  searchIndex: 0,
  error: '',
  loading: false,
  newToken: '',
  confirmToken: '',
  tokenBusy: false,
  tokenError: '',
  tokenReveal: false,
  changedNotice: '',
  tasksOpen: false,
  appearanceOpen: false,
  whatsChangedOpen: false,
  whatsChangedLoading: false,
  whatsChangedError: '',
  whatsChangedFrom: '',
  whatsChangedTo: '',
  whatsChangedRepo: '',
  whatsChangedItems: [],
  whatsChangedFallback: '',
  quickStartOpen: false,
  quickStartMode: 'prompt',
});

const page = shallowRef<Component | null>(null);
let navigation = 0;
let disposed = false;
let lastCheckedVersion = '';

const groupLabelMap = new Map(groups.map(group => [group.id, group.label]));
const sidebarGroups = groups.map(group => ({
  ...group,
  routes: routes.filter(route => route.group === group.id),
}));
function loadCollapsedGroups(): string[] {
  try {
    const raw = localStorage.getItem(SIDEBAR_COLLAPSED_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed.filter(item => typeof item === 'string') : [];
  } catch {
    return [];
  }
}

const collapsedGroups = reactive(new Set<string>(loadCollapsedGroups()));
let searchTrigger: HTMLElement | null = null;

function persistCollapsedGroups() {
  try {
    localStorage.setItem(SIDEBAR_COLLAPSED_KEY, JSON.stringify(Array.from(collapsedGroups)));
  } catch {
    /* ignore storage errors */
  }
}

function toggleGroup(id: string) {
  if (collapsedGroups.has(id)) collapsedGroups.delete(id);
  else collapsedGroups.add(id);
  persistCollapsedGroups();
}

watch(() => state.route.group, group => {
  if (collapsedGroups.delete(group)) persistCollapsedGroups();
});
watch(() => state.searchIndex, async index => {
  await nextTick();
  document.getElementById(`quick-result-${index}`)?.scrollIntoView({ block: 'nearest' });
});

const searchResults = computed(() => {
  const query = state.search.trim().toLowerCase();
  return routes
    .map(route => ({
      route,
      groupLabel: groupLabelMap.get(route.group) || '控制台',
    }))
    .filter(
      item =>
        !query ||
        `${item.route.title} ${item.route.description} ${item.route.id} ${item.groupLabel}`
          .toLowerCase()
          .includes(query)
    );
});

const wsPillClass = computed(() => {
  const phase = ctx.state.ws.phase;
  if (phase === 'connected') return 'connected';
  if (phase === 'connecting') return 'connecting';
  if (phase === 'reconnecting') return 'reconnecting';
  return 'disconnected';
});

const wsPillLabel = computed(() => {
  const ws = ctx.state.ws;
  if (ws.phase === 'connected') return 'WS 已连接';
  if (ws.phase === 'reconnecting') return `WS 重连中 · ${ws.nextRetrySeconds}s`;
  if (ws.phase === 'connecting') return 'WS 连接中';
  return 'WS 已断开';
});

const wsPillTitle = computed(() =>
  ctx.state.ws.phase === 'connected'
    ? 'WebSocket 实时通道已连接，点击查看事件记录'
    : 'WebSocket 实时通道未连接，点击打开重连面板'
);

function onWsPillClick() {
  if (ctx.state.ws.phase === 'connected') {
    navigate('events');
  } else {
    ctx.openWsModal();
  }
}

const bt = computed(() => ctx.state.browser?.task || { phase: 'idle', progress: 0 });
const up = computed(() => ctx.state.updates);
const updateAvailable = computed(() => !!up.value.release?.available);
const updateLatestVersion = computed(() => up.value.release?.version || '');
const browserBusy = computed(() => ['downloading', 'extracting', 'probing'].includes(bt.value.phase));
const updateBusy = computed(() => ['checking', 'downloading', 'handing_off'].includes(up.value.phase || ''));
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

async function openSearch(event?: MouseEvent) {
  if (state.searchOpen) return;
  if (state.quickStartOpen || state.whatsChangedOpen || ctx.state.wsModalOpen || (ctx.state.publicListener && ctx.state.mustChangeToken)) return;
  searchTrigger = event?.currentTarget instanceof HTMLElement
    ? event.currentTarget
    : (document.activeElement instanceof HTMLElement ? document.activeElement : null);
  state.tasksOpen = false;
  state.appearanceOpen = false;
  state.search = '';
  state.searchIndex = 0;
  state.searchOpen = true;
  await nextTick();
  const fromMobileDock = event?.currentTarget instanceof HTMLElement && event.currentTarget.id === 'dock-more';
  if (fromMobileDock) {
    document.querySelector<HTMLElement>('[aria-label="全部功能"] .modal-close')?.focus();
  } else {
    document.getElementById('quick-search-input')?.focus();
  }
}

function closeSearch() {
  state.searchOpen = false;
  void nextTick(() => searchTrigger?.focus());
}

function selectSearchResult(id: string) {
  closeSearch();
  void navigate(id);
}

function onSearchKeydown(event: KeyboardEvent) {
  const count = searchResults.value.length;
  if (event.key === 'ArrowDown') {
    event.preventDefault();
    if (count > 0) state.searchIndex = (state.searchIndex + 1) % count;
  } else if (event.key === 'ArrowUp') {
    event.preventDefault();
    if (count > 0) state.searchIndex = (state.searchIndex - 1 + count) % count;
  } else if (event.key === 'Enter' && count > 0) {
    event.preventDefault();
    const target = searchResults.value[state.searchIndex] || searchResults.value[0];
    if (target) selectSearchResult(target.route.id);
  }
}

watch(
  () => state.search,
  () => {
    state.searchIndex = 0;
  }
);

watch(
  () => ctx.state.wsModalOpen,
  open => {
    if (open) state.searchOpen = false;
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
    collapsedGroups.delete(route.group);
    navigation++;
    state.loading = false;
    state.searchOpen = false;
    if (!fromHash && location.hash !== '#/' + id) history.pushState(null, '', '#/' + id);
    return;
  }
  if (ctx.isDirty() && !(await askConfirm({
    title: '离开当前页面？',
    message: '当前页面有未保存的修改或正在处理的操作。确定离开吗？',
    confirmLabel: '离开页面',
    cancelLabel: '留在此页',
    danger: true,
  }))) {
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
    state.tasksOpen = false;
    state.appearanceOpen = false;
    state.searchOpen = false;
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
    void openSearch();
  } else if (event.key === 'Escape' && state.searchOpen) {
    event.preventDefault();
    closeSearch();
  } else if (event.key === 'Escape' && state.tasksOpen) {
    event.preventDefault();
    state.tasksOpen = false;
  } else if (event.key === 'Escape' && state.appearanceOpen) {
    event.preventDefault();
    state.appearanceOpen = false;
  }
}

const onDocClick = (event: MouseEvent) => {
  const target = event.target as HTMLElement | null;
  if (state.tasksOpen && !target?.closest?.('.topbar-task-wrap')) state.tasksOpen = false;
  if (state.appearanceOpen && !target?.closest?.('.topbar-appearance-wrap')) state.appearanceOpen = false;
};

async function checkCoreVersionChangelog(rawVersion?: string) {
  const current = (rawVersion || '').trim();
  if (!current || lastCheckedVersion === current) return;
  let lastSeen = '';
  try {
    lastSeen = (localStorage.getItem(LAST_SEEN_VERSION_KEY) || '').trim();
  } catch {
    /* ignore */
  }
  if (lastSeen === current) {
    lastCheckedVersion = current;
    return;
  }
  const currentIsSemver = SEMVER_PATTERN.test(current);
  if (!currentIsSemver && !lastSeen) {
    return;
  }
  lastCheckedVersion = current;

  const fromParam = SEMVER_PATTERN.test(lastSeen) ? lastSeen : '';
  state.whatsChangedFrom = fromParam || lastSeen;
  state.whatsChangedTo = current;
  state.whatsChangedRepo = ctx.state.updates?.repository || '';
  state.whatsChangedError = '';
  state.whatsChangedFallback = '';
  state.whatsChangedItems = [];

  if (!currentIsSemver) {
    if (lastSeen) {
      state.whatsChangedFallback = `Core 版本已从 ${lastSeen} 变更为 ${current}。`;
      state.whatsChangedOpen = true;
    }
    return;
  }

  state.whatsChangedLoading = true;
  try {
    const res = await coreAPI().updateChangelog(fromParam, current);
    if (disposed) return;
    const items = Array.isArray(res.items) ? res.items : [];
    state.whatsChangedItems = items;
    state.whatsChangedFrom = res.from_version || fromParam || lastSeen;
    state.whatsChangedTo = res.to_version || current;
    state.whatsChangedRepo = res.repository || state.whatsChangedRepo;
    if (items.length > 0) {
      state.whatsChangedOpen = true;
    } else if (lastSeen) {
      state.whatsChangedFallback = `Core 已从 ${lastSeen} 更新至 ${current}。当前宿主未启用在线更新源或暂无发行说明。`;
      state.whatsChangedOpen = true;
    } else {
      try {
        localStorage.setItem(LAST_SEEN_VERSION_KEY, current);
      } catch {
        /* ignore */
      }
    }
  } catch {
    if (disposed) return;
    if (lastSeen) {
      state.whatsChangedFallback = `Core 已从 ${lastSeen} 更新至 ${current}（无法拉取在线更新日志，请前往版本与更新页面查看）。`;
      state.whatsChangedOpen = true;
    }
  } finally {
    if (!disposed) state.whatsChangedLoading = false;
  }
}

function acknowledgeWhatsChanged() {
  const ver = (state.whatsChangedTo || ctx.state.status.version || '').trim();
  if (ver) {
    try {
      localStorage.setItem(LAST_SEEN_VERSION_KEY, ver);
    } catch {
      /* ignore */
    }
  }
  state.whatsChangedOpen = false;
}

watch(
  () => ctx.state.status.version,
  version => {
    void checkCoreVersionChangelog(version);
  },
  { immediate: true }
);

function openQuickStart(mode: 'prompt' | 'wizard' = 'wizard') {
  state.searchOpen = false;
  state.tasksOpen = false;
  state.appearanceOpen = false;
  state.quickStartMode = mode;
  state.quickStartOpen = true;
}

async function checkQuickStartOnLaunch() {
  if (ctx.state.configurationError || (ctx.state.publicListener && ctx.state.mustChangeToken)) return;
  let dismissed = false;
  try {
    dismissed = localStorage.getItem(QUICK_START_DISMISSED_KEY) === '1';
  } catch {
    /* ignore */
  }
  if (dismissed) return;
  try {
    const doc = await configurationAPI().settings();
    if (disposed || state.quickStartOpen || ctx.state.configurationError) return;
    if ((doc.config.nodes?.length || 0) === 0 && (doc.config.connections?.length || 0) === 0) {
      openQuickStart('prompt');
    }
  } catch {
    /* ignore transient startup check errors */
  }
}

onMounted(() => {
  ctx.setNavigate(navigate);
  onHashChange();
  void checkQuickStartOnLaunch();
  window.addEventListener('hashchange', onHashChange);
  window.addEventListener('beforeunload', onBeforeUnload);
  window.addEventListener('keydown', onKeydown);
  window.addEventListener('click', onDocClick);
});

onBeforeUnmount(() => {
  disposed = true;
  navigation++;
  window.removeEventListener('hashchange', onHashChange);
  window.removeEventListener('beforeunload', onBeforeUnload);
  window.removeEventListener('keydown', onKeydown);
  window.removeEventListener('click', onDocClick);
  ctx.setNavigate(() => {});
});

async function logout() {
  if (!ctx.isDirty() || await askConfirm({
    title: '退出连接？',
    message: '退出将丢弃当前页面未保存的草稿。确定继续吗？',
    confirmLabel: '退出连接',
    cancelLabel: '继续编辑',
    danger: true,
  })) {
    ctx.logout();
  }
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
  <div class="shell">
    <a href="#main-content" class="skip-link" @click.prevent="skipToMain">跳到主要内容</a>
    <aside class="console-sidebar" aria-label="桌面侧栏" :inert="state.searchOpen">
      <a class="brand" href="#/overview" @click.prevent="navigate('overview')">
        <img src="/logo.png" alt="" width="28" height="28">
        <span>ShitBotUltra</span>
      </a>
      <button class="sidebar-search" type="button" aria-haspopup="dialog" @click="openSearch">
        <AppIcon name="search" :size="16" />
        <span>查找功能</span>
        <kbd aria-hidden="true">Ctrl K</kbd>
      </button>

      <nav aria-label="主要导航" class="sidebar-navigation">
        <section v-for="group in sidebarGroups" :key="group.id" class="sidebar-group">
          <button
            type="button"
            class="sidebar-group-label"
            :class="{ 'group-current': group.id === state.route.group }"
            :aria-expanded="!collapsedGroups.has(group.id)"
            :aria-controls="`sidebar-${group.id}`"
            @click="toggleGroup(group.id)"
          >
            {{ group.label }}
            <AppIcon :name="collapsedGroups.has(group.id) ? 'chevron' : 'chevronDown'" :size="14" />
          </button>
          <div v-show="!collapsedGroups.has(group.id)" :id="`sidebar-${group.id}`">
            <a
              v-for="route in group.routes"
              :key="route.id"
              :href="`#/${route.id}`"
              class="sidebar-link"
              :aria-current="state.route.id === route.id ? 'page' : undefined"
              @click.prevent="navigate(route.id)"
            >
              <AppIcon :name="route.icon" :size="17" />
              {{ route.title }}
            </a>
          </div>
        </section>
      </nav>
      <div class="sidebar-footer">
        <button type="button" class="sidebar-link" @click="logout">
          <AppIcon name="logout" :size="16" /> 退出连接
        </button>
      </div>
    </aside>
    <div class="workspace" :inert="state.searchOpen">
      <header class="topbar">
        <a class="brand mobile-brand" href="#/overview" @click.prevent="navigate('overview')">
          <img src="/logo.png" alt="" width="26" height="26">
          <span>ShitBotUltra</span>
        </a>
        <span class="desktop-crumb">{{ groupLabelMap.get(state.route.group) }}</span>
        <div class="topbar-actions">
          <button
            type="button"
            class="topbar-quickstart-button"
            title="打开快速开始向导"
            @click="openQuickStart('wizard')"
          >
            <AppIcon name="sparkles" :size="14" />
            <span>快速开始</span>
          </button>
          <button
            v-if="ctx.state.publicListener"
            type="button"
            class="topbar-listener-pill"
            title="当前开放远程监听，点击查看配置"
            @click="navigate('config')"
          >
            <AppIcon name="globe" :size="13" />
            <span>远程监听</span>
          </button>
          <button
            type="button"
            v-if="ctx.state.ws.phase !== 'connected'"
            :class="['topbar-ws-pill', wsPillClass]"
            :title="wsPillTitle"
            @click="onWsPillClick"
          >
            {{ wsPillLabel }}
          </button>

          <div v-if="activeCount || up.last_error || updateAvailable" class="topbar-task-wrap">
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
                  <UiBadge :tone="up.last_error ? 'danger' : updateAvailable ? 'accent' : ''">
                    {{ updateAvailable ? `发现新版本 ${updateLatestVersion}` : up.phase || '空闲' }}
                  </UiBadge>
                </div>
                <p class="muted">
                  {{ up.last_error ? `最后错误：${up.last_error}` : (up.current_version ? `当前版本 ${up.current_version}` : '暂无后台更新任务') }}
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

          <div class="topbar-appearance-wrap">
            <button
              :class="['icon-button', state.appearanceOpen && 'active']"
              type="button"
              title="外观"
              aria-label="外观"
              :aria-expanded="state.appearanceOpen"
              @click="state.appearanceOpen = !state.appearanceOpen; state.tasksOpen = false"
            >
              <AppIcon name="settings" :size="18" />
            </button>
            <div v-if="state.appearanceOpen" class="topbar-popover appearance-popover" role="dialog" aria-label="外观">
              <div class="topbar-popover-head">
                <strong>外观</strong>
                <UiBadge tone="accent">{{ theme.state.value === 'dark' ? '深色' : '浅色' }}</UiBadge>
              </div>
              <div class="theme-switch-pills">
                <button
                  type="button"
                  :class="['group-tab', theme.state.value === 'light' && 'active']"
                  :aria-pressed="theme.state.value === 'light'"
                  @click="theme.setTheme('light')"
                >
                  <AppIcon name="sun" :size="14" />
                  浅色
                </button>
                <button
                  type="button"
                  :class="['group-tab', theme.state.value === 'dark' && 'active']"
                  :aria-pressed="theme.state.value === 'dark'"
                  @click="theme.setTheme('dark')"
                >
                  <AppIcon name="moon" :size="14" />
                  深色
                </button>
              </div>
              <label class="blur-control">
                <div class="topbar-popover-row">
                  <strong>毛玻璃模糊度</strong>
                  <UiBadge>{{ theme.state.blur }} px</UiBadge>
                </div>
                <input
                  type="range"
                  class="glass-range"
                  min="0"
                  max="32"
                  step="2"
                  :value="theme.state.blur"
                  aria-label="毛玻璃模糊度"
                  @input="event => theme.setBlur(Number((event.target as HTMLInputElement).value))"
                >
                <div class="blur-scale muted">
                  <span>关闭</span>
                  <span></span>
                  <span>最强</span>
                </div>
              </label>
            </div>
          </div>

        </div>
      </header>

      <main id="main-content" tabindex="-1" :aria-busy="state.loading">
        <div class="page-heading">
          <div>
            <h1 id="page-title" tabindex="-1">{{ state.route.title }}</h1>
            <p v-if="state.route.id !== 'overview'" class="muted">{{ state.route.description }}</p>
          </div>
          <button type="button" :disabled="state.loading || !page" @click="ctx.refreshPage()">
            <AppIcon name="refresh" :size="16" />
            刷新
          </button>
        </div>

        <p v-if="ctx.state.restartRequired" class="notice warning" role="status">
          HTTP 监听或数据库存储配置已变更，需重启 Core 服务端切换底层连接。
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

    <nav class="glass-dock" aria-label="手机快捷导航" :inert="state.searchOpen">
      <a
        v-for="(route, index) in dockRoutes"
        :key="route.id"
        :href="`#/${route.id}`"
        :aria-current="state.route.id === route.id ? 'page' : undefined"
        @click.prevent="navigate(route.id)"
      >
        <AppIcon :name="route.icon" :size="19" />
        {{ dockLabels[dockIds[index]!] }}
      </a>
      <button id="dock-more" type="button" aria-haspopup="dialog" :aria-expanded="state.searchOpen" @click="openSearch">
        <AppIcon name="menu" :size="19" />
        全部功能
      </button>
    </nav>

    <UiModal
      v-if="ctx.state.publicListener && ctx.state.mustChangeToken"
      title="安全设置：修改默认管理员 Token"
      subtitle="检测到当前正在非本机地址监听（开放局域网或公网），必须立即更换默认 Token（admin123）。"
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

    <QuickStartModal
      v-if="state.quickStartOpen && !(ctx.state.publicListener && ctx.state.mustChangeToken)"
      :context="ctx"
      :initial-mode="state.quickStartMode"
      @close="state.quickStartOpen = false"
      @navigate="id => void navigate(id)"
    />

    <WhatsChangedModal
      v-if="state.whatsChangedOpen && !state.quickStartOpen && !(ctx.state.publicListener && ctx.state.mustChangeToken)"
      :from-version="state.whatsChangedFrom"
      :to-version="state.whatsChangedTo"
      :repository="state.whatsChangedRepo"
      :items="state.whatsChangedItems"
      :loading="state.whatsChangedLoading"
      :error="state.whatsChangedError"
      :fallback-message="state.whatsChangedFallback"
      acknowledge-label="我知道了"
      @acknowledge="acknowledgeWhatsChanged"
      @close="state.whatsChangedOpen = false"
    />

    <WsDisconnectModal
      v-if="ctx.state.wsModalOpen && !(ctx.state.publicListener && ctx.state.mustChangeToken)"
      :context="ctx"
      @logout="logout"
    />

    <UiModal
      v-if="state.searchOpen && !state.quickStartOpen && !ctx.state.wsModalOpen && !(ctx.state.publicListener && ctx.state.mustChangeToken)"
      title="全部功能"
      subtitle="搜索或选择页面 · Ctrl K"
      size="sm"
      @close="closeSearch"
    >
      <label class="quick-search-field">
        <AppIcon name="search" :size="16" />
        <input
          id="quick-search-input"
          type="search"
          placeholder="查找功能页面…"
          aria-label="查找功能页面"
          :value="state.search"
          @input="event => state.search = (event.target as HTMLInputElement).value"
          @keydown="onSearchKeydown"
        >
        <kbd aria-hidden="true">Esc</kbd>
      </label>
      <div v-if="searchResults.length" class="quick-search-list" role="listbox" aria-label="功能页面列表">
        <template v-for="({ route, groupLabel }, index) in searchResults" :key="route.id">
          <div v-if="index === 0 || route.group !== searchResults[index - 1]?.route.group"
               class="search-group-label" aria-hidden="true">{{ groupLabel }}</div>
          <button
            type="button"
            role="option"
            :id="`quick-result-${index}`"
            :aria-selected="index === state.searchIndex"
            :class="['quick-search-item', index === state.searchIndex && 'active', state.route.id === route.id && 'current']"
            @mouseenter="state.searchIndex = index"
            @click="selectSearchResult(route.id)"
          >
            <span class="quick-search-icon">
              <AppIcon :name="route.icon" :size="17" />
            </span>
            <span class="quick-search-copy">
              <strong>{{ route.title }}</strong>
              <small>{{ route.description }}</small>
            </span>
          </button>
        </template>
      </div>
      <p v-else class="quick-search-empty muted" role="status">没有匹配的功能页面</p>
      <template #footer>
        <button type="button" @click="logout">退出连接</button>
      </template>
    </UiModal>

    <UiConfirmModal
      v-if="confirmState"
      :title="confirmState.title"
      :message="confirmState.message"
      :confirm-label="confirmState.confirmLabel"
      :cancel-label="confirmState.cancelLabel"
      :danger="confirmState.danger"
      @confirm="resolveConfirm(true)"
      @cancel="resolveConfirm(false)"
    />
  </div>
</template>
