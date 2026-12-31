<script setup lang="ts">
import { computed, reactive } from 'vue';
import PageShell from '@/components/PageShell.vue';
import UiCard from '@/components/UiCard.vue';
import UiEmpty from '@/components/UiEmpty.vue';
import UiField from '@/components/UiField.vue';
import UiPre from '@/components/UiPre.vue';
import UiSelect from '@/components/UiSelect.vue';
import UiTextarea from '@/components/UiTextarea.vue';
import { usePage } from '@/composables/usePage';
import { askConfirm } from '@/composables/useConfirm';
import { actionsAPI } from './api';
import type { AppContext, NodeAction, Player } from '@/types/api';

interface ActionDefinition {
  id: NodeAction;
  label: string;
  effect?: boolean;
}

const props = defineProps<{
  context: AppContext;
}>();

const definitions: ActionDefinition[] = [
  { id: 'chat.send', label: '发送游戏消息', effect: true },
  { id: 'player.kick', label: '踢出玩家', effect: true },
  { id: 'command.execute', label: '执行游戏控制台命令', effect: true },
  { id: 'inventory.read', label: '读取背包快照' },
  { id: 'tps.read', label: '读取游戏性能' },
  { id: 'permission.check', label: '查询权限' },
  { id: 'placeholder.resolve', label: '解析占位符' },
];

const s = reactive<{
  node: string;
  type: NodeAction | '';
  text: string;
  name: string;
  uuid: string;
  reason: string;
  payload: string;
  result: unknown | null;
}>({
  node: '',
  type: '',
  text: '',
  name: '',
  uuid: '',
  reason: '管理员操作',
  payload: '{}',
  result: null,
});

const view = usePage(props.context, {
  load: async () => {
    props.context.state.connections = await api.connections();
  },
});

const api = actionsAPI(view.signal);

const connectedNodes = computed(() =>
  (props.context.state.connections.nodes || []).filter(n => n.connected)
);

const selectedNode = computed(() =>
  (props.context.state.connections.nodes || []).find(n => n.id === s.node)
);

const available = computed(() =>
  definitions.filter(
    d =>
      selectedNode.value?.connected &&
      selectedNode.value.capabilities.includes(d.id) &&
      selectedNode.value.allowed_actions?.includes(d.id)
  )
);

function onNodeChange(value: string) {
  s.node = value;
  s.type = '';
  s.result = null;
}

function onTypeChange(value: string) {
  s.type = value as NodeAction | '';
  s.text = '';
  s.result = null;
}

function buildPayload(): Record<string, unknown> {
  if (s.type === 'chat.send') {
    if (!s.text.trim()) throw new Error('请输入消息内容');
    return {
      text: s.text,
      origin_id:
        'webui:' +
        (crypto.randomUUID?.() ||
          Date.now().toString(36) + '-' + Math.random().toString(36).slice(2)),
    };
  }
  if (s.type === 'command.execute') {
    if (!s.text.trim()) throw new Error('请输入游戏命令');
    return { command: s.text, actor_id: 'admin:webui' };
  }
  if (s.type === 'tps.read') return {};
  if (s.type === 'player.kick' || s.type === 'inventory.read') {
    const network = props.context.state.networks.find(n => n.id === selectedNode.value?.network_id);
    if (!s.name.trim() || !network) throw new Error('请输入玩家名并选择有效节点');
    const player: { name: string; identity_mode: Player['identity_mode']; uuid?: string } = {
      name: s.name.trim(),
      identity_mode: network.identity_mode,
    };
    if (s.uuid.trim()) player.uuid = s.uuid.trim();
    if (network.identity_mode !== 'offline' && !player.uuid) {
      throw new Error('正版 / 转发身份需要玩家 UUID');
    }
    return s.type === 'player.kick' ? { player, reason: s.reason } : { player };
  }
  const data = JSON.parse(s.payload) as unknown;
  if (!data || typeof data !== 'object' || Array.isArray(data)) {
    throw new Error('参数必须是 JSON 对象');
  }
  return data as Record<string, unknown>;
}

async function sendAction() {
  await view.run(async () => {
    const definition = available.value.find(d => d.id === s.type);
    if (!definition) throw new Error('节点已断线或不再允许此动作，请刷新状态');
    const payload = buildPayload();
    if (
      definition.effect &&
      !(await askConfirm({
        title: `确认执行「${definition.label}」`,
        message: `即将向节点「${s.node}」发送一次性动作：${JSON.stringify(payload)}`,
        confirmLabel: '确认发送',
        cancelLabel: '取消',
        danger: true,
      }))
    ) {
      return;
    }
    s.result = null;
    s.result = await api.execute(s.node, definition.id, payload);
    view.notify('节点已返回结果。');
  });
}
</script>

<template>
  <PageShell :task="view.task">
    <UiCard title="发送节点动作">
      <p class="muted">仅显示节点已声明且当前运行配置允许的动作；在服务器管理中保存权限更改后会立即热更新生效。</p>

      <UiEmpty
        v-if="!connectedNodes.length"
        title="当前没有在线的游戏节点"
        text="请先前往「服务器管理」添加节点并完成游戏端连接，连接上线后即可在此发送管理动作。"
      >
        <template #action>
          <button type="button" class="primary" @click="context.navigate('nodes')">
            前往服务器管理
          </button>
        </template>
      </UiEmpty>

      <template v-else>
      <div class="form-grid">
        <UiSelect
          label="在线节点"
          :model-value="s.node"
          :items="connectedNodes"
          @update:model-value="onNodeChange"
        />
        <UiSelect
          label="动作"
          :model-value="s.type"
          :items="available"
          @update:model-value="onTypeChange"
        />
      </div>

      <UiTextarea
        v-if="s.type === 'chat.send' || s.type === 'command.execute'"
        :label="s.type === 'chat.send' ? '消息内容' : '游戏控制台命令'"
        v-model="s.text"
        :rows="4"
      />

      <div v-if="s.type === 'player.kick' || s.type === 'inventory.read'" class="form-grid">
        <UiField
          label="玩家名"
          :model-value="s.name"
          @update:model-value="v => { s.name = String(v); }"
        />
        <UiField
          label="玩家 UUID"
          :model-value="s.uuid"
          @update:model-value="v => { s.uuid = String(v); }"
        />
        <UiField
          v-if="s.type === 'player.kick'"
          label="踢出原因"
          :model-value="s.reason"
          @update:model-value="v => { s.reason = String(v); }"
        />
      </div>

      <div v-if="s.type === 'permission.check' || s.type === 'placeholder.resolve'" class="form-section">
        <h3>平台参数</h3>
        <p v-if="s.type === 'permission.check'" class="muted">
          Bridge v1 字段：<code>{"player":{"name":"Steve","identity_mode":"offline"},"permission":"sbu.admin"}</code>（也兼容 <code>node</code>）。
        </p>
        <p v-else class="muted">
          Bridge v1 字段：<code>{"player":{"name":"Steve","identity_mode":"offline"},"text":"%player_name%"}</code>。
        </p>
        <UiTextarea
          label="参数 JSON"
          v-model="s.payload"
          :rows="8"
        />
      </div>

      <div class="actions">
        <button
          type="button"
          class="primary"
          :disabled="view.task.busy || !available.some(d => d.id === s.type)"
          @click="sendAction"
        >
          发送动作
        </button>
      </div>

      <p class="muted">命令只发送到游戏控制台。请求失败不会自动重发；结果未知时先到服务器确认。</p>
      </template>
    </UiCard>

    <UiCard v-if="s.result !== null" title="动作结果">
      <UiPre :value="s.result" />
    </UiCard>
  </PageShell>
</template>
