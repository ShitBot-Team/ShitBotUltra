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
  { id: 'offline', label: '离线身份 · offline' },
];

const localID = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;
const secretRef = /^(?:file:|env:)[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;

function createNode(config: Partial<Configuration>): NodeRecord {
  const peer = (config.nodes || [])[0];
  return {
    id: '',
    network_id: peer?.network_id || 'main',
    server_id: '',
    token: '',
    _generateSecret: true,
    identity_mode: peer?.identity_mode || 'offline',
    session_authority: !peer,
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
      throw new Error('节点、网络、服务器 ID 需为 1–64 位字母、数字、点、下划线或短横线；节点 ID 不可重复');
    }
    ids.add(node.id);
    if (!secretRef.test(node.token) || tokens.has(node.token)) {
      throw new Error(`节点 ${node.id} 需要独立的凭据（点“随机生成”或填写 file:/env: 引用），且不能与其他节点或管理凭据相同`);
    }
    tokens.add(node.token);
    const network = networks.get(node.network_id) || { mode: node.identity_mode, authorities: 0 };
    if (network.mode !== node.identity_mode) {
      throw new Error(`网络 ${node.network_id} 中所有节点的身份模式需要一致`);
    }
    if (node.session_authority) network.authorities++;
    networks.set(node.network_id, network);
  }

  for (const [id, network] of networks) {
    if (network.authorities !== 1) {
      throw new Error(`网络 ${id} 必须有且只有一个“玩家会话权威”节点`);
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
  return [node.session_authority && '会话权威', node.login_gate && '登录检查'].filter(Boolean).join(' / ') || '动作节点';
}

function tokenDisplayValue(node: NodeRecord): string {
  return node._generateSecret
    ? '（保存时将自动生成 64 位随机节点令牌并保存为 file: 凭据）'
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
</script>

<template>
  <CollectionShell
    :context="context"
    section="nodes"
    title="服务器节点"
    singular="服务器节点"
    modal-size="lg"
    hint="每个群组只能有一个玩家会话权威节点。"
    :headers="['节点', '网络 / 服务器', '身份模式', '职责', '当前连接']"
    :create="createNode"
    :validate="validateNodes"
  >
    <template #cells="{ record }">
      <td>{{ record.id }}</td>
      <td>{{ record.network_id }} / {{ record.server_id }}</td>
      <td>{{ modeLabel(record.identity_mode) }}</td>
      <td>{{ roleLabel(record) }}</td>
      <td>
        <UiBadge :tone="findNodeStatus(context, record.id)?.connected ? 'success' : ''">
          {{ findNodeStatus(context, record.id)?.connected ? '在线' : '未连接' }}
        </UiBadge>
      </td>
    </template>

    <template #modal="{ draft, persisted }">
      <div class="form-grid">
        <UiField
          label="节点 ID *"
          :model-value="draft.id"
          :readonly="persisted"
          placeholder="lobby-node"
          @update:model-value="value => (draft.id = String(value))"
        />
        <UiField
          label="网络 / 群组 ID *"
          :model-value="draft.network_id"
          placeholder="main"
          hint="共享玩家身份、绑定与白名单的服务器使用同一群组（对应“服务器群组”中的群组 ID）。"
          @update:model-value="value => (draft.network_id = String(value))"
        />
        <UiField
          label="服务器 ID *"
          :model-value="draft.server_id"
          placeholder="lobby"
          @update:model-value="value => (draft.server_id = String(value))"
        />
        <UiSelect
          label="玩家身份模式"
          :model-value="draft.identity_mode"
          :items="modes"
          @update:model-value="value => { if (value) draft.identity_mode = value as Player['identity_mode']; }"
        />
      </div>

      <div class="input-inline">
        <UiSecretField
          label="节点身份令牌 (Token) *"
          :model-value="tokenDisplayValue(draft)"
          :readonly="!!draft._generateSecret"
          placeholder="输入 32+ 位密钥、file:node.token 引用，或点右侧随机生成"
          hint="每个游戏节点需独立凭据，游戏端插件配置同一值即可连接。"
          @update:model-value="value => updateNodeToken(draft, value)"
        />
        <button type="button" @click="toggleGenerateToken(draft)">
          {{ draft._generateSecret ? '取消生成' : '随机生成' }}
        </button>
      </div>

      <div class="form-section">
        <h3>玩家会话与准入</h3>
        <UiCheckbox
          label="作为网络玩家会话的权威来源"
          :model-value="draft.session_authority"
          @update:model-value="value => (draft.session_authority = value)"
        />
        <UiCheckbox
          label="执行登录准入检查"
          :model-value="draft.login_gate"
          @update:model-value="value => (draft.login_gate = value)"
        />
        <p class="muted">
          单服通常启用两项；代理网络应选择真正掌握全网玩家会话的节点作为唯一权威来源。登录拦截需要游戏端实现 login.authorize。
        </p>
      </div>

      <details class="form-section node-advanced">
        <summary>允许的游戏动作</summary>
        <UiChoices
          label="Core 可请求的动作"
          :model-value="draft.actions"
          :items="actionChoices"
          @update:model-value="value => (draft.actions = value as NodeAction[])"
        />
        <p class="muted">只有 Core 和游戏端都允许的动作才会生效。</p>
      </details>
    </template>

    <template #extra="{ context: ctx, view }">
      <UiCard title="当前运行的节点">
        <UiTable
          v-if="ctx.state.connections.nodes.length"
          :headers="['节点', '平台', '连接状态', '游戏端声明的能力']"
          :has-rows="true"
        >
          <tr v-for="node in ctx.state.connections.nodes" :key="node.id">
            <td>{{ node.id }}</td>
            <td>{{ node.platform || '—' }}</td>
            <td>
              <UiBadge :tone="node.connected ? 'success' : ''">
                {{ node.connected ? '在线' : '离线' }}
              </UiBadge>
            </td>
            <td>{{ formatCapabilities(node.capabilities) }}</td>
          </tr>
        </UiTable>
        <UiEmpty
          v-else
          title="还没有游戏节点连接"
          text="保存节点配置后立即生效，再在游戏端填写 Bridge 地址、节点 ID 与凭据即可连接。"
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
</style>
