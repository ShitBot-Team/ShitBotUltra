<script setup lang="ts">
import CollectionShell from '@/components/CollectionShell.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCard from '@/components/UiCard.vue';
import UiCheckbox from '@/components/UiCheckbox.vue';
import UiChoices from '@/components/UiChoices.vue';
import UiEmpty from '@/components/UiEmpty.vue';
import UiField from '@/components/UiField.vue';
import UiSecretField from '@/components/UiSecretField.vue';
import UiSelect, { type SelectItem } from '@/components/UiSelect.vue';
import UiTable from '@/components/UiTable.vue';
import { compatLabel, compatTone, nodeVersionSummary } from '@/utils/compatibility';
import { safeLink } from '@/utils/format';
import type {
  AppContext,
  Configuration,
  NodeAction,
  NodeConnection,
  NodeDraft,
  Player,
} from '@/types/api';

defineProps<{
  context: AppContext;
}>();

type NodeRecord = { [K in keyof NodeDraft]: NodeDraft[K] };

const actions: NodeAction[] = [
  'chat.send',
  'player.kick',
  'command.execute',
  'inventory.read',
  'tps.read',
  'permission.check',
  'placeholder.resolve',
  'password.reset',
  'password.change',
];

const actionLabels: Record<string, string> = {
  'chat.send': '游戏聊天与广播',
  'player.kick': '踢出玩家',
  'command.execute': '执行控制台命令',
  'inventory.read': '读取背包',
  'tps.read': '读取服务器性能',
  'permission.check': '检查玩家权限',
  'placeholder.resolve': '解析占位符',
  'password.reset': '密码重置',
  'password.change': '修改密码',
};

const actionChoices = actions.map(id => ({
  id,
  label: `${actionLabels[id]} · ${id}`,
}));

const modes: SelectItem[] = [
  { id: 'online', label: '正版验证 · online' },
  { id: 'forwarded', label: '代理转发 · forwarded' },
  { id: 'offline', label: '离线验证 · offline' },
];

const localID = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;
const secretRef = /^(?:file:|env:)[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;

interface GroupChoice {
  id: string;
  label: string;
  identityMode: Player['identity_mode'];
  explicit: boolean;
}

function getGroupChoices(config: Partial<Configuration>): GroupChoice[] {
  const result: GroupChoice[] = [];
  const seen = new Set<string>();
  for (const g of config.server_groups || []) {
    if (!g.id || seen.has(g.id)) continue;
    seen.add(g.id);
    result.push({
      id: g.id,
      label: g.name && g.name !== g.id ? `${g.name}（${g.id}）` : g.id,
      identityMode: (g.identity_mode || 'offline') as Player['identity_mode'],
      explicit: true,
    });
  }
  for (const n of config.nodes || []) {
    if (!n.network_id || seen.has(n.network_id)) continue;
    seen.add(n.network_id);
    result.push({
      id: n.network_id,
      label: `${n.network_id}（已有节点）`,
      identityMode: (n.identity_mode || 'offline') as Player['identity_mode'],
      explicit: false,
    });
  }
  return result;
}

function groupSelectItems(config: Partial<Configuration>): SelectItem[] {
  return getGroupChoices(config).map(item => ({
    id: item.id,
    label: `${item.label} · ${modeLabel(item.identityMode)}`,
  }));
}

function findMatchedGroup(config: Partial<Configuration>, groupId: string): GroupChoice | undefined {
  return getGroupChoices(config).find(item => item.id === groupId);
}

function applyGroupSelection(node: NodeRecord, config: Partial<Configuration>, groupId: string): void {
  if (!groupId) return;
  node.network_id = groupId;
  const matched = findMatchedGroup(config, groupId);
  if (matched) {
    node.identity_mode = matched.identityMode;
  }
}

function createNode(config: Partial<Configuration>): NodeRecord {
  const groups = getGroupChoices(config);
  const firstGroup = groups[0];
  const targetNetworkId = firstGroup?.id || 'main';
  const targetMode = firstGroup?.identityMode || 'offline';
  const hasAuthorityInGroup = (config.nodes || []).some(
    n => n.network_id === targetNetworkId && n.session_authority
  );
  return {
    id: '',
    network_id: targetNetworkId,
    server_id: '',
    token: '',
    _generateSecret: true,
    identity_mode: targetMode,
    session_authority: !hasAuthorityInGroup,
    login_gate: true,
    actions: ['chat.send', 'player.kick', 'inventory.read', 'tps.read'],
  };
}

function validateNodes(nodes: NodeRecord[], config: Partial<Configuration>): void {
  if (nodes.length > 256) throw new Error('最多可配置 256 个服务器节点');
  const ids = new Set<string>();
  const tokens = new Set<string>();
  if (config.http?.admin_token) tokens.add(config.http.admin_token);
  const networks = new Map<string, { mode: string; authorities: number }>();

  for (const node of nodes) {
    if (![node.id, node.network_id, node.server_id].every(value => localID.test(value)) || ids.has(node.id)) {
      throw new Error('节点、所属群组和子服标识需为 1–64 位字母、数字、点、下划线或短横线；节点标识不可重复');
    }
    ids.add(node.id);
    if (!secretRef.test(node.token) || tokens.has(node.token)) {
      throw new Error(`节点「${node.id}」需要独立的凭据（点“随机生成”或填写 file:/env: 引用），且不能与其他节点或管理凭据相同`);
    }
    tokens.add(node.token);
    const network = networks.get(node.network_id) || { mode: node.identity_mode, authorities: 0 };
    if (network.mode !== node.identity_mode) {
      throw new Error(`服务器群组「${node.network_id}」中所有节点的验证模式必须一致`);
    }
    const explicitGroup = (config.server_groups || []).find(g => g.id === node.network_id);
    if (explicitGroup && explicitGroup.identity_mode !== node.identity_mode) {
      throw new Error(`节点「${node.id}」的验证模式（${node.identity_mode}）与服务器群组「${node.network_id}」（${explicitGroup.identity_mode}）不一致`);
    }
    if (node.session_authority) network.authorities++;
    networks.set(node.network_id, network);
  }

  for (const [id, network] of networks) {
    if (network.authorities !== 1) {
      throw new Error(`服务器群组「${id}」必须有且只有一个“会话主节点”（若需转移主节点，可先点“稍后统一保存”修改两个节点再统一保存）`);
    }
  }
}

function findNodeStatus(context: AppContext, id: string): NodeConnection | undefined {
  return context.state.connections.nodes.find(item => item.id === id);
}

function modeLabel(mode: string): string {
  return modes.find(item => item.id === mode)?.label || mode;
}

function roleLabel(node: NodeRecord): string {
  return [node.session_authority && '会话主节点', node.login_gate && '登录准入'].filter(Boolean).join(' / ') || '动作节点';
}

function tokenDisplayValue(node: NodeRecord): string {
  return node._generateSecret
    ? '（保存时自动生成 64 位随机令牌，并弹出一次性明文）'
    : (node._rawSecret || node.token || '');
}

function updateNodeToken(node: NodeRecord, value: string): void {
  node._generateSecret = false;
  const trimmed = value.trim();
  if (trimmed.startsWith('file:') || trimmed.startsWith('env:') || trimmed === '') {
    node.token = trimmed;
    node._rawSecret = '';
  } else {
    node._rawSecret = trimmed;
  }
}

function toggleGenerateToken(node: NodeRecord): void {
  node._generateSecret = !node._generateSecret;
  node._rawSecret = '';
}

function formatCapabilities(capabilities?: string[]): string {
  return (capabilities || []).map(id => actionLabels[id] || id).join(' / ') || '—';
}

function incompatibleNodes(context: AppContext): NodeConnection[] {
  return context.state.connections.nodes.filter(n => n.compatibility?.status === 'incompatible');
}

function formatNodeStatusLabel(status?: NodeConnection): string {
  if (status?.connected) return '在线';
  if (status?.compatibility?.status === 'incompatible') return '已拒绝（不适配）';
  return '未连接';
}

function formatNodeStatusTone(status?: NodeConnection): 'success' | 'danger' | '' {
  if (status?.connected) return 'success';
  if (status?.compatibility?.status === 'incompatible') return 'danger';
  return '';
}
</script>

<template>
  <CollectionShell
    :context="context"
    section="nodes"
    title="服务器节点"
    singular="服务器节点"
    modal-size="lg"
    :allow-draft="true"
    hint="每个服务器群组必须有且只有一个会话主节点；转移主节点时可点击弹窗里的“稍后统一保存”。"
    :headers="['节点', '群组 / 子服', '验证模式', '职责', '当前连接']"
    :create="createNode"
    :validate="validateNodes"
  >
    <template #cells="{ record }">
      <td class="cell-nowrap"><code>{{ record.id }}</code></td>
      <td class="cell-nowrap">{{ record.network_id }} / {{ record.server_id }}</td>
      <td class="cell-nowrap">{{ modeLabel(record.identity_mode) }}</td>
      <td class="cell-nowrap">{{ roleLabel(record) }}</td>
      <td class="cell-nowrap">
        <UiBadge :tone="formatNodeStatusTone(findNodeStatus(context, record.id))">
          {{ formatNodeStatusLabel(findNodeStatus(context, record.id)) }}
        </UiBadge>
        <UiBadge
          v-if="findNodeStatus(context, record.id)?.compatibility"
          :tone="compatTone(findNodeStatus(context, record.id)?.compatibility?.status)"
          class="node-compat-tag"
        >
          {{ compatLabel(findNodeStatus(context, record.id)?.compatibility?.status) }}
        </UiBadge>
      </td>
    </template>

    <template #modal="{ draft, config, persisted, clearError }">
      <div class="form-grid">
        <UiField
          label="节点标识 *"
          :model-value="draft.id"
          :readonly="persisted"
          placeholder="lobby-node"
          hint="对应游戏端插件配置中的 node_id。"
          @update:model-value="value => { draft.id = String(value); clearError(); }"
        />
        <UiField
          label="子服标识 *"
          :model-value="draft.server_id"
          placeholder="lobby"
          hint="对应游戏端插件配置中的 server_id。"
          @update:model-value="value => { draft.server_id = String(value); clearError(); }"
        />

        <UiSelect
          v-if="getGroupChoices(config).length"
          label="选择已有服务器群组"
          :model-value="findMatchedGroup(config, draft.network_id)?.id || ''"
          :items="groupSelectItems(config)"
          placeholder="选择群组（自动同步验证模式）"
          hint="选择后会自动匹配该群组的验证模式，避免冲突。"
          @update:model-value="value => { applyGroupSelection(draft, config, value); clearError(); }"
        />
        <UiField
          label="所属群组标识 *"
          :model-value="draft.network_id"
          placeholder="main"
          hint="共享玩家身份、绑定与白名单的节点使用相同群组标识（network_id）。"
          @update:model-value="value => { draft.network_id = String(value); const m = findMatchedGroup(config, draft.network_id); if (m) draft.identity_mode = m.identityMode; clearError(); }"
        />
        <UiSelect
          label="验证模式"
          :model-value="draft.identity_mode"
          :items="modes"
          :disabled="!!findMatchedGroup(config, draft.network_id)?.explicit"
          :hint="findMatchedGroup(config, draft.network_id)?.explicit
            ? '已自动同步所属服务器群组的验证模式（可在“服务器群组”页面统一调整）。'
            : '正版服选 online，代理转发选 forwarded，离线服选 offline。'"
          @update:model-value="value => { if (value) draft.identity_mode = value as Player['identity_mode']; clearError(); }"
        />
      </div>

      <UiSecretField
        label="节点桥接令牌 (Token) *"
        :model-value="tokenDisplayValue(draft)"
        :readonly="!!draft._generateSecret"
        placeholder="输入 32+ 位密钥、file:node.token 引用，或点右侧随机生成"
        hint="每个节点需独立凭据；随机生成后保存时会弹出一次性明文供复制到游戏端。"
        @update:model-value="value => { updateNodeToken(draft, value); clearError(); }"
      >
        <template #append>
          <button type="button" @click="toggleGenerateToken(draft)">
            {{ draft._generateSecret ? '取消生成' : '随机生成' }}
          </button>
        </template>
      </UiSecretField>

      <div class="form-section">
        <h3>玩家会话与准入</h3>
        <UiCheckbox
          label="设为该群组的会话主节点"
          :model-value="draft.session_authority"
          @update:model-value="value => (draft.session_authority = value)"
        />
        <UiCheckbox
          label="执行登录准入检查"
          :model-value="draft.login_gate"
          @update:model-value="value => (draft.login_gate = value)"
        />
        <p class="muted">
          单服通常启用两项；群组网络请选择真正掌握全网玩家会话的节点作为唯一会话主节点（对应配置字段 session_authority / login_gate）。
        </p>
      </div>

      <details class="form-section node-advanced">
        <summary>允许的游戏动作</summary>
        <UiChoices
          label="Core 服务端可请求的动作"
          :model-value="draft.actions"
          :items="actionChoices"
          @update:model-value="value => (draft.actions = value as NodeAction[])"
        />
        <p class="muted">只有 Core 服务端和游戏端插件都允许的动作才会生效。</p>
      </details>
    </template>

    <template #extra="{ context: ctx, view }">
      <UiCard title="当前运行的节点">
        <div
          v-if="incompatibleNodes(ctx).length"
          class="notice error node-compat-alert"
          role="alert"
        >
          <p>
            有 {{ incompatibleNodes(ctx).length }} 个节点因版本不适配被拒绝连接（可能由于 Core 发生了破坏性更新）。请更新对应游戏端插件 / MC API 后重试。
          </p>
        </div>
        <UiTable
          v-if="ctx.state.connections.nodes.length"
          :headers="['节点', '平台', '连接状态', '连接版本', '兼容性', '游戏端声明的能力']"
          :has-rows="true"
        >
          <tr v-for="node in ctx.state.connections.nodes" :key="node.id">
            <td class="cell-nowrap"><code>{{ node.id }}</code></td>
            <td class="cell-nowrap">{{ node.platform || '—' }}</td>
            <td class="cell-nowrap">
              <UiBadge :tone="formatNodeStatusTone(node)">
                {{ formatNodeStatusLabel(node) }}
              </UiBadge>
            </td>
            <td class="cell-nowrap">{{ nodeVersionSummary(node) }}</td>
            <td>
              <div v-if="node.compatibility" class="node-compat-cell">
                <UiBadge :tone="compatTone(node.compatibility.status)">
                  {{ compatLabel(node.compatibility.status) }}
                </UiBadge>
                <small v-if="node.compatibility.message" class="muted">
                  {{ node.compatibility.message }}
                </small>
                <a
                  v-if="(node.compatibility.update_required || node.compatibility.update_available) && safeLink(node.compatibility.update_url)"
                  :href="safeLink(node.compatibility.update_url)"
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  前往更新
                </a>
              </div>
              <span v-else class="muted">—</span>
            </td>
            <td>{{ formatCapabilities(node.capabilities) }}</td>
          </tr>
        </UiTable>
        <UiEmpty
          v-else
          title="还没有游戏节点连接"
          text="保存节点配置后立即生效，再在游戏端填写 Bridge 地址、节点标识与令牌即可连接。"
        />
        <div class="actions">
          <button type="button" :disabled="view.task.busy" @click="view.run(() => ctx.navigate('groups'))">
            管理服务器群组
          </button>
          <button type="button" :disabled="view.task.busy" @click="view.run(() => ctx.navigate('routes'))">
            前往设置消息路由
          </button>
        </div>
      </UiCard>
    </template>
  </CollectionShell>
</template>

<style scoped>
.node-advanced > summary { cursor: pointer; margin-bottom: 8px; font-weight: 600; }
.node-compat-tag { margin-left: 6px; }
.node-compat-alert { margin-bottom: 12px; }
.node-compat-cell { display: flex; flex-direction: column; align-items: flex-start; gap: 4px; }
</style>
