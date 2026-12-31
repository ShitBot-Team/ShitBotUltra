<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import AppIcon, { type IconName } from '@/components/AppIcon.vue';
import PageShell from '@/components/PageShell.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCheckbox from '@/components/UiCheckbox.vue';
import UiEmpty from '@/components/UiEmpty.vue';
import UiModal from '@/components/UiModal.vue';
import UiStatusBadge from '@/components/UiStatusBadge.vue';
import UiTable from '@/components/UiTable.vue';
import { coreAPI } from '@/api/core';
import { usePage } from '@/composables/usePage';
import {
  eventLabel,
  eventLevel,
  eventLevelLabel,
  eventLevelTone,
} from '@/utils/events';
import { clone, date, duration } from '@/utils/format';
import { compatLabel, compatTone, nodeVersionSummary } from '@/utils/compatibility';
import type {
  AdapterConnection,
  AppContext,
  AppEvent,
  Dashboard,
  HostMetrics,
  NodeConnection,
} from '@/types/api';

const props = defineProps<{
  context: AppContext;
}>();

interface OverviewPrefs {
  showMetrics: boolean;
  showCoreHost: boolean;
  showServerCards: boolean;
  showNetworks: boolean;
  showConnections: boolean;
  showShortcuts: boolean;
  showEvents: boolean;
  showSetup: boolean;
  autoRefresh: boolean;
  hiddenNodes: string[];
}

const PREFS_KEY = 'sbu.overview.prefs';

function defaultPrefs(): OverviewPrefs {
  return {
    showMetrics: true,
    showCoreHost: true,
    showServerCards: true,
    showNetworks: true,
    showConnections: true,
    showShortcuts: true,
    showEvents: true,
    showSetup: true,
    autoRefresh: true,
    hiddenNodes: [],
  };
}

function loadPrefs(): OverviewPrefs {
  try {
    const raw = localStorage.getItem(PREFS_KEY);
    if (!raw) return defaultPrefs();
    const parsed = JSON.parse(raw) as Partial<OverviewPrefs>;
    return {
      ...defaultPrefs(),
      ...parsed,
      hiddenNodes: Array.isArray(parsed.hiddenNodes) ? parsed.hiddenNodes.map(String) : [],
    };
  } catch {
    return defaultPrefs();
  }
}

const prefs = reactive<OverviewPrefs>(loadPrefs());
const prefsModalOpen = ref(false);

function savePrefs() {
  try {
    localStorage.setItem(PREFS_KEY, JSON.stringify(prefs));
  } catch {
    /* ignore storage errors */
  }
}

function setPrefFlag<K extends keyof Omit<OverviewPrefs, 'hiddenNodes'>>(key: K, value: boolean) {
  prefs[key] = value;
  savePrefs();
}

function toggleNodeHidden(nodeID: string, hidden: boolean) {
  const next = hidden
    ? Array.from(new Set([...prefs.hiddenNodes, nodeID]))
    : prefs.hiddenNodes.filter(id => id !== nodeID);
  prefs.hiddenNodes = next;
  savePrefs();
}

function resetPrefs() {
  Object.assign(prefs, defaultPrefs());
  savePrefs();
}

const protocolNames: Record<string, string> = {
  'onebot.v11': 'OneBot v11',
  'qq.official': 'QQ 官方机器人',
  discord: 'Discord',
};

const identityModeNames: Record<string, string> = {
  offline: '离线身份',
  online: '正版身份',
  forwarded: '代理转发身份',
};

const summary = ref<Dashboard | null>(null);
const pausedSnapshot = ref<{
  hostMetrics?: HostMetrics;
  nodes: NodeConnection[];
  adapters: AdapterConnection[];
} | null>(null);

const dashboardRefreshEvents = new Set([
  'players.changed',
  'bindings.changed',
  'blacklist.changed',
  'config.saved',
  'reset',
]);
let dashboardTimer: ReturnType<typeof setTimeout> | undefined;

const view = usePage(props.context, {
  load: async () => {
    const [dashboard] = await Promise.all([api.dashboard(), props.context.refresh()]);
    summary.value = dashboard;
    if (!prefs.autoRefresh) {
      capturePausedSnapshot();
    }
  },
  dispose: () => {
    if (dashboardTimer !== undefined) {
      clearTimeout(dashboardTimer);
      dashboardTimer = undefined;
    }
  },
});

const api = coreAPI(view.signal);

const data = computed(() => summary.value);
const live = computed(() => props.context.state);
const liveHostMetrics = computed(() => live.value.status.host_metrics || data.value?.host_metrics);
const liveNodes = computed<NodeConnection[]>(() =>
  live.value.ws.everConnected
    ? live.value.connections.nodes
    : (data.value?.node_statuses || live.value.connections.nodes || [])
);
const liveAdapters = computed<AdapterConnection[]>(() => live.value.connections.adapters || []);

function capturePausedSnapshot() {
  pausedSnapshot.value = {
    hostMetrics: liveHostMetrics.value ? clone(liveHostMetrics.value) : undefined,
    nodes: clone(liveNodes.value),
    adapters: clone(liveAdapters.value),
  };
}

function scheduleDashboardRefresh() {
  if (dashboardTimer !== undefined) clearTimeout(dashboardTimer);
  dashboardTimer = setTimeout(() => {
    dashboardTimer = undefined;
    if (!prefs.autoRefresh || view.task.busy || document.hidden) return;
    api
      .dashboard()
      .then(d => {
        if (!prefs.autoRefresh) return;
        summary.value = d;
      })
      .catch(() => {
        /* leave current snapshot intact on transient read error */
      });
  }, 300);
}

watch(
  () => prefs.autoRefresh,
  (enabled, prev) => {
    if (!enabled) {
      capturePausedSnapshot();
    } else {
      pausedSnapshot.value = null;
      if (prev !== undefined) {
        scheduleDashboardRefresh();
      }
    }
  },
  { immediate: true }
);

watch(
  () => props.context.state.events[0],
  event => {
    if (!event || !prefs.autoRefresh) return;
    if (dashboardRefreshEvents.has(event.type)) {
      scheduleDashboardRefresh();
    }
  }
);

const hostMetrics = computed(() =>
  prefs.autoRefresh
    ? liveHostMetrics.value
    : (pausedSnapshot.value ? pausedSnapshot.value.hostMetrics : liveHostMetrics.value)
);
const nodes = computed<NodeConnection[]>(() =>
  prefs.autoRefresh
    ? liveNodes.value
    : (pausedSnapshot.value ? pausedSnapshot.value.nodes : liveNodes.value)
);
const visibleNodes = computed(() => nodes.value.filter(n => !prefs.hiddenNodes.includes(n.id)));
const hiddenCount = computed(() => nodes.value.filter(n => prefs.hiddenNodes.includes(n.id)).length);
const adapters = computed(() =>
  prefs.autoRefresh
    ? liveAdapters.value
    : (pausedSnapshot.value ? pausedSnapshot.value.adapters : liveAdapters.value)
);
const connectedNodes = computed(() => nodes.value.filter(node => node.connected).length);
const connectedAdapters = computed(
  () => adapters.value.filter(adapter => adapter.state === 'connected').length
);
const offlineNodes = computed(() => nodes.value.length - connectedNodes.value);
const offlineAdapters = computed(() => adapters.value.length - connectedAdapters.value);
const incompatibleNodes = computed(() =>
  nodes.value.filter(node => node.compatibility?.status === 'incompatible')
);
const outdatedNodes = computed(() =>
  nodes.value.filter(node => node.compatibility?.status === 'outdated')
);
const recentEvents = computed(() =>
  live.value.events.filter(event => event.type !== 'connections').slice(0, 5)
);

const otherMetrics = computed(() => [
  { label: '服务器', value: `${connectedNodes.value} / ${nodes.value.length}`, icon: 'server' as const, route: 'nodes' },
  { label: '机器人', value: `${connectedAdapters.value} / ${adapters.value.length}`, icon: 'plug' as const, route: 'adapters' },
]);
interface SetupStep {
  title: string;
  text: string;
  complete: boolean;
  route: string;
}

const steps = computed<SetupStep[]>(() => {
  const d = data.value;
  if (!d) return [];
  return [
    {
      title: '划分群组与节点',
      text: d.nodes ? `已配置 ${d.networks.length} 个群组 · ${d.nodes} 个节点` : '设置服务器群组、节点与连接凭据',
      complete: d.nodes > 0,
      route: 'groups',
    },
    {
      title: '连接机器人',
      text: d.enabled_adapters ? `已启用 ${d.enabled_adapters} 个适配器` : '配置 OneBot、QQ 官方或 Discord',
      complete: d.enabled_adapters > 0,
      route: 'adapters',
    },
    {
      title: '设置消息路由',
      text: d.routes ? `已配置 ${d.routes} 条路由` : '关联目标会话、群组与命令权限',
      complete: d.routes > 0,
      route: 'routes',
    },
  ];
});

interface ShortcutItem {
  id: string;
  title: string;
  detail: string;
  kind: IconName;
}

const shortcuts = computed<ShortcutItem[]>(() => [
  { id: 'groups', title: '服务器群组', detail: '群组策略与隔离名单', kind: 'server' },
  { id: 'bindings', title: '绑定与白名单', detail: '管理玩家准入', kind: 'link' },
  { id: 'routes', title: '消息路由', detail: '连接游戏与会话', kind: 'route' },
  { id: 'tasks', title: '定时任务', detail: '安排自动执行', kind: 'clock' },
]);

function protocolName(type: string): string {
  return protocolNames[type] || type;
}

function identityModeName(mode: string): string {
  return identityModeNames[mode] || mode;
}

function eventTime(event: AppEvent): string | undefined {
  return (event as AppEvent & { time?: string }).time ?? event.at;
}

function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return '—';
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(0)} KiB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GiB`;
}

function decimalMetric(value: number | null | undefined, suffix = ''): string {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0
    ? `${value.toFixed(1)}${suffix}`
    : '—';
}

function onlinePlayers(node: NodeConnection): string {
  const metrics = node.connected ? node.telemetry : undefined;
  if (!metrics || !Number.isFinite(metrics.online_players) || metrics.online_players < 0) return '—';
  return metrics.max_players > 0 ? `${metrics.online_players} / ${metrics.max_players}` : String(metrics.online_players);
}

function sampleHint(node: NodeConnection): string | undefined {
  if (!node.connected) return '节点未连接，暂无实时指标';
  return node.telemetry?.measured_at ? `采样时间：${date(node.telemetry.measured_at)}` : '节点已连接，尚未上报性能指标';
}

function memoryPercent(used?: number, max?: number): number {
  if (!used || !max || max <= 0) return 0;
  return Math.min(100, Math.max(0, Math.round((used / max) * 100)));
}

function uptimeText(): string {
  const sec = hostMetrics.value?.uptime_seconds;
  if (typeof sec === 'number' && Number.isFinite(sec)) {
    return sec < 60 ? 'Core 刚刚启动' : `已运行 ${duration(sec)}`;
  }
  const startedAt = live.value.status.started_at;
  const elapsed = startedAt
    ? Math.max(0, Math.floor((Date.now() - new Date(startedAt).getTime()) / 1000))
    : NaN;
  if (!Number.isFinite(elapsed)) return '启动时间未提供';
  return elapsed < 60 ? 'Core 刚刚启动' : `已运行 ${duration(elapsed)}`;
}

function navigate(id: string) {
  void props.context.navigate(id);
}
</script>

<template>
  <PageShell :task="view.task">
    <section class="card pulse-card" aria-label="运行摘要">
      <div class="pulse-main">
        <div class="pulse-caption">
          <UiStatusBadge :value="live.status.state" />
          <small v-if="uptimeText()" class="muted">{{ uptimeText() }}</small>
          <UiBadge v-if="!prefs.autoRefresh" tone="warning">已暂停</UiBadge>
        </div>
        <template v-if="prefs.showMetrics">
          <div class="player-count">{{ data?.counts.online ?? '—' }}</div>
          <a href="#/players" @click.prevent="navigate('players')">在线玩家 <AppIcon name="arrow" :size="14" /></a>
        </template>
      </div>
      <div v-if="prefs.showMetrics" class="pulse-links">
        <a v-for="metric in otherMetrics" :key="metric.route" :href="`#/${metric.route}`" @click.prevent="navigate(metric.route)">
          <AppIcon :name="metric.icon" :size="18" />
          <span>{{ metric.label }}</span>
          <strong>{{ data ? metric.value : '—' }}</strong>
        </a>
      </div>
    </section>
    <div v-if="incompatibleNodes.length" class="notice error dashboard-alert" role="alert">
      <p>
        {{ incompatibleNodes.length }} 个游戏节点因版本不适配被拒绝连接（Core 可能已发生破坏性更新），请前往更新 MC API / 游戏端插件。
      </p>
      <div class="actions">
        <button class="text-link" type="button" @click="navigate('nodes')">
          查看不兼容节点
          <AppIcon name="arrow" />
        </button>
      </div>
    </div>
    <div v-else-if="outdatedNodes.length" class="notice warning dashboard-alert" role="status">
      <p>
        {{ outdatedNodes.length }} 个已连接的游戏节点有新版本可用，当前仍可正常运行。
      </p>
      <div class="actions">
        <button class="text-link" type="button" @click="navigate('nodes')">
          查看版本详情
          <AppIcon name="arrow" />
        </button>
      </div>
    </div>
    <div v-if="offlineNodes || offlineAdapters" class="notice warning dashboard-alert" role="status">
      <p>
        {{
          [
            offlineNodes ? `${offlineNodes} 个游戏节点尚未连接` : '',
            offlineNodes && offlineAdapters ? '，' : '',
            offlineAdapters ? `${offlineAdapters} 个已启用机器人尚未连接` : '',
            '。',
          ].join('')
        }}
      </p>
      <div class="actions">
        <button v-if="offlineNodes" class="text-link" type="button" @click="navigate('nodes')">
          查看节点
          <AppIcon name="arrow" />
        </button>
        <button v-if="offlineAdapters" class="text-link" type="button" @click="navigate('adapters')">
          查看机器人
          <AppIcon name="arrow" />
        </button>
      </div>
    </div>

    <section v-if="prefs.showCoreHost" class="card runtime-summary" aria-labelledby="core-runtime-title">
      <h2 id="core-runtime-title"><AppIcon name="activity" :size="18" /> Core 资源占用</h2>
      <dl class="host-summary">
        <div><dt>CPU</dt><dd>{{ decimalMetric(hostMetrics?.cpu_percent, '%') }}</dd></div>
        <div><dt>进程内存（RSS）</dt><dd>{{ formatBytes(hostMetrics?.memory_rss_bytes) }}</dd></div>
      </dl>
    </section>

    <section v-if="prefs.showServerCards" class="card runtime-summary" aria-labelledby="server-runtime-title">
      <div class="runtime-header">
        <h2 id="server-runtime-title"><AppIcon name="server" :size="18" /> 服务器运行状态</h2>
        <a href="#/nodes" @click.prevent="navigate('nodes')">管理服务器 <AppIcon name="arrow" :size="14" /></a>
      </div>
      <table v-if="visibleNodes.length" class="runtime-table">
        <thead>
          <tr><th scope="col">服务器</th><th scope="col">状态</th><th scope="col">在线人数</th><th scope="col">TPS</th><th scope="col" class="runtime-mspt">MSPT</th></tr>
        </thead>
        <tbody>
          <tr v-for="node in visibleNodes" :key="node.id" :title="sampleHint(node)">
            <th scope="row">
              <strong>{{ node.server_id || node.id }}</strong>
              <small class="muted">{{ [node.network_id, node.id !== node.server_id ? node.id : '', nodeVersionSummary(node) !== '—' ? nodeVersionSummary(node) : ''].filter(Boolean).join(' / ') }}</small>
            </th>
            <td>
              <span class="node-status-badges">
                <UiStatusBadge :value="node.connected ? 'connected' : 'offline'" />
                <UiBadge
                  v-if="node.compatibility && (node.compatibility.status === 'incompatible' || node.compatibility.status === 'outdated' || node.compatibility.status === 'latest')"
                  :tone="compatTone(node.compatibility.status)"
                >
                  {{ compatLabel(node.compatibility.status) }}
                </UiBadge>
              </span>
            </td>
            <td>{{ onlinePlayers(node) }}</td>
            <td>{{ decimalMetric(node.connected ? node.telemetry?.tps : undefined) }}</td>
            <td class="runtime-mspt">{{ decimalMetric(node.connected ? node.telemetry?.mspt : undefined, ' ms') }}</td>
          </tr>
        </tbody>
      </table>
      <p v-else class="muted runtime-empty">
        {{ hiddenCount > 0 ? '所有服务器已隐藏。' : data ? '尚未配置服务器。' : '正在读取服务器状态…' }}
        <button v-if="hiddenCount > 0" type="button" class="text-link" @click="prefs.hiddenNodes = []; savePrefs()">显示全部</button>
      </p>
      <p v-if="visibleNodes.some(node => node.connected && node.telemetry?.tps == null)" class="muted runtime-note">
        “—” 表示未收到数据。TPS 需要节点支持并允许 <code>tps.read</code>。
      </p>
    </section>

    <section v-if="prefs.showSetup && data && (data.nodes === 0 || data.enabled_adapters === 0)" class="card setup-card">
      <div class="setup-card-head">
        <div>
          <h2>开始连接你的服务器</h2>
          <p class="muted">完成以下 3 步即可连通游戏服与机器人，保存后立即热更新生效。</p>
        </div>
      </div>
      <div class="step-list">
        <div
          v-for="(step, index) in steps"
          :key="step.route"
          :class="['setup-step', step.complete && 'complete']"
        >
          <strong :aria-label="step.complete ? '已配置' : `步骤 ${index + 1}`">
            <AppIcon v-if="step.complete" name="check" />
            <template v-else>{{ index + 1 }}</template>
          </strong>
          <div>
            <h3>{{ step.title }}</h3>
            <p class="muted">{{ step.text }}</p>
          </div>
          <button class="text-link" type="button" @click="navigate(step.route)">
            {{ step.complete ? '查看设置' : '前往配置' }}
            <AppIcon name="arrow" />
          </button>
        </div>
      </div>
    </section>

    <details class="overview-details">
      <summary>运行详情</summary>
      <div class="overview-preferences actions">
        <button type="button" @click="prefsModalOpen = true">显示设置</button>
        <button v-if="hiddenCount > 0" type="button" @click="prefs.hiddenNodes = []; savePrefs()">
          恢复已隐藏的 {{ hiddenCount }} 台服务器
        </button>
      </div>
      <section v-if="prefs.showCoreHost" class="card">
        <div class="dashboard-card-heading">
          <h2>
            <AppIcon name="activity" />
            Core 主程序资源占用
          </h2>
          <button class="text-link" type="button" @click="prefsModalOpen = true">
            显示设置
            <AppIcon name="arrow" />
          </button>
        </div>
        <div v-if="hostMetrics" class="telemetry-stats">
          <div class="telemetry-stat">
            <span>Go 堆分配 / 系统申请</span>
            <strong>{{ formatBytes(hostMetrics.heap_alloc_bytes) }} / {{ formatBytes(hostMetrics.heap_sys_bytes) }}</strong>
          </div>
          <div class="telemetry-stat">
            <span>协程数 / CPU 核心 / 数据库</span>
            <strong>{{ hostMetrics.goroutines }} · {{ hostMetrics.num_cpu }}C · {{ (hostMetrics.database_driver || 'sqlite').toUpperCase() }}</strong>
          </div>
        </div>
        <p v-else class="muted">正在采集主程序运行指标…</p>
      </section>

      <section v-if="prefs.showServerCards" class="card">
        <div class="dashboard-card-heading">
          <h2>
            <AppIcon name="server" />
            服务器资源详情（{{ visibleNodes.length }} / {{ nodes.length }}）
          </h2>
          <div class="actions">
            <button v-if="hiddenCount > 0" class="text-link" type="button" @click="prefs.hiddenNodes = []; savePrefs()">
              显示全部 ({{ nodes.length }})
            </button>
            <button class="text-link" type="button" @click="navigate('groups')">
              群组详情
              <AppIcon name="arrow" />
            </button>
          </div>
        </div>
        <p class="dashboard-description">
          展示每个接入节点的实时 CPU、内存、TPS/MSPT 与在线人数；点击卡片右上角可单独隐藏不想展示的服务器。
        </p>

        <div v-if="visibleNodes.length" class="telemetry-grid">
          <article v-for="node in visibleNodes" :key="node.id" class="telemetry-card">
            <div class="telemetry-card-head">
              <div class="telemetry-card-title">
                <strong>{{ node.id }}</strong>
                <small>{{ node.network_id }} / {{ node.server_id }} · {{ node.platform || 'Minecraft' }}</small>
                <small v-if="nodeVersionSummary(node) !== '—'" class="muted">{{ nodeVersionSummary(node) }}</small>
              </div>
              <div class="actions">
                <UiBadge v-if="node.compatibility" :tone="compatTone(node.compatibility.status)">
                  {{ compatLabel(node.compatibility.status) }}
                </UiBadge>
                <UiStatusBadge :value="node.connected ? 'connected' : 'offline'" />
                <button
                  type="button"
                  class="icon-button"
                  title="在主界面隐藏此服务器"
                  aria-label="在主界面隐藏此服务器"
                  @click="toggleNodeHidden(node.id, true)"
                >
                  <AppIcon name="eyeOff" :size="15" />
                </button>
              </div>
            </div>

            <template v-if="node.connected && node.telemetry">
              <div class="telemetry-stats">
                <div class="telemetry-stat">
                  <span>在线人数</span>
                  <strong>{{ node.telemetry.online_players }} / {{ node.telemetry.max_players }}</strong>
                </div>
                <div class="telemetry-stat">
                  <span>TPS / MSPT</span>
                  <strong>
                    {{ node.telemetry.tps !== undefined && node.telemetry.tps !== null ? node.telemetry.tps.toFixed(1) : '—' }}
                    <template v-if="node.telemetry.mspt !== undefined && node.telemetry.mspt !== null">
                      / {{ node.telemetry.mspt.toFixed(1) }}ms
                    </template>
                  </strong>
                </div>
                <div class="telemetry-stat">
                  <span>游戏内存使用</span>
                  <strong>
                    {{ formatBytes(node.telemetry.used_memory_bytes) }}
                    <template v-if="node.telemetry.max_memory_bytes">
                      / {{ formatBytes(node.telemetry.max_memory_bytes) }}
                    </template>
                  </strong>
                </div>
                <div class="telemetry-stat">
                  <span>节点 CPU 占用</span>
                  <strong>
                    {{ node.telemetry.cpu_percent !== undefined && node.telemetry.cpu_percent !== null ? `${node.telemetry.cpu_percent.toFixed(1)}%` : '未上报' }}
                  </strong>
                </div>
              </div>

              <div v-if="node.telemetry.max_memory_bytes" class="telemetry-meter">
                <div class="telemetry-meter-head">
                  <span>JVM / 进程内存率</span>
                  <span>{{ memoryPercent(node.telemetry.used_memory_bytes, node.telemetry.max_memory_bytes) }}%</span>
                </div>
                <progress
                  class="progress"
                  :value="memoryPercent(node.telemetry.used_memory_bytes, node.telemetry.max_memory_bytes)"
                  max="100"
                />
              </div>

              <div v-if="node.telemetry.cpu_percent !== undefined && node.telemetry.cpu_percent !== null" class="telemetry-meter">
                <div class="telemetry-meter-head">
                  <span>CPU 负载</span>
                  <span>{{ Math.min(100, Math.round(node.telemetry.cpu_percent)) }}%</span>
                </div>
                <progress
                  class="progress"
                  :value="Math.min(100, Math.max(0, Math.round(node.telemetry.cpu_percent)))"
                  max="100"
                />
              </div>

              <small class="muted">采样时间：{{ date(node.telemetry.measured_at) }}</small>
            </template>
            <p v-else-if="node.connected" class="muted">
              节点在线，正在等待或采样遥测指标（需启用 <code>tps.read</code>）。
            </p>
            <p v-else class="muted">服务器离线，暂无实时性能与资源指标。</p>
          </article>
        </div>
        <UiEmpty
          v-else-if="nodes.length"
          title="已隐藏所有服务器卡片"
          text="所有接入服务器均已在“显示设置”中设为隐藏。"
        >
          <template #action>
            <button type="button" @click="prefs.hiddenNodes = []; savePrefs()">显示全部服务器</button>
          </template>
        </UiEmpty>
        <UiEmpty
          v-else
          title="尚未配置服务器节点"
          text="前往服务器群组或节点管理添加你的第一个 Minecraft 服务器。"
        >
          <template #action>
            <button type="button" class="primary" @click="navigate('groups')">前往服务器群组</button>
          </template>
        </UiEmpty>
      </section>

      <section v-if="prefs.showSetup && data && data.nodes > 0 && data.enabled_adapters > 0 && steps.some(step => !step.complete)" class="card setup-card">
        <div class="card-heading">
          <h2>开始连接你的服务器</h2>
          <p class="muted">配置保存后将立即热更新生效，无需重启 Core。下方步骤以当前运行配置为准。</p>
        </div>
        <div class="step-list">
          <div
            v-for="(step, index) in steps"
            :key="step.route"
            :class="['setup-step', step.complete && 'complete']"
          >
            <strong :aria-label="step.complete ? '已配置' : `步骤 ${index + 1}`">
              <AppIcon v-if="step.complete" name="check" />
              <template v-else>{{ index + 1 }}</template>
            </strong>
            <div>
              <h3>{{ step.title }}</h3>
              <p class="muted">{{ step.text }}</p>
            </div>
            <button class="text-link" type="button" @click="navigate(step.route)">
              {{ step.complete ? '查看设置' : '前往配置' }}
              <AppIcon name="arrow" />
            </button>
          </div>
        </div>
      </section>

      <div v-if="prefs.showNetworks || prefs.showConnections || prefs.showShortcuts || prefs.showEvents" class="dashboard-grid">
        <div v-if="prefs.showNetworks || prefs.showConnections">
          <section v-if="prefs.showNetworks" class="card">
            <div class="dashboard-card-heading">
              <h2>
                <AppIcon name="server" />
                服务器群组 / 网络
              </h2>
              <button class="text-link" type="button" @click="navigate('groups')">
                管理群组
                <AppIcon name="arrow" />
              </button>
            </div>
            <p class="dashboard-description">按自定义服务器群组隔离玩家统计、白名单与绑定规则。</p>
            <template v-if="data?.networks.length">
              <UiTable
                :headers="['群组', '玩家', '在线', '已绑定', '无账号名单', '节点']"
                :has-rows="true"
              >
                <tr v-for="network in data.networks" :key="network.id">
                  <td>
                    <span class="network-name">
                      <strong>{{ network.id }}</strong>
                      <small>{{ identityModeName(network.identity_mode) }}</small>
                    </span>
                  </td>
                  <td>
                    <span class="network-count">{{ network.counts.players }}</span>
                  </td>
                  <td>
                    <span class="network-count online">{{ network.counts.online }}</span>
                  </td>
                  <td>{{ network.counts.bound }}</td>
                  <td>{{ network.counts.whitelist_only }}</td>
                  <td>
                    <UiBadge :tone="network.connected === network.nodes ? 'success' : 'warning'">
                      {{ network.connected }} / {{ network.nodes }}
                    </UiBadge>
                  </td>
                </tr>
              </UiTable>
              <div class="network-card-meta">
                <span>历史未入名单玩家 {{ data.counts.unlisted }}</span>
                <span>统计读取于 {{ date(data.generated_at) }}</span>
              </div>
            </template>
            <UiEmpty
              v-else-if="data"
              title="还没有服务器群组"
              text="创建群组并关联服务器节点后，即可在这里查看群组数据。"
            >
              <template #action>
                <button class="text-link" type="button" @click="navigate('groups')">
                  前往配置
                  <AppIcon name="arrow" />
                </button>
              </template>
            </UiEmpty>
            <p v-else class="muted">正在读取群组数据…</p>
          </section>

          <section v-if="prefs.showConnections" class="card">
            <div class="dashboard-card-heading">
              <h2>
                <AppIcon name="activity" />
                连接状态
              </h2>
              <button class="text-link" type="button" @click="navigate('nodes')">
                管理节点
                <AppIcon name="arrow" />
              </button>
            </div>
            <div class="connection-columns">
              <div>
                <h3 class="connection-heading">
                  游戏节点<span>{{ connectedNodes }} / {{ nodes.length }}</span>
                </h3>
                <div v-if="nodes.length" class="status-list">
                  <div
                    v-for="node in nodes.slice(0, 6)"
                    :key="`node:${node.id}`"
                    class="status-row"
                  >
                    <span class="status-symbol">
                      <AppIcon name="server" />
                    </span>
                    <div class="status-copy">
                      <strong>{{ node.id }}</strong>
                      <small>{{ [node.platform || 'Minecraft', node.network_id].filter(Boolean).join(' · ') }}</small>
                    </div>
                    <UiStatusBadge :value="node.connected ? 'connected' : 'offline'" />
                  </div>
                </div>
                <p v-else class="connection-empty">还没有配置游戏节点</p>
                <button v-if="nodes.length > 6" class="text-link" type="button" @click="navigate('nodes')">
                  查看全部 {{ nodes.length }} 个节点
                  <AppIcon name="arrow" />
                </button>
              </div>

              <div>
                <h3 class="connection-heading">
                  机器人<span>{{ connectedAdapters }} / {{ adapters.length }}</span>
                </h3>
                <div v-if="adapters.length" class="status-list">
                  <div
                    v-for="adapter in adapters.slice(0, 6)"
                    :key="`adapter:${adapter.id}`"
                    class="status-row"
                  >
                    <span class="status-symbol">
                      <AppIcon name="plug" />
                    </span>
                    <div class="status-copy">
                      <strong>{{ adapter.id }}</strong>
                      <small>{{ protocolName(adapter.type) }}</small>
                    </div>
                    <UiStatusBadge :value="adapter.state" />
                  </div>
                </div>
                <p v-else class="connection-empty">还没有启用机器人连接</p>
                <p v-if="data" class="snapshot-note">
                  配置 {{ data.adapters }} 个 · 当前启用 {{ adapters.length }} 个
                </p>
                <button class="text-link" type="button" @click="navigate('adapters')">
                  管理机器人
                  <AppIcon name="arrow" />
                </button>
              </div>
            </div>
          </section>
        </div>

        <div v-if="prefs.showShortcuts || prefs.showEvents">
          <section v-if="prefs.showShortcuts" class="card">
            <div class="dashboard-card-heading">
              <h2>
                <AppIcon name="dashboard" />
                常用操作
              </h2>
            </div>
            <p class="dashboard-description">从配置到日常管理，一步到达。</p>
            <div class="shortcut-grid">
              <button
                v-for="item in shortcuts"
                :key="item.id"
                class="shortcut"
                type="button"
                @click="navigate(item.id)"
              >
                <AppIcon :name="item.kind" />
                <span>
                  <strong>{{ item.title }}</strong>
                  <small>{{ item.detail }}</small>
                </span>
                <span aria-hidden="true">↗</span>
              </button>
            </div>
          </section>

          <section v-if="prefs.showEvents" class="card">
            <div class="dashboard-card-heading">
              <h2>
                <AppIcon name="clock" />
                最近动态
              </h2>
              <button class="text-link" type="button" @click="navigate('events')">
                全部事件
                <AppIcon name="arrow" />
              </button>
            </div>
            <template v-if="recentEvents.length">
              <div
                v-for="(event, index) in recentEvents"
                :key="event.id ?? index"
                class="event-item"
              >
                <UiBadge :tone="eventLevelTone(eventLevel(event.type, event.data))">
                  {{ eventLevelLabel(eventLevel(event.type, event.data)) }}
                </UiBadge>
                <div>
                  <strong>{{ eventLabel(event.type, event.data) }}</strong>
                  <small>{{ date(eventTime(event)) }}</small>
                </div>
              </div>
            </template>
            <UiEmpty
              v-else
              title="等待新的动态"
              text="节点连接、配置保存等事件会显示在这里。"
            />
          </section>
        </div>
      </div>

    </details>

    <UiModal
      v-if="prefsModalOpen"
      title="主界面显示设置"
      subtitle="自主选择需要显示或隐藏的模块与具体服务器卡片；设置仅保留在当前浏览器本地。"
      size="sm"
      @close="prefsModalOpen = false"
    >
      <div class="form-section">
        <h3>模块卡片显隐</h3>
        <div class="form-grid">
          <UiCheckbox label="顶部概览指标" :model-value="prefs.showMetrics" @update:model-value="v => setPrefFlag('showMetrics', v)" />
          <UiCheckbox label="Core 主程序占用" :model-value="prefs.showCoreHost" @update:model-value="v => setPrefFlag('showCoreHost', v)" />
          <UiCheckbox label="各服务器实时卡片" :model-value="prefs.showServerCards" @update:model-value="v => setPrefFlag('showServerCards', v)" />
          <UiCheckbox label="群组与网络表格" :model-value="prefs.showNetworks" @update:model-value="v => setPrefFlag('showNetworks', v)" />
          <UiCheckbox label="连接状态列" :model-value="prefs.showConnections" @update:model-value="v => setPrefFlag('showConnections', v)" />
          <UiCheckbox label="常用操作" :model-value="prefs.showShortcuts" @update:model-value="v => setPrefFlag('showShortcuts', v)" />
          <UiCheckbox label="最近动态" :model-value="prefs.showEvents" @update:model-value="v => setPrefFlag('showEvents', v)" />
          <UiCheckbox label="新手指引" :model-value="prefs.showSetup" @update:model-value="v => setPrefFlag('showSetup', v)" />
          <UiCheckbox label="通过 WebSocket 实时更新指标与状态（每 2 秒）" :model-value="prefs.autoRefresh" @update:model-value="v => setPrefFlag('autoRefresh', v)" />
        </div>
      </div>

      <div v-if="nodes.length" class="form-section">
        <h3>逐台服务器显隐（勾选即显示）</h3>
        <div class="choice-list">
          <UiCheckbox
            v-for="node in nodes"
            :key="node.id"
            :label="`${node.id} (${node.network_id})`"
            :model-value="!prefs.hiddenNodes.includes(node.id)"
            @update:model-value="visible => toggleNodeHidden(node.id, !visible)"
          />
        </div>
      </div>

      <template #footer>
        <button type="button" @click="resetPrefs">恢复默认</button>
        <button type="button" class="primary" @click="prefsModalOpen = false">完成</button>
      </template>
    </UiModal>
  </PageShell>
</template>

<style scoped>
.pulse-card {
  display: grid;
  grid-template-columns: 1.5fr 1fr;
  gap: 24px;
  align-items: center;
  min-height: 228px;
  padding: clamp(18px, 4vw, 42px);
  border-radius: 26px;
  border-color: var(--glass-border);
}
.pulse-caption { display: flex; align-items: center; flex-wrap: wrap; gap: 9px; }
.player-count { font-size: clamp(56px, 9vw, 84px); font-weight: 650; letter-spacing: -.07em; line-height: 1.1; font-variant-numeric: tabular-nums; }
.pulse-main a { display: inline-flex; align-items: center; gap: 6px; text-decoration: none; }
.pulse-links { display: grid; gap: 3px; }
.pulse-links a { display: grid; grid-template-columns: auto 1fr auto; align-items: center; gap: 10px; padding: 12px 8px; color: var(--text); border-bottom: 1px solid var(--border); text-decoration: none; }
.pulse-links a:hover { color: var(--accent); }
.pulse-links strong { font-variant-numeric: tabular-nums; white-space: nowrap; }
.overview-details > summary { width: fit-content; padding: 8px 14px; background: var(--surface); border: 1px solid var(--border); border-radius: 999px; cursor: pointer; }
.overview-preferences { margin: 16px 0; }
.runtime-summary { padding: 16px clamp(12px, 3vw, 22px); }
.runtime-summary h2, .runtime-header { display: flex; align-items: center; gap: 8px; margin: 0; }
.runtime-header { justify-content: space-between; flex-wrap: wrap; }
.runtime-header a { display: inline-flex; gap: 4px; align-items: center; }
.host-summary { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; margin: 10px 0 0; }
.host-summary dt { font-size: 12px; color: var(--muted); }
.host-summary dd { margin: 1px 0 0; font-size: 20px; font-weight: 650; font-variant-numeric: tabular-nums; }
.runtime-table { width: 100%; border-collapse: collapse; table-layout: fixed; margin-top: 12px; }
.runtime-table th, .runtime-table td { padding: 8px 6px; border-bottom: 1px solid var(--border); text-align: left; vertical-align: middle; }
.runtime-table thead th { font-size: 11px; color: var(--muted); }
.runtime-table thead th:first-child { width: 35%; }
.runtime-table tbody th { font-weight: 500; overflow-wrap: anywhere; }
.runtime-table tbody th small { display: block; }
.runtime-table td { white-space: nowrap; font-variant-numeric: tabular-nums; }
.runtime-table tr:last-child td, .runtime-table tr:last-child th[scope='row'] { border-bottom: 0; }
.runtime-empty, .runtime-note { font-size: 12px; margin: 10px 0 0; }
.node-status-badges { display: inline-flex; flex-wrap: wrap; gap: 4px; align-items: center; }
@media (max-width: 560px) {
  .runtime-table .runtime-mspt { display: none; }
  .runtime-table th, .runtime-table td { padding-inline: 3px; }
  .runtime-table td { font-size: 12px; }
}
@media (max-width: 520px) {
  .pulse-card { grid-template-columns: 1fr; gap: 10px; }
  .pulse-links a { padding-inline: 2px; }
}
</style>
