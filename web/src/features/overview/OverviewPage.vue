<script setup lang="ts">
import { computed, ref } from 'vue';
import AppIcon, { type IconName } from '@/components/AppIcon.vue';
import PageShell from '@/components/PageShell.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiEmpty from '@/components/UiEmpty.vue';
import UiStatusBadge from '@/components/UiStatusBadge.vue';
import UiTable from '@/components/UiTable.vue';
import { coreAPI } from '@/api/core';
import { usePage } from '@/composables/usePage';
import { date, duration } from '@/utils/format';
import type { AppContext, AppEvent, Dashboard } from '@/types/api';

const props = defineProps<{
  context: AppContext;
}>();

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

const eventNames: Record<string, string> = {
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
  connections: '连接状态已更新',
  reset: '事件流已重新同步',
};

const summary = ref<Dashboard | null>(null);

const view = usePage(props.context, {
  load: async () => {
    const [dashboard] = await Promise.all([api.dashboard(), props.context.refresh()]);
    summary.value = dashboard;
  },
});

const api = coreAPI(view.signal);

const data = computed(() => summary.value);
const live = computed(() => props.context.state);
const nodes = computed(() => live.value.connections.nodes || []);
const adapters = computed(() => live.value.connections.adapters || []);
const connectedNodes = computed(() => nodes.value.filter(node => node.connected).length);
const connectedAdapters = computed(
  () => adapters.value.filter(adapter => adapter.state === 'connected').length
);
const offlineNodes = computed(() => nodes.value.length - connectedNodes.value);
const offlineAdapters = computed(() => adapters.value.length - connectedAdapters.value);
const recentEvents = computed(() =>
  live.value.events.filter(event => event.type !== 'connections').slice(0, 5)
);

interface MetricItem {
  label: string;
  value: number | string | undefined;
  detail: string;
  kind: IconName;
  tone: '' | 'success' | 'warning';
}

const metrics = computed<MetricItem[]>(() => {
  const d = data.value;
  return [
    {
      label: '已知玩家',
      value: d?.counts.players,
      detail: '当前运行网络内的玩家记录',
      kind: 'users',
      tone: '',
    },
    {
      label: '在线玩家',
      value: d?.counts.online,
      detail: '最近一次统计的在线会话',
      kind: 'activity',
      tone: 'success',
    },
    {
      label: '已绑定玩家',
      value: d?.counts.bound,
      detail: '已关联社交身份的玩家',
      kind: 'link',
      tone: '',
    },
    {
      label: '在线服务器',
      value: d ? `${connectedNodes.value} / ${nodes.value.length}` : undefined,
      detail: '已连接节点 / 已配置节点',
      kind: 'server',
      tone: offlineNodes.value ? 'warning' : 'success',
    },
  ];
});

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
      title: '添加游戏节点',
      text: d.nodes ? `已配置 ${d.nodes} 个节点` : '设置游戏网络、节点与连接凭据',
      complete: d.nodes > 0,
      route: 'nodes',
    },
    {
      title: '连接机器人',
      text: d.enabled_adapters ? `已启用 ${d.enabled_adapters} 个适配器` : '配置 OneBot 或 QQ 官方应用',
      complete: d.enabled_adapters > 0,
      route: 'adapters',
    },
    {
      title: '设置消息路由',
      text: d.routes ? `已配置 ${d.routes} 条路由` : '关联目标会话、节点与命令权限',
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
  { id: 'bindings', title: '绑定与白名单', detail: '管理玩家准入', kind: 'link' },
  { id: 'routes', title: '消息路由', detail: '连接游戏与会话', kind: 'route' },
  { id: 'tasks', title: '定时任务', detail: '安排自动执行', kind: 'clock' },
  {
    id: 'rendering',
    title: 'Chrome 渲染器',
    detail: live.value.rendering.enabled ? '渲染器已启用' : '一键下载与配置浏览器',
    kind: 'image',
  },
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

function uptimeText(): string {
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
    <section class="overview-hero">
      <div>
        <span class="eyebrow">YOUR CORE, CONNECTED</span>
        <h2>服务器与群聊，都在这里。</h2>
        <p class="muted">查看运行状态，管理玩家数据，安排每一天的自动化。</p>
      </div>
      <div class="overview-hero-info">
        <UiStatusBadge :value="live.status.state" />
        <small>{{ uptimeText() }}</small>
      </div>
    </section>

    <div class="metrics" aria-label="运行统计">
      <article
        v-for="metric in metrics"
        :key="metric.label"
        :class="['metric', metric.tone]"
      >
        <div class="metric-label">
          <span>{{ metric.label }}</span>
          <span class="metric-icon">
            <AppIcon :name="metric.kind" />
          </span>
        </div>
        <span v-if="metric.value === undefined" class="metric-skeleton" aria-label="等待统计数据" />
        <strong v-else>{{ String(metric.value) }}</strong>
        <small>{{ metric.detail }}</small>
      </article>
    </div>

    <section v-if="data && steps.some(step => !step.complete)" class="card setup-card">
      <div class="card-heading">
        <h2>开始连接你的服务器</h2>
        <p class="muted">先完成配置，再重启 Core 使设置生效。下方步骤以当前运行配置为准。</p>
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

    <div class="dashboard-grid">
      <div>
        <section class="card">
          <div class="dashboard-card-heading">
            <h2>
              <AppIcon name="server" />
              游戏网络
            </h2>
            <button class="text-link" type="button" @click="navigate('players')">
              查看玩家
              <AppIcon name="arrow" />
            </button>
          </div>
          <p class="dashboard-description">按游戏网络查看玩家与白名单，连接状态随事件流更新。</p>
          <template v-if="data?.networks.length">
            <UiTable
              :headers="['网络', '玩家', '在线', '已绑定', '无账号名单', '节点']"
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
            <p class="muted">玩家按“网络 + 玩家名”计数；跨网络不合并。</p>
          </template>
          <UiEmpty
            v-else-if="data"
            title="还没有游戏网络"
            text="添加服务器节点并设置网络后，即可在这里查看玩家数据。"
          >
            <template #action>
              <button class="text-link" type="button" @click="navigate('nodes')">
                添加服务器
                <AppIcon name="arrow" />
              </button>
            </template>
          </UiEmpty>
          <p v-else class="muted">正在读取游戏网络…</p>
        </section>

        <section class="card">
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

      <div>
        <section class="card">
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

        <section class="card">
          <div class="dashboard-card-heading">
            <h2>
              <AppIcon name="info" />
              实例信息
            </h2>
            <button class="text-link" type="button" @click="navigate('about')">
              关于
              <AppIcon name="arrow" />
            </button>
          </div>
          <p class="dashboard-description">当前连接的 Core 运行实例。</p>
          <dl class="detail-list">
            <dt>Core 版本</dt>
            <dd>{{ live.status.version || '未提供' }}</dd>
            <dt>启动时间</dt>
            <dd>{{ date(live.status.started_at) }}</dd>
            <dt>渲染服务</dt>
            <dd>
              <UiBadge :tone="live.rendering.enabled ? 'success' : ''">
                {{
                  live.rendering.enabled
                    ? '已启用'
                    : live.browser?.managed?.installed
                      ? '已安装未启用'
                      : '未配置'
                }}
              </UiBadge>
            </dd>
            <dt>消息路由</dt>
            <dd>{{ data?.routes ?? '—' }}</dd>
            <dt>自定义命令</dt>
            <dd>{{ data?.commands ?? '—' }}</dd>
          </dl>
        </section>

        <section class="card">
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
              :class="[
                'event-item',
                /error|failed|disconnected|unconfirmed/.test(event.type) && 'warning',
              ]"
            >
              <span class="event-dot" aria-hidden="true" />
              <div>
                <strong>{{ eventNames[event.type] || event.type }}</strong>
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

    <p v-if="data" class="snapshot-note">
      玩家统计是读取时的快照，使用右上角“刷新”获取最新数据。
    </p>
  </PageShell>
</template>
