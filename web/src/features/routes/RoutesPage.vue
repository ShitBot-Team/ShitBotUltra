<script setup lang="ts">
import { onBeforeUnmount, reactive } from 'vue';
import CollectionShell from '@/components/CollectionShell.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCard from '@/components/UiCard.vue';
import UiCheckbox from '@/components/UiCheckbox.vue';
import UiEmpty from '@/components/UiEmpty.vue';
import UiField from '@/components/UiField.vue';
import UiSelect, { type SelectItem } from '@/components/UiSelect.vue';
import UiTable from '@/components/UiTable.vue';
import { date } from '@/utils/format';
import { routesAPI } from './api';
import type {
  AppContext,
  BotConnectionConfig,
  Configuration,
  Conversation,
  MessageRouteConfig,
  ObservedConversation,
} from '@/types/api';

defineProps<{
  context: AppContext;
}>();

type RouteRecord = { [K in keyof MessageRouteConfig]: MessageRouteConfig[K] };
type OfficialSourceId = 'group' | 'c2c' | 'channel' | 'dm';

const officialSources: SelectItem[] = [
  { id: 'group', label: 'QQ群 · @ 消息' },
  { id: 'c2c', label: 'C2C · 用户私聊' },
  { id: 'channel', label: '频道 · 子频道消息' },
  { id: 'dm', label: '频道 · 私信会话' },
];

const sources: Record<
  OfficialSourceId,
  { platform: string; kind: Conversation['kind']; label: string; placeholder: string }
> = {
  group: { platform: 'qq.official', kind: 'group', label: '群 group_openid', placeholder: '官方事件中的 group_openid' },
  c2c: { platform: 'qq.official', kind: 'private', label: '用户 ID', placeholder: '官方事件中的 author.id' },
  channel: { platform: 'qq.channel', kind: 'channel', label: '子频道 ID', placeholder: '官方事件中的 channel_id' },
  dm: { platform: 'qq.channel', kind: 'private', label: '频道私信会话 ID', placeholder: '私信事件中的 guild_id' },
};

const kindLabels: Record<Conversation['kind'], string> = {
  group: '群聊',
  private: '私聊',
  channel: '频道',
  thread: '子区 / 线程',
};

const localID = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;
const textEncoder = new TextEncoder();

function opaqueID(value: unknown): boolean {
  return (
    typeof value === 'string' &&
    value.length > 0 &&
    textEncoder.encode(value).length <= 256 &&
    value === value.trim() &&
    !/[\x00-\x1f\x7f-\x9f]/.test(value)
  );
}

function officialSource(conversation: Conversation): OfficialSourceId {
  if (conversation.platform === 'qq.channel') {
    return conversation.kind === 'private' ? 'dm' : 'channel';
  }
  return conversation.kind === 'private' ? 'c2c' : 'group';
}

function conversationKey(conversation: Conversation): string {
  return JSON.stringify([conversation.platform, conversation.scope, conversation.kind, conversation.id]);
}

function selectConnection(route: RouteRecord, connection?: BotConnectionConfig): void {
  route.connection_id = connection?.id || '';
  if (!connection) return;
  if (connection.type === 'qq.official') {
    route.conversation = { platform: 'qq.official', scope: connection.account_id || '', id: '', kind: 'group' };
    route.to_bot = false;
    route.notifications = false;
    route.unbind_on_leave = false;
  } else if (connection.type === 'discord') {
    route.conversation = { platform: 'discord', scope: connection.account_id || '', id: '', kind: 'channel' };
    route.unbind_on_leave = false;
  } else {
    route.conversation = { platform: 'qq.numeric', scope: 'global', id: '', kind: 'group' };
  }
}

function setOfficialSource(route: RouteRecord, connection: BotConnectionConfig | undefined, source: string): void {
  if (!(source in sources)) return;
  const { platform, kind } = sources[source as OfficialSourceId];
  route.conversation = { platform, kind, scope: connection?.account_id || '', id: '' };
}

const controller = new AbortController();
const api = routesAPI(controller.signal);
const observed = reactive<{ items: ObservedConversation[] }>({ items: [] });

onBeforeUnmount(() => {
  controller.abort();
});

async function loadObserved(): Promise<void> {
  observed.items = (await api.conversations()).items || [];
}

function createRoute(config: Partial<Configuration>): RouteRecord {
  const route: RouteRecord = {
    id: '',
    connection_id: '',
    conversation: { platform: 'qq.numeric', scope: 'global', id: '', kind: 'group' },
    node_ids: [],
    to_game: true,
    to_bot: true,
    commands: true,
    command_prefix: '',
    notifications: true,
    unbind_on_leave: false,
    bot_prefix: '',
    game_prefix: '',
  };
  const connections = config.connections || [];
  selectConnection(route, connections.find(item => item.enabled) || connections[0]);
  return route;
}

function validateRoutes(routes: RouteRecord[], config: Partial<Configuration>): void {
  const ids = new Set<string>();
  const prefixesByConv = new Map<string, Set<string>>();
  for (const route of routes) {
    if (!localID.test(route.id) || ids.has(route.id)) {
      throw new Error('路由 ID 需唯一，使用 1–64 位字母、数字、点、下划线或短横线');
    }
    ids.add(route.id);
    const connection = (config.connections || []).find(item => item.id === route.connection_id);
    if (!connection) {
      throw new Error(`路由 ${route.id} 需要选择有效的机器人连接`);
    }
    if (!opaqueID(route.conversation.id) || !opaqueID(route.conversation.scope) || !opaqueID(route.conversation.platform)) {
      throw new Error(`路由 ${route.id} 的会话 ID、平台与作用域不能为空、超长或包含控制字符`);
    }
    if (connection.type === 'qq.official') {
      if (!['qq.official', 'qq.channel'].includes(route.conversation.platform) || route.conversation.scope !== connection.account_id) {
        throw new Error(`路由 ${route.id} 的官方身份作用域必须等于该连接的 AppID`);
      }
      if (route.unbind_on_leave) {
        throw new Error(`路由 ${route.id}：官方机器人没有可用于当前路由的普通成员退群事件，请关闭退群自动解绑`);
      }
    }
    if (connection.type === 'discord') {
      if (
        route.conversation.platform !== 'discord' ||
        route.conversation.scope !== connection.account_id ||
        !['channel', 'thread', 'private'].includes(route.conversation.kind)
      ) {
        throw new Error(`路由 ${route.id} 的 Discord 会话作用域必须等于该连接的机器人 ID`);
      }
      if (route.unbind_on_leave) {
        throw new Error(`路由 ${route.id}：Discord 路由不支持按频道自动退群解绑，请关闭该开关`);
      }
    }
    if (!route.node_ids?.length) {
      throw new Error(`路由 ${route.id} 至少需要一个目标节点`);
    }
    const networks = new Set<string>();
    const nodeIDs = new Set<string>();
    for (const id of route.node_ids) {
      const node = (config.nodes || []).find(item => item.id === id);
      if (!node || nodeIDs.has(id)) {
        throw new Error(`路由 ${route.id} 引用了不存在或重复的节点`);
      }
      nodeIDs.add(id);
      networks.add(node.network_id);
    }
    if (networks.size > 1) {
      throw new Error(`路由 ${route.id} 只能选择同一个身份网络的节点`);
    }
    if (textEncoder.encode(route.bot_prefix || '').length > 256 || textEncoder.encode(route.game_prefix || '').length > 256) {
      throw new Error(`路由 ${route.id} 的消息前缀不能超过 256 UTF-8 字节`);
    }
    const cmdPrefix = (route.command_prefix || '').trim();
    if (textEncoder.encode(cmdPrefix).length > 64 || /[\r\n\0]/.test(cmdPrefix)) {
      throw new Error(`路由 ${route.id} 的命令触发前缀无效或超过 64 字节`);
    }
    if (route.commands) {
      const convKey = `${route.connection_id}\x1f${route.conversation.platform}\x1f${route.conversation.scope}\x1f${route.conversation.kind}\x1f${route.conversation.id}`;
      let set = prefixesByConv.get(convKey);
      if (!set) {
        set = new Set<string>();
        prefixesByConv.set(convKey, set);
      }
      if (set.has(cmdPrefix)) {
        throw new Error('同一群聊绑定多条允许命令的路由时，请为它们填写不同的“命令触发前缀”（如 /cre）');
      }
      set.add(cmdPrefix);
    }
  }
}

function routeFeaturesLabel(route: RouteRecord): string {
  return (
    [
      route.to_game && '到游戏',
      route.to_bot && '到机器人',
      route.commands && '命令',
      route.notifications && '通知',
    ]
      .filter(Boolean)
      .join(' / ') || '关闭'
  );
}

function findConnection(config: Partial<Configuration>, connectionId: string): BotConnectionConfig | undefined {
  return (config.connections || []).find(item => item.id === connectionId);
}

function connectionOptions(config: Partial<Configuration>): SelectItem[] {
  return (config.connections || []).map(item => ({
    id: item.id,
    label: item.id + (item.enabled ? '' : ' · 未启用'),
  }));
}

function observedCandidates(route: RouteRecord, config: Partial<Configuration>): ObservedConversation[] {
  const connection = findConnection(config, route.connection_id);
  const isOfficial = connection?.type === 'qq.official';
  const isDiscord = connection?.type === 'discord';
  const isOneBot = connection?.type === 'onebot.v11';
  return observed.items.filter(item => {
    if (item.connection_id !== route.connection_id) return false;
    if (isOfficial) {
      return ['qq.official', 'qq.channel'].includes(item.conversation.platform) && item.conversation.scope === connection?.account_id;
    }
    if (isDiscord) {
      return item.conversation.platform === 'discord' && item.conversation.scope === connection?.account_id;
    }
    if (isOneBot) {
      return item.conversation.platform === 'qq.numeric' && item.conversation.scope === 'global';
    }
    return true;
  });
}

function observedSelectItems(route: RouteRecord, config: Partial<Configuration>): SelectItem[] {
  return observedCandidates(route, config).map(item => ({
    value: conversationKey(item.conversation),
    label: `${item.conversation.kind} · ${item.conversation.id}`,
  }));
}

function applyObservedConversation(route: RouteRecord, config: Partial<Configuration>, value: string): void {
  const item = observedCandidates(route, config).find(candidate => conversationKey(candidate.conversation) === value);
  if (item) route.conversation = { ...item.conversation };
}

function kindOptions(connection?: BotConnectionConfig): SelectItem[] {
  const list: Conversation['kind'][] =
    connection?.type === 'onebot.v11'
      ? ['group', 'private']
      : connection?.type === 'discord'
        ? ['channel', 'thread', 'private']
        : ['group', 'private', 'channel', 'thread'];
  return list.map(id => ({ id, label: kindLabels[id] }));
}

function updateConversationKind(route: RouteRecord, value: string): void {
  if (!value) return;
  route.conversation.kind = value as Conversation['kind'];
  route.conversation.id = '';
}

function conversationIdLabel(route: RouteRecord, connection?: BotConnectionConfig): string {
  if (connection?.type === 'qq.official') return sources[officialSource(route.conversation)].label;
  if (route.conversation.kind === 'private') {
    return connection?.type === 'discord' ? '私信频道 ID' : '私聊用户 ID';
  }
  return connection?.type === 'discord' ? 'Discord 频道 / 子区 ID' : '群 / 会话 ID';
}

function conversationIdPlaceholder(route: RouteRecord, connection?: BotConnectionConfig): string {
  if (connection?.type === 'qq.official') return sources[officialSource(route.conversation)].placeholder;
  return connection?.type === 'discord' ? 'Discord 频道 / 私信频道数字 ID' : 'OneBot 使用数字 QQ 号或群号';
}

function selectedNetworkId(route: RouteRecord, config: Partial<Configuration>): string | undefined {
  const nodeIds = route.node_ids || [];
  return (config.nodes || []).find(item => nodeIds.includes(item.id))?.network_id;
}

function toggleTargetNode(route: RouteRecord, nodeId: string, checked: boolean): void {
  const current = route.node_ids || [];
  route.node_ids = checked
    ? [...current.filter(id => id !== nodeId), nodeId]
    : current.filter(id => id !== nodeId);
}
</script>

<template>
  <CollectionShell
    :context="context"
    section="routes"
    title="消息路由"
    singular="路由"
    hint="先选机器人连接和消息来源，再选择同一游戏网络中的节点。标识区分大小写，请使用平台事件中的原始 ID。"
    :headers="['路由', '机器人连接', '会话', '目标节点', '开启功能']"
    :create="createRoute"
    :validate="validateRoutes"
    :on-load="loadObserved"
  >
    <template #cells="{ record }">
      <td>{{ record.id }}</td>
      <td>{{ record.connection_id }}</td>
      <td>
        <UiBadge>{{ record.conversation.kind }}</UiBadge>
        <span>{{ ' ' + record.conversation.id }}</span>
      </td>
      <td>{{ (record.node_ids || []).join(', ') }}</td>
      <td>{{ routeFeaturesLabel(record) }}</td>
    </template>

    <template #modal="{ draft, config, persisted }">
      <div class="form-grid">
        <UiField
          label="路由 ID"
          :model-value="draft.id"
          :readonly="persisted"
          placeholder="qq-main-lobby"
          @update:model-value="value => (draft.id = String(value))"
        />
        <UiSelect
          label="机器人连接"
          :model-value="draft.connection_id"
          :items="connectionOptions(config)"
          @update:model-value="value => selectConnection(draft, findConnection(config, value))"
        />
        <UiSelect
          label="从已收到的会话填写"
          :model-value="conversationKey(draft.conversation)"
          :items="observedSelectItems(draft, config)"
          :placeholder="observedCandidates(draft, config).length ? '选择会话，自动填写平台与 ID' : '暂无会话，请先向机器人发送消息'"
          @update:model-value="value => applyObservedConversation(draft, config, value)"
        />
        <UiSelect
          v-if="findConnection(config, draft.connection_id)?.type === 'qq.official'"
          label="消息来源"
          :model-value="officialSource(draft.conversation)"
          :items="officialSources"
          @update:model-value="value => setOfficialSource(draft, findConnection(config, draft.connection_id), value)"
        />
        <UiSelect
          v-else
          label="会话类型"
          :model-value="draft.conversation.kind"
          :items="kindOptions(findConnection(config, draft.connection_id))"
          @update:model-value="value => updateConversationKind(draft, value)"
        />
        <UiField
          :label="conversationIdLabel(draft, findConnection(config, draft.connection_id))"
          :model-value="draft.conversation.id"
          :placeholder="conversationIdPlaceholder(draft, findConnection(config, draft.connection_id))"
          :hint="findConnection(config, draft.connection_id)?.type === 'qq.official' ? '官方开放 ID 与数字 QQ 号不同，不要填写群号或 member_openid。' : ''"
          @update:model-value="value => (draft.conversation.id = String(value))"
        />
        <UiField
          label="身份平台"
          :model-value="draft.conversation.platform"
          :readonly="['qq.official', 'onebot.v11', 'discord'].includes(findConnection(config, draft.connection_id)?.type || '')"
          @update:model-value="value => (draft.conversation.platform = String(value))"
        />
        <UiField
          label="身份作用域"
          :model-value="draft.conversation.scope"
          :readonly="['qq.official', 'onebot.v11', 'discord'].includes(findConnection(config, draft.connection_id)?.type || '')"
          :hint="['qq.official', 'discord'].includes(findConnection(config, draft.connection_id)?.type || '') ? '由连接的机器人/应用 ID 决定。' : ''"
          @update:model-value="value => (draft.conversation.scope = String(value))"
        />
      </div>

      <p v-if="!findConnection(config, draft.connection_id)" class="muted">
        请先在“机器人适配器”创建连接。
      </p>
      <p class="muted">
        不知道会话 ID 时，先启用连接并重启 Core，在目标群 @ 机器人或发送私聊，再点击下方“刷新收到的会话”。未建立路由也能发现会话。
      </p>
      <p v-if="findConnection(config, draft.connection_id)?.type === 'qq.official'" class="muted">
        当前官方适配器通过 WebSocket 接收事件。群和 C2C 的命令回复关联触发消息；游戏转发和定时通知属于主动发送，仍受 QQ 平台权限与配额限制。此适配器不提供普通成员退群自动解绑。
      </p>

      <div class="form-section">
        <h3>目标游戏节点</h3>
        <UiBadge v-if="selectedNetworkId(draft, config)">
          身份网络 · {{ selectedNetworkId(draft, config) }}
        </UiBadge>
        <p v-else class="muted">选择第一个节点后，其余节点限定为同一身份网络。</p>

        <div v-if="(config.nodes || []).length" class="choice-list">
          <UiCheckbox
            v-for="node in (config.nodes || [])"
            :key="node.id"
            :label="`${node.id} · ${node.network_id} / ${node.server_id}`"
            :model-value="(draft.node_ids || []).includes(node.id)"
            :disabled="!!selectedNetworkId(draft, config) && node.network_id !== selectedNetworkId(draft, config) && !(draft.node_ids || []).includes(node.id)"
            @update:model-value="checked => toggleTargetNode(draft, node.id, checked)"
          />
        </div>
        <p v-else class="muted">暂无节点，请先在“服务器管理”配置游戏节点。</p>
        <p class="muted">跨网络路由会混淆玩家身份，因此一条路由只连接同一身份网络。</p>
      </div>

      <div class="form-section">
        <h3>转发与命令</h3>
        <div class="form-grid">
          <UiCheckbox
            label="机器人消息转发到游戏"
            :model-value="draft.to_game"
            @update:model-value="value => (draft.to_game = value)"
          />
          <UiCheckbox
            label="游戏消息转发到机器人"
            :model-value="draft.to_bot"
            @update:model-value="value => (draft.to_bot = value)"
          />
          <UiCheckbox
            label="允许会话命令"
            :model-value="draft.commands"
            @update:model-value="value => (draft.commands = value)"
          />
          <UiCheckbox
            label="发送玩家与服务器通知"
            :model-value="draft.notifications"
            @update:model-value="value => (draft.notifications = value)"
          />
          <UiCheckbox
            label="退出会话时解除绑定"
            :model-value="draft.unbind_on_leave"
            :disabled="['qq.official', 'discord'].includes(findConnection(config, draft.connection_id)?.type || '') && !draft.unbind_on_leave"
            @update:model-value="value => (draft.unbind_on_leave = value)"
          />
        </div>
        <div class="form-grid">
          <UiField
            label="机器人 → 游戏前缀"
            :model-value="draft.bot_prefix"
            placeholder="[QQ] "
            @update:model-value="value => (draft.bot_prefix = String(value))"
          />
          <UiField
            label="游戏 → 机器人前缀"
            :model-value="draft.game_prefix"
            placeholder="[MC] "
            @update:model-value="value => (draft.game_prefix = String(value))"
          />
          <UiField
            label="命令触发前缀（多群组复用可选）"
            :model-value="draft.command_prefix"
            placeholder="留空则响应 /指令；多群组共用同群时可设为 #cre 或 /cre"
            @update:model-value="value => (draft.command_prefix = String(value))"
          />
        </div>
      </div>
    </template>

    <template #extra="{ context: ctx, view }">
      <UiCard title="最近收到消息的会话">
        <div class="actions">
          <button type="button" :disabled="view.task.busy" @click="view.run(loadObserved)">
            刷新收到的会话
          </button>
          <button type="button" :disabled="view.task.busy" @click="view.run(() => ctx.navigate('adapters'))">
            管理机器人连接
          </button>
          <button type="button" :disabled="view.task.busy" @click="view.run(() => ctx.navigate('nodes'))">
            管理游戏节点
          </button>
        </div>
        <UiTable
          v-if="observed.items.length"
          :headers="['连接', '来源', '会话 ID', '作用域', '最近消息']"
          :has-rows="true"
        >
          <tr
            v-for="item in observed.items.slice(0, 12)"
            :key="`${item.connection_id}:${item.conversation.platform}:${item.conversation.scope}:${item.conversation.kind}:${item.conversation.id}`"
          >
            <td>{{ item.connection_id }}</td>
            <td>{{ item.conversation.platform }} / {{ item.conversation.kind }}</td>
            <td>{{ item.conversation.id }}</td>
            <td>{{ item.conversation.scope }}</td>
            <td>{{ date(item.last_seen_at) }}</td>
          </tr>
        </UiTable>
        <UiEmpty
          v-else
          title="尚未发现会话"
          text="在机器人连接成功后，到目标群 @ 机器人或发送私聊消息，再刷新此处。"
        />
        <p class="muted">
          只展示当前 Core 会话中收到有效消息的最近会话，最多保留 256 条。选择器按连接与应用作用域筛选；已保存的路由不受此临时列表影响。
        </p>
      </UiCard>
    </template>
  </CollectionShell>
</template>
