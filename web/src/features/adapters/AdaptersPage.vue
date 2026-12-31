<script setup lang="ts">
import { ref } from 'vue';
import AppIcon, { type IconName } from '@/components/AppIcon.vue';
import CollectionShell from '@/components/CollectionShell.vue';
import QQOfficialQuickBind from '@/components/QQOfficialQuickBind.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCard from '@/components/UiCard.vue';
import UiCheckbox from '@/components/UiCheckbox.vue';
import UiEmpty from '@/components/UiEmpty.vue';
import UiField from '@/components/UiField.vue';
import UiSecretField from '@/components/UiSecretField.vue';
import UiTable from '@/components/UiTable.vue';
import type { AdapterConnection, AdapterDraft, AppContext } from '@/types/api';

defineProps<{
  context: AppContext;
}>();

type AdapterRecord = { [K in keyof AdapterDraft]: AdapterDraft[K] };
type RuntimeAdapterConnection = AdapterConnection & {
  capabilities?: string[];
  dropped?: number;
};

interface AdapterOptions {
  sandbox?: boolean;
  intents?: number | string;
  shard?: [number | string, number | string];
  [key: string]: unknown;
}

interface AdapterTypeMeta {
  id: string;
  title: string;
  tag: string;
  subtitle: string;
  icon: IconName;
}

const adapterTypes: AdapterTypeMeta[] = [
  {
    id: 'onebot.v11',
    title: 'OneBot v11 客户端',
    tag: 'OneBot v11',
    subtitle: 'NapCat / Lagrange / LLOneBot 等正向 WebSocket 协议端',
    icon: 'plug',
  },
  {
    id: 'qq.official',
    title: 'QQ 官方机器人',
    tag: 'QQ Official',
    subtitle: 'QQ 开放平台 AppID / AppSecret 官方群与频道接口',
    icon: 'shield',
  },
  {
    id: 'discord',
    title: 'Discord 机器人',
    tag: 'Discord',
    subtitle: 'Discord Bot Token · 频道、子区与私信 Gateway',
    icon: 'link',
  },
];

const intentOptions = [
  { value: 33554432, label: 'QQ群 @ 消息与 C2C 私聊' },
  { value: 1073741824, label: '频道 @ 消息（公域）' },
  { value: 4096, label: '频道私信' },
];

const discordIntentOptions = [
  { value: 1, label: '服务器基础信息（GUILDS）' },
  { value: 512, label: '频道消息事件（GUILD_MESSAGES）' },
  { value: 4096, label: '私信消息事件（DIRECT_MESSAGES）' },
  { value: 32768, label: '消息正文内容权限（MESSAGE_CONTENT）' },
];

const stateLabels: Record<string, string> = {
  online: '已连接',
  connected: '已连接',
  connecting: '连接中',
  reconnecting: '重连中',
  offline: '未连接',
  stopped: '已停止',
};

const capabilityLabels: Record<string, string> = {
  'message.text': '文本消息',
  'message.image': '图片消息',
  'message.mention': '提及(@)',
  'message.reply': '回复引用',
  'chat.group': '群聊',
  'chat.private': '私聊',
  'chat.channel': '频道',
  'member.role': '成员角色',
  'member.kick': '移除成员',
};

const errorLabels: Record<string, string> = {
  CONNECTION_LOST: '连接中断',
  CONNECTION_REFUSED: '连接被拒绝',
  AUTH_FAILED: '鉴权失败',
  UNAUTHORIZED: '凭据无效',
  TIMEOUT: '连接超时',
  PROTOCOL_ERROR: '协议错误',
  RATE_LIMITED: '请求过于频繁',
  IP_NOT_ALLOWED: 'IP 不在白名单',
};

function formatAdapterCapabilities(items?: string[]): string {
  if (!items?.length) return '—';
  return items.map(id => capabilityLabels[id] || id).join(' / ');
}

function formatAdapterError(code?: string): string {
  if (!code) return '—';
  return errorLabels[code] || code;
}

const localID = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;
const secretRef = /^(?:file:|env:)[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;

function hasIntent(value: unknown, bit: number): boolean {
  return typeof value === 'number' && Number.isSafeInteger(value) && Math.floor(value / bit) % 2 === 1;
}

function getOptions(connection: AdapterRecord): AdapterOptions {
  return (connection.options || {}) as AdapterOptions;
}

function changeOption(connection: AdapterRecord, key: string, value: unknown): void {
  connection.options = { ...(connection.options || {}), [key]: value };
}

function effectiveIntents(connection: AdapterRecord, defaultIntents: number): number | string {
  const raw = getOptions(connection).intents;
  return raw === 0 ? defaultIntents : (raw ?? defaultIntents);
}

function toggleIntent(connection: AdapterRecord, defaultIntents: number, bit: number, checked: boolean): void {
  const intents = effectiveIntents(connection, defaultIntents);
  const current = typeof intents === 'number' && Number.isSafeInteger(intents) ? intents : 0;
  changeOption(connection, 'intents', current + (checked ? 1 : -1) * bit);
}

function shardIndex(connection: AdapterRecord): number | string {
  return getOptions(connection).shard?.[0] ?? 0;
}

function shardTotal(connection: AdapterRecord): number | string {
  return getOptions(connection).shard?.[1] ?? 1;
}

function setShardIndex(connection: AdapterRecord, value: string | number): void {
  changeOption(connection, 'shard', [value, shardTotal(connection)]);
}

function setShardTotal(connection: AdapterRecord, value: string | number): void {
  changeOption(connection, 'shard', [shardIndex(connection), value]);
}

function connectionName(type: string): string {
  return adapterTypes.find(item => item.id === type)?.title || type;
}

function changeType(connection: AdapterRecord, type: string): void {
  if (!type || type === connection.type) return;
  Object.assign(connection, {
    type,
    account_id: '',
    token: '',
    _rawSecret: '',
    _generateSecret: false,
    allow_insecure_remote: false,
    endpoint: type === 'qq.official' || type === 'discord' ? '' : 'ws://127.0.0.1:3001',
    options:
      type === 'qq.official'
        ? { sandbox: false, intents: 33554432 }
        : type === 'discord'
          ? { intents: 37377, shard: [0, 1] }
          : {},
  });
}

function selectType(connection: AdapterRecord, type: string, persisted: boolean, clearError: () => void): void {
  if (persisted) return;
  changeType(connection, type);
  if (type === 'qq.official') qqCreateMode.value = 'scan';
  clearError();
}

function secretLabel(type: string): string {
  if (type === 'qq.official') return 'AppSecret / 凭据引用';
  if (type === 'discord') return 'Bot Token / 凭据引用';
  return 'Access Token / 凭据引用';
}

function secretPlaceholder(type: string): string {
  if (type === 'qq.official') return '直接粘贴 32 位以上 AppSecret，或填写 file:qq-main.secret';
  if (type === 'discord') return '直接粘贴 Discord Bot Token，或填写 file:discord.token';
  return '直接填写密钥，填写 file:... 引用，或点右侧随机生成';
}

function secretDisplayValue(connection: AdapterRecord): string {
  return connection._generateSecret
    ? '（保存时将自动生成 64 位随机密钥并保存为 file: 凭据）'
    : (connection._rawSecret || connection.token || '');
}

function updateSecret(connection: AdapterRecord, value: string): void {
  connection._generateSecret = false;
  const trimmed = value.trim();
  if (trimmed.startsWith('file:') || trimmed.startsWith('env:') || trimmed === '') {
    connection.token = trimmed;
    connection._rawSecret = '';
  } else {
    connection._rawSecret = trimmed;
  }
}

function toggleGenerateSecret(connection: AdapterRecord): void {
  connection._generateSecret = !connection._generateSecret;
  connection._rawSecret = '';
}

const qqCreateMode = ref<'scan' | 'manual'>('scan');

function applyQQBindResult(connection: AdapterRecord, payload: { appId: string; secretReference: string }, clearError: () => void): void {
  connection.account_id = payload.appId;
  connection.token = payload.secretReference;
  connection._rawSecret = '';
  connection._generateSecret = false;
  connection.enabled = true;
  if (!connection.id || connection.id.startsWith('connection-')) {
    connection.id = `qq-${payload.appId.slice(-6)}`;
  }
  clearError();
}

function accountLabel(type: string): string {
  if (type === 'qq.official') return '应用 AppID *';
  if (type === 'discord') return '应用 / 机器人 ID *';
  return '机器人 QQ 号 *';
}

function accountPlaceholder(type: string): string {
  if (type === 'qq.official') return '开放平台中的数字 AppID';
  if (type === 'discord') return 'Discord 开发者后台 Application ID';
  return '机器人数字 QQ 号';
}

function findAdapterStatus(context: AppContext, id: string): AdapterConnection | undefined {
  return context.state.connections.adapters.find(item => item.id === id);
}

function runtimeAdapters(context: AppContext): RuntimeAdapterConnection[] {
  return context.state.connections.adapters as RuntimeAdapterConnection[];
}

function adapterStateLabel(state?: string): string {
  return state ? stateLabels[state] || state : '未运行';
}

function adapterStateTone(state?: string): '' | 'success' {
  return state === 'online' || state === 'connected' ? 'success' : '';
}

function createAdapter(): AdapterRecord {
  return {
    id: '',
    type: 'onebot.v11',
    enabled: true,
    endpoint: 'ws://127.0.0.1:3001',
    token: '',
    account_id: '',
    allow_insecure_remote: false,
    options: {},
  };
}

function validateAdapters(connections: AdapterRecord[]): void {
  if (connections.length > 64) throw new Error('最多可配置 64 个机器人连接');
  const ids = new Set<string>();
  for (const connection of connections) {
    if (!localID.test(connection.id) || ids.has(connection.id)) {
      throw new Error('连接 ID 需要唯一，使用 1–64 位字母、数字、点、下划线或短横线，且以字母或数字开头');
    }
    ids.add(connection.id);
    if (!connection.enabled) continue;
    if (!secretRef.test(connection.token)) {
      throw new Error(`连接 ${connection.id} 需要有效的凭据（可直接填写密钥、随机生成或填写 file:/env: 引用）`);
    }
    if (connection.type === 'onebot.v11') {
      if (!/^[1-9][0-9]{4,19}$/.test(connection.account_id)) {
        throw new Error(`连接 ${connection.id} 需要填写机器人的数字 QQ 号`);
      }
      let address: URL;
      try {
        address = new URL(connection.endpoint);
      } catch {
        throw new Error(`连接 ${connection.id} 的 WebSocket 地址无效`);
      }
      if (!['ws:', 'wss:'].includes(address.protocol) || address.username || address.password || address.search || address.hash) {
        throw new Error(`连接 ${connection.id} 需要不含凭据、查询参数或片段的 ws / wss 地址`);
      }
    }
    if (connection.type === 'qq.official') {
      if (!/^[1-9][0-9]*$/.test(connection.account_id)) {
        throw new Error(`连接 ${connection.id} 需要填写官方应用的数字 AppID`);
      }
      const options = getOptions(connection);
      const intents = options.intents ?? 33554432;
      if (typeof intents !== 'number' || !Number.isSafeInteger(intents) || intents < 0 || intents > 4294967295) {
        throw new Error(`连接 ${connection.id} 的事件 Intents 需要为 0–4294967295 的整数`);
      }
      if (
        options.shard &&
        (options.shard.length !== 2 ||
          typeof options.shard[0] !== 'number' ||
          typeof options.shard[1] !== 'number' ||
          !Number.isInteger(options.shard[0]) ||
          !Number.isInteger(options.shard[1]) ||
          options.shard[0] < 0 ||
          options.shard[1] < 1 ||
          options.shard[1] > 1024 ||
          options.shard[0] >= options.shard[1])
      ) {
        throw new Error(`连接 ${connection.id} 的分片编号需小于分片总数（1–1024），且从 0 开始`);
      }
      if (connection.endpoint) {
        let address: URL;
        try {
          address = new URL(connection.endpoint);
        } catch {
          throw new Error(`连接 ${connection.id} 的 API 地址无效`);
        }
        if (
          address.protocol !== 'https:' ||
          address.username ||
          address.password ||
          address.search ||
          address.hash ||
          !['', '/'].includes(address.pathname)
        ) {
          throw new Error(`连接 ${connection.id} 的官方 API 地址需要 HTTPS 域名，不包含额外路径、凭据或查询参数`);
        }
      }
    }
    if (connection.type === 'discord') {
      if (!/^[1-9][0-9]{5,22}$/.test(connection.account_id)) {
        throw new Error(`连接 ${connection.id} 需要填写 Discord 机器人/应用数字 ID`);
      }
      const options = getOptions(connection);
      const intents = options.intents ?? 37377;
      if (typeof intents !== 'number' || !Number.isSafeInteger(intents) || intents <= 0 || intents > 2147483647) {
        throw new Error(`连接 ${connection.id} 的 Gateway Intents 需要为 1–2147483647 的整数`);
      }
      if (
        options.shard &&
        (options.shard.length !== 2 ||
          typeof options.shard[0] !== 'number' ||
          typeof options.shard[1] !== 'number' ||
          !Number.isInteger(options.shard[0]) ||
          !Number.isInteger(options.shard[1]) ||
          options.shard[0] < 0 ||
          options.shard[1] < 1 ||
          options.shard[1] > 1024 ||
          options.shard[0] >= options.shard[1])
      ) {
        throw new Error(`连接 ${connection.id} 的分片编号需小于分片总数（1–1024），且从 0 开始`);
      }
      if (connection.endpoint) {
        let address: URL;
        try {
          address = new URL(connection.endpoint);
        } catch {
          throw new Error(`连接 ${connection.id} 的 API 地址无效`);
        }
        if (
          address.protocol !== 'https:' ||
          address.username ||
          address.password ||
          address.search ||
          address.hash ||
          !['', '/'].includes(address.pathname)
        ) {
          throw new Error(`连接 ${connection.id} 的 Discord API 地址需要 HTTPS 域名`);
        }
      }
    }
  }
}
</script>

<template>
  <CollectionShell
    :context="context"
    section="connections"
    title="已配置的适配器"
    singular="适配器"
    modal-size="lg"
    hint="点击“新建适配器”选择协议卡片并完成配置。保存后立即热更新生效并持久化，无需重启 Core 服务端。"
    :headers="['连接', '协议', '应用 / 账号', '配置', '运行状态']"
    :create="createAdapter"
    :validate="validateAdapters"
  >
    <template #cells="{ record }">
      <td class="cell-nowrap"><code>{{ record.id }}</code></td>
      <td class="cell-nowrap">{{ connectionName(record.type) }}</td>
      <td class="cell-nowrap">{{ record.account_id || '待填写' }}</td>
      <td class="cell-nowrap">
        <UiBadge :tone="record.enabled ? 'success' : ''">
          {{ record.enabled ? '启用' : '停用' }}
        </UiBadge>
      </td>
      <td class="cell-nowrap">
        <UiBadge :tone="adapterStateTone(findAdapterStatus(context, record.id)?.state)">
          {{ adapterStateLabel(findAdapterStatus(context, record.id)?.state) }}
        </UiBadge>
      </td>
    </template>

    <template #modal="{ draft, persisted, clearError }">
      <div class="field">
        <span>选择适配器类型</span>
        <div class="type-card-grid">
          <button
            v-for="item in adapterTypes"
            :key="item.id"
            type="button"
            :class="['type-card', draft.type === item.id && 'active']"
            :disabled="persisted && draft.type !== item.id"
            @click="selectType(draft, item.id, persisted, clearError)"
          >
            <span class="type-card-icon">
              <AppIcon :name="item.icon" />
            </span>
            <div class="type-card-copy">
              <strong>{{ item.title }}</strong>
              <div class="actions">
                <UiBadge tone="accent">{{ item.tag }}</UiBadge>
              </div>
              <small>{{ item.subtitle }}</small>
            </div>
            <span v-if="draft.type === item.id" class="type-card-check" aria-hidden="true">
              <AppIcon name="check" />
            </span>
          </button>
        </div>
      </div>

      <div v-if="!persisted && draft.type === 'qq.official'" class="form-section">
        <div class="group-tabs">
          <button
            type="button"
            :class="['group-tab', qqCreateMode === 'scan' && 'active']"
            @click="qqCreateMode = 'scan'"
          >
            扫码一键创建（推荐）
          </button>
          <button
            type="button"
            :class="['group-tab', qqCreateMode === 'manual' && 'active']"
            @click="qqCreateMode = 'manual'"
          >
            手动填写
          </button>
        </div>
        <QQOfficialQuickBind
          v-if="qqCreateMode === 'scan'"
          :active="false"
          @bound="payload => applyQQBindResult(draft, payload, clearError)"
        />
      </div>

      <div class="form-grid">
        <UiField
          label="连接 ID *"
          :model-value="draft.id"
          :readonly="persisted"
          placeholder="qq-main"
          hint="用于消息路由引用；保存后保持稳定。"
          @update:model-value="value => (draft.id = String(value))"
        />
        <UiField
          :label="accountLabel(draft.type)"
          :model-value="draft.account_id"
          :readonly="persisted && (draft.type === 'qq.official' || draft.type === 'discord')"
          :placeholder="accountPlaceholder(draft.type)"
          :hint="(draft.type === 'qq.official' || draft.type === 'discord') ? '作为平台身份作用域；更换应用需同时迁移相关路由。' : ''"
          @update:model-value="value => (draft.account_id = String(value))"
        />
      </div>

      <UiSecretField
        :label="secretLabel(draft.type)"
        :model-value="secretDisplayValue(draft)"
        :readonly="!!draft._generateSecret"
        :placeholder="secretPlaceholder(draft.type)"
        hint="支持直接填写 32–4096 字符密钥（自动创建凭据文件）、填写 file:/env: 引用；选择随机生成时保存后会弹出一次性明文密钥。"
        @update:model-value="value => updateSecret(draft, value)"
      >
        <template v-if="draft.type !== 'qq.official' && draft.type !== 'discord'" #append>
          <button type="button" @click="toggleGenerateSecret(draft)">
            {{ draft._generateSecret ? '取消生成' : '随机生成' }}
          </button>
        </template>
      </UiSecretField>

      <UiCheckbox
        label="启用此连接"
        :model-value="draft.enabled"
        @update:model-value="value => (draft.enabled = value)"
      />

      <div v-if="draft.type === 'qq.official'" class="form-section">
        <h3>官方应用设置</h3>
        <UiCheckbox
          label="使用沙盒环境"
          :model-value="!!getOptions(draft).sandbox"
          @update:model-value="value => changeOption(draft, 'sandbox', value)"
        />
        <p class="muted">
          生产环境与沙盒的开放会话和成员范围由 QQ 开放平台控制。AppSecret 会自动保存为独立凭据文件。
        </p>
        <div class="choice-list">
          <UiCheckbox
            v-for="item in intentOptions"
            :key="item.value"
            :label="item.label"
            :model-value="hasIntent(effectiveIntents(draft, 33554432), item.value)"
            @update:model-value="checked => toggleIntent(draft, 33554432, item.value, checked)"
          />
        </div>
        <p class="muted">事件权限需在开放平台申请；勾选只声明订阅。默认只订阅 QQ 群与 C2C。</p>
        <details>
          <summary>高级连接设置</summary>
          <UiField
            label="API 地址（留空使用官方默认值）"
            :model-value="draft.endpoint"
            placeholder="https://api.bot.qq.com"
            @update:model-value="value => (draft.endpoint = String(value))"
          />
          <UiField
            label="事件 Intents 位掩码"
            type="number"
            :min="0"
            :max="4294967295"
            :step="1"
            hint="0 使用默认群/C2C事件；频道全部消息（512）需申请私域权限。"
            :model-value="getOptions(draft).intents ?? 33554432"
            @update:model-value="value => changeOption(draft, 'intents', value)"
          />
          <div class="form-grid">
            <UiField
              label="分片编号"
              type="number"
              :min="0"
              :step="1"
              :model-value="shardIndex(draft)"
              @update:model-value="value => setShardIndex(draft, value)"
            />
            <UiField
              label="分片总数"
              type="number"
              :min="1"
              :max="1024"
              :step="1"
              :model-value="shardTotal(draft)"
              @update:model-value="value => setShardTotal(draft, value)"
            />
          </div>
          <p class="muted">单个 Core 保持默认 0 / 1。多分片需自行部署对应实例，避免同一分片重复登录。</p>
        </details>
      </div>

      <div v-else-if="draft.type === 'discord'" class="form-section">
        <h3>Discord 应用设置</h3>
        <div class="choice-list">
          <UiCheckbox
            v-for="item in discordIntentOptions"
            :key="item.value"
            :label="item.label"
            :model-value="hasIntent(effectiveIntents(draft, 37377), item.value)"
            @update:model-value="checked => toggleIntent(draft, 37377, item.value, checked)"
          />
        </div>
        <p class="muted">
          默认勾选所需频道/私信与 Message Content 权限；请确保在 Discord Developer Portal 启用了 Message Content Intent。
        </p>
        <details>
          <summary>高级连接设置</summary>
          <UiField
            label="API 地址（留空使用官方默认值）"
            :model-value="draft.endpoint"
            placeholder="https://discord.com"
            @update:model-value="value => (draft.endpoint = String(value))"
          />
          <UiField
            label="Gateway Intents 位掩码"
            type="number"
            :min="1"
            :max="2147483647"
            :step="1"
            :model-value="getOptions(draft).intents ?? 37377"
            @update:model-value="value => changeOption(draft, 'intents', value)"
          />
          <div class="form-grid">
            <UiField
              label="分片编号"
              type="number"
              :min="0"
              :step="1"
              :model-value="shardIndex(draft)"
              @update:model-value="value => setShardIndex(draft, value)"
            />
            <UiField
              label="分片总数"
              type="number"
              :min="1"
              :max="1024"
              :step="1"
              :model-value="shardTotal(draft)"
              @update:model-value="value => setShardTotal(draft, value)"
            />
          </div>
        </details>
      </div>

      <template v-else>
        <UiField
          label="正向 WebSocket 地址 *"
          :model-value="draft.endpoint"
          placeholder="ws://127.0.0.1:3001"
          hint="由 OneBot 实现（如 NapCat / Lagrange）提供。"
          @update:model-value="value => (draft.endpoint = String(value))"
        />
        <UiCheckbox
          label="允许远程明文连接 (ws)"
          :model-value="draft.allow_insecure_remote"
          @update:model-value="value => (draft.allow_insecure_remote = value)"
        />
        <p class="muted">本机连接可使用 ws；跨机器连接优先使用 wss。</p>
      </template>
    </template>

    <template #extra="{ context: ctx, view }">
      <UiCard title="当前运行的适配器">
        <UiTable
          v-if="runtimeAdapters(ctx).length"
          :headers="['连接', '状态', '能力', '丢弃事件', '最后错误']"
          :has-rows="true"
        >
          <tr v-for="item in runtimeAdapters(ctx)" :key="item.id">
            <td class="cell-nowrap"><code>{{ item.id }}</code></td>
            <td class="cell-nowrap">
              <UiBadge :tone="adapterStateTone(item.state)">
                {{ stateLabels[item.state] || item.state }}
              </UiBadge>
            </td>
            <td :title="(item.capabilities || []).join(' / ') || undefined">{{ formatAdapterCapabilities(item.capabilities) }}</td>
            <td class="cell-nowrap">{{ item.dropped || 0 }}</td>
            <td class="cell-nowrap" :title="item.last_error || undefined">
              {{ formatAdapterError(item.last_error) }}
            </td>
          </tr>
        </UiTable>
        <UiEmpty
          v-else
          title="还没有运行中的连接"
          text="点击上方“新建适配器”添加配置并启用，保存后将立即热更新并建立连接。"
        />
        <div class="actions">
          <button type="button" :disabled="view.task.busy" @click="view.run(() => ctx.navigate('routes'))">
            前往设置消息路由
          </button>
        </div>
      </UiCard>
    </template>
  </CollectionShell>
</template>
