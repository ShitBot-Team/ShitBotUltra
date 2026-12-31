<script setup lang="ts">
import CollectionShell from '@/components/CollectionShell.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCheckbox from '@/components/UiCheckbox.vue';
import UiChoices from '@/components/UiChoices.vue';
import UiField from '@/components/UiField.vue';
import UiSelect from '@/components/UiSelect.vue';
import UiTextarea from '@/components/UiTextarea.vue';
import type { AppContext, CommandConfig, Configuration } from '@/types/api';

type CommandRecord = {
  [K in keyof CommandConfig]: CommandConfig[K];
};

defineProps<{
  context: AppContext;
}>();

const roles = [
  { id: 'owner', label: '群主 / 所有者 · owner' },
  { id: 'moderator', label: '管理员（含群主）· moderator' },
  { id: 'member', label: '成员（含管理员）· member' },
];
const reserved = new Set([
  'bind',
  'unbind',
  'bindings',
  'online',
  'help',
  'profile',
  'inventory',
  'tps',
  'resetpassword',
  'changepassword',
  'setemail',
]);
const localID = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;
const encoder = new TextEncoder();

const headers = ['名称', '目标节点', '模板', '可用角色', '冷却'];

function roleLabel(id: string): string {
  return roles.find(role => role.id === id)?.label || id;
}

function roleChoices(currentRoles?: string[]) {
  const custom = (currentRoles || [])
    .filter(id => !roles.some(role => role.id === id))
    .map(id => ({ id, label: `${id} · 自定义 / 历史角色` }));
  return [...roles, ...custom];
}

function executableNodes(config?: Partial<Configuration>) {
  return (config?.nodes || []).filter(node => node.actions?.includes('command.execute'));
}

function executableNodeItems(config?: Partial<Configuration>) {
  return executableNodes(config).map(node => ({
    id: node.id,
    label: `${node.id} · ${node.server_id}`,
  }));
}

function createCommand(config: Partial<Configuration>): CommandRecord {
  const defaultNode = executableNodes(config)[0];
  return {
    name: '',
    group_id: defaultNode?.network_id || '',
    node_id: defaultNode?.id || '',
    route_ids: [],
    template: '',
    arguments: [],
    roles: ['moderator'],
    require_binding: true,
    cooldown_seconds: 10,
  };
}

function routesForNode(config: Partial<Configuration>, nodeId?: string) {
  return (config.routes || [])
    .filter(r => r.commands && (!nodeId || (r.node_ids || []).includes(nodeId)))
    .map(r => ({ id: r.id, label: `${r.id}${r.command_prefix ? ` (${r.command_prefix})` : ''}` }));
}

function validateCommands(commands: CommandRecord[], config: Partial<Configuration>): void {
  if (commands.length > 512) throw new Error('最多可配置 512 个快捷命令');
  const scopedIds = new Set<string>();
  const allowedNodes = config.nodes || [];

  for (const command of commands) {
    const argumentsList = command.arguments || [];
    const scopeKey = `${command.node_id}\x1f${command.name}`;
    if (!localID.test(command.name) || scopedIds.has(scopeKey) || reserved.has(command.name)) {
      throw new Error(`命令名 ${command.name || '（空）'} 在节点 ${command.node_id} 无效、重复或与内置命令重名`);
    }
    scopedIds.add(scopeKey);

    if (!allowedNodes.some(node => node.id === command.node_id && node.actions?.includes('command.execute'))) {
      throw new Error(`命令 ${command.name} 需要选择允许执行控制台命令的节点`);
    }
    if (!command.template?.trim() || encoder.encode(command.template).length > 2048 || /[\r\n\x00]/.test(command.template)) {
      throw new Error(`命令 ${command.name} 的模板不能为空、包含换行或超过 2048 UTF-8 字节`);
    }
    if (!Number.isInteger(command.cooldown_seconds) || command.cooldown_seconds < 1 || command.cooldown_seconds > 86400) {
      throw new Error(`命令 ${command.name} 的冷却时间需为 1–86400 秒`);
    }
    if (argumentsList.length > 16 || argumentsList.some(pattern => encoder.encode(pattern).length > 512)) {
      throw new Error(`命令 ${command.name} 最多支持 16 个参数，每条正则最多 512 UTF-8 字节`);
    }
    for (const match of command.template.matchAll(/\{([^{}]+)\}/g)) {
      if (match[1] === 'player' && command.require_binding) continue;
      if (!argumentsList.some((_, index) => match[1] === String(index))) {
        throw new Error(`命令 ${command.name} 的占位符 ${match[0]} 缺少对应参数规则；{player} 需要开启绑定要求`);
      }
    }
  }
}

function normalizeAdminRole(draft: CommandRecord) {
  draft.roles = Array.from(new Set((draft.roles || []).map(role => (role === 'admin' ? 'moderator' : role))));
}
</script>

<template>
  <CollectionShell
    :context="context"
    section="commands"
    title="会话快捷命令"
    singular="命令"
    hint="把受限的会话指令映射到游戏控制台命令。目标节点需允许 command.execute，消息路由需开启会话命令。"
    :headers="headers"
    :create="createCommand"
    :validate="validateCommands"
  >
    <template #cells="{ record }">
      <td>/{{ record.name }}</td>
      <td>{{ record.node_id }}</td>
      <td>{{ record.template }}</td>
      <td>
        <template v-if="(record.roles || []).length">
          {{ record.roles.map(roleLabel).join(' / ') }}
        </template>
        <UiBadge v-else tone="warning">所有角色</UiBadge>
      </td>
      <td>{{ record.cooldown_seconds }} 秒</td>
    </template>

    <template #modal="{ draft, config, persisted, clearError }">
      <div class="form-grid">
        <UiField
          label="命令名"
          :model-value="draft.name"
          :readonly="persisted"
          placeholder="hello"
          hint="不填写开头的 /；用户通过 /命令名 参数 调用。"
          @update:model-value="value => { draft.name = String(value); clearError(); }"
        />
        <UiSelect
          label="目标节点"
          :model-value="draft.node_id"
          :items="executableNodeItems(config)"
          @update:model-value="value => { draft.node_id = value; draft.group_id = (config.nodes || []).find(n => n.id === value)?.network_id || ''; clearError(); }"
        />
        <UiField
          label="游戏控制台命令模板"
          :model-value="draft.template"
          placeholder="say {player} {0}"
          hint="{0}、{1} 按顺序取参数；{player} 来自已绑定的玩家。"
          @update:model-value="value => { draft.template = String(value); clearError(); }"
        />
        <UiField
          label="同一发送者的冷却（秒）"
          :model-value="draft.cooldown_seconds"
          type="number"
          :min="1"
          :max="86400"
          :step="1"
          @update:model-value="value => { draft.cooldown_seconds = value as number; clearError(); }"
        />
      </div>

      <p v-if="!executableNodes(config).length" class="muted">
        没有允许 command.execute 的节点，请先在“服务器管理”中启用对应动作权限。
      </p>

      <UiChoices
        v-if="routesForNode(config, draft.node_id).length"
        label="限定可用消息路由（不选则允许该节点的全部命令路由）"
        :model-value="draft.route_ids || []"
        :items="routesForNode(config, draft.node_id)"
        @update:model-value="value => { draft.route_ids = value; clearError(); }"
      />

      <div class="form-section">
        <h3>参数与绑定</h3>
        <UiCheckbox
          label="要求发送者恰好绑定一个玩家"
          :model-value="draft.require_binding"
          @update:model-value="value => { draft.require_binding = value; clearError(); }"
        />
        <UiTextarea
          label="参数正则（每行一条，按参数顺序）"
          :model-value="(draft.arguments || []).join('\n')"
          :rows="4"
          @update:model-value="value => { draft.arguments = value ? value.split('\n') : []; clearError(); }"
        />
        <p class="muted">
          例如 <code>[A-Za-z0-9_]{1,16}</code> 限制一个玩家名参数。Core 服务端使用正则表达式（支持 RE2 语法）校验整段参数；不填写规则表示此命令不接受参数。
        </p>
      </div>

      <div class="form-section">
        <h3>会话角色权限</h3>
        <UiChoices
          label="允许执行的角色"
          :model-value="draft.roles"
          :items="roleChoices(draft.roles)"
          @update:model-value="value => { draft.roles = value; clearError(); }"
        />
        <div v-if="(draft.roles || []).includes('admin')">
          <p class="muted">旧配置中的 admin 不会匹配内置适配器。OneBot 与官方 QQ 都将管理员归一为 moderator。</p>
          <button type="button" @click="normalizeAdminRole(draft); clearError()">
            将 admin 改为 moderator
          </button>
        </div>
        <p class="muted">
          {{
            draft.roles?.length
              ? 'OneBot 可提供群角色；官方机器人只信任事件明确提供的角色，没有角色信息时按普通成员处理。'
              : '未选择角色时，所有发送者都可调用；参数规则与绑定要求仍然生效。'
          }}
        </p>
      </div>

      <p class="muted">bind、unbind、bindings、online、help、profile、inventory、tps、resetpassword、changepassword、setemail 为内置命令，不可重名。</p>
    </template>
  </CollectionShell>
</template>
