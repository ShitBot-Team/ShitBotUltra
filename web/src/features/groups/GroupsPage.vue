<script setup lang="ts">
import { computed, reactive, ref } from 'vue';
import AppIcon from '@/components/AppIcon.vue';
import PageShell from '@/components/PageShell.vue';
import SettingsToolbar from '@/components/SettingsToolbar.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiBanner from '@/components/UiBanner.vue';
import UiCard from '@/components/UiCard.vue';
import UiCheckbox from '@/components/UiCheckbox.vue';
import UiConfirmModal from '@/components/UiConfirmModal.vue';
import UiEmpty from '@/components/UiEmpty.vue';
import UiField from '@/components/UiField.vue';
import UiModal from '@/components/UiModal.vue';
import UiPre from '@/components/UiPre.vue';
import UiSelect from '@/components/UiSelect.vue';
import UiStatusBadge from '@/components/UiStatusBadge.vue';
import UiSwitchRow from '@/components/UiSwitchRow.vue';
import UiTable from '@/components/UiTable.vue';
import { coreAPI } from '@/api/core';
import { usePage } from '@/composables/usePage';
import { useSettings } from '@/composables/useSettings';
import { bindingsAPI } from '@/features/bindings/api';
import { compatLabel, compatTone, nodeVersionSummary } from '@/utils/compatibility';
import { clone, date } from '@/utils/format';
import type {
  AppContext,
  Binding,
  BindingConfig,
  BlacklistEntry,
  CommandDiagnostic,
  CommandSimulationResult,
  ServerGroupConfig,
  ServerGroupDetail,
} from '@/types/api';

const props = defineProps<{
  context: AppContext;
}>();

const localID = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;

type GroupTab = 'policy' | 'access' | 'nodes' | 'commands';

const runtimeGroups = ref<ServerGroupDetail[]>([]);
const selectedGroupId = ref('');
const activeTab = ref<GroupTab>('policy');

const createModalOpen = ref(false);
const createError = ref('');
const createForm = reactive<ServerGroupConfig>({
  id: '',
  name: '',
  identity_mode: 'online',
  whitelist_enabled: true,
  notes: '',
});

const bindings = ref<Binding[]>([]);
const blacklist = ref<BlacklistEntry[]>([]);
const blForm = reactive({ player_name: '', reason: '', kick: true });

const diagnostics = ref<CommandDiagnostic[]>([]);
const simForm = reactive({ command_name: '', argsText: '', player_name: '', route_id: '' });
const simResult = ref<CommandSimulationResult | null>(null);
const confirmDeleteGroupId = ref('');
const confirmRemoveBlacklistName = ref('');

const view = usePage(props.context, {
  load: () => settings.load(),
  dirty: () => settings.dirty(),
});

const api = coreAPI(view.signal);
const bindApi = bindingsAPI(view.signal);

function defaultBindingPolicy(): BindingConfig {
  const b = settings.state.config.binding;
  return {
    enabled: b?.enabled ?? true,
    code_ttl_seconds: b?.code_ttl_seconds ?? 300,
    max_attempts: b?.max_attempts ?? 5,
    attempt_window_seconds: b?.attempt_window_seconds ?? 600,
    max_players_per_identity: b?.max_players_per_identity ?? 2,
    kick_on_unbind: b?.kick_on_unbind ?? true,
  };
}

function validateGroups(groups: ServerGroupConfig[]): void {
  if (groups.length > 128) throw new Error('最多配置 128 个服务器群组');
  const seen = new Set<string>();
  for (const g of groups) {
    if (!localID.test(g.id) || seen.has(g.id)) {
      throw new Error(`群组 ID "${g.id}" 格式无效或重复`);
    }
    seen.add(g.id);
    if (g.binding) {
      const b = g.binding;
      if (
        b.code_ttl_seconds < 30 || b.code_ttl_seconds > 3600 ||
        b.max_attempts < 1 || b.max_attempts > 100 ||
        b.attempt_window_seconds < 30 || b.attempt_window_seconds > 86400 ||
        b.max_players_per_identity < 1 || b.max_players_per_identity > 100
      ) {
        throw new Error(`群组 ${g.id} 的绑定参数超出允许范围`);
      }
    }
  }
}

const settings = useSettings(props.context, view, 'server_groups', {
  validate: validateGroups,
  onLoad: () => refreshRuntimeGroups(),
});

const draftGroups = computed(() =>
  (Array.isArray(settings.state.draft) ? settings.state.draft : []) as ServerGroupConfig[]
);

const combinedGroupIds = computed(() => {
  const set = new Set<string>();
  for (const g of draftGroups.value) set.add(g.id);
  for (const g of runtimeGroups.value) set.add(g.id);
  return Array.from(set);
});

const selectedDraft = computed<ServerGroupConfig | undefined>(() =>
  draftGroups.value.find(g => g.id === selectedGroupId.value)
);

const selectedRuntime = computed<ServerGroupDetail | undefined>(() =>
  runtimeGroups.value.find(g => g.id === selectedGroupId.value)
);

async function refreshRuntimeGroups() {
  const resp = await api.groups();
  runtimeGroups.value = resp.items || [];
  if (!selectedGroupId.value || !combinedGroupIds.value.includes(selectedGroupId.value)) {
    selectedGroupId.value = combinedGroupIds.value[0] || '';
  }
  await loadGroupData();
}

let groupDataVersion = 0;

async function loadGroupData() {
  const id = selectedGroupId.value;
  const version = ++groupDataVersion;
  if (!id) {
    bindings.value = [];
    blacklist.value = [];
    diagnostics.value = [];
    return;
  }
  const rt = runtimeGroups.value.some(g => g.id === id);
  if (!rt) {
    bindings.value = [];
    blacklist.value = [];
    diagnostics.value = [];
    return;
  }
  const [bRes, blRes, diagRes] = await Promise.all([
    bindApi.list(id, 0).catch(() => ({ items: [] as Binding[] })),
    api.listBlacklist(id, 0).catch(() => ({ items: [] as BlacklistEntry[] })),
    api.diagnoseCommands(id).catch(() => ({ items: [] as CommandDiagnostic[] })),
  ]);
  if (version !== groupDataVersion || selectedGroupId.value !== id) return;
  bindings.value = bRes.items || [];
  blacklist.value = blRes.items || [];
  diagnostics.value = diagRes.items || [];
  if (selectedRuntime.value?.commands.length && !simForm.command_name) {
    simForm.command_name = selectedRuntime.value.commands[0].name;
  }
}

function selectGroup(id: string) {
  selectedGroupId.value = id;
  simResult.value = null;
  simForm.command_name = '';
  void view.run(loadGroupData);
}

function ensureDraftEntry(id: string): ServerGroupConfig {
  const list = [...draftGroups.value];
  let idx = list.findIndex(g => g.id === id);
  if (idx < 0) {
    const rt = runtimeGroups.value.find(g => g.id === id);
    const created: ServerGroupConfig = {
      id,
      name: rt?.name || id,
      identity_mode: rt?.identity_mode || 'online',
      whitelist_enabled: rt?.whitelist_enabled ?? true,
      binding: rt?.binding ? { ...rt.binding } : defaultBindingPolicy(),
      notes: rt?.notes || '',
    };
    list.push(created);
    settings.state.draft = list;
    idx = list.length - 1;
  } else if (!list[idx].binding) {
    list[idx].binding = defaultBindingPolicy();
  }
  return list[idx];
}

function promoteGroupDraft(id: string) {
  ensureDraftEntry(id);
}

function openCreateGroup() {
  createError.value = '';
  createForm.id = '';
  createForm.name = '';
  createForm.identity_mode = 'online';
  createForm.whitelist_enabled = true;
  createForm.notes = '';
  createModalOpen.value = true;
}

async function confirmCreateGroup() {
  if (view.task.busy) return;
  createError.value = '';
  const id = createForm.id.trim();
  if (!localID.test(id)) {
    createError.value = '群组 ID 仅支持 1–64 位字母、数字、点、下划线或短横线';
    view.task.error = true;
    view.task.message = createError.value;
    return;
  }
  if (combinedGroupIds.value.includes(id)) {
    createError.value = `群组 ${id} 已存在`;
    view.task.error = true;
    view.task.message = createError.value;
    return;
  }
  const prevDraft = clone(settings.state.draft);
  const next: ServerGroupConfig = {
    id,
    name: createForm.name?.trim() || id,
    identity_mode: createForm.identity_mode || 'online',
    whitelist_enabled: createForm.whitelist_enabled ?? true,
    binding: defaultBindingPolicy(),
    notes: createForm.notes?.trim() || '',
  };
  settings.state.draft = [...draftGroups.value, next];
  let saved = false;
  const ok = await view.run(async () => {
    saved = await settings.save();
    if (!saved) return false;
    createModalOpen.value = false;
    selectedGroupId.value = id;
    try {
      await refreshRuntimeGroups();
    } catch (refreshErr) {
      const msg = refreshErr instanceof Error ? refreshErr.message : '未知错误';
      throw new Error(`已创建并保存群组 ${id}，但刷新运行状态失败：${msg}`);
    }
    view.notify(`已创建群组 ${id}，配置已立即生效，无需重启宿主。`);
    return true;
  });
  if (!saved && !ok) {
    settings.state.draft = prevDraft;
    if (view.task.error && view.task.message) {
      createError.value = view.task.message;
    }
  }
}

function requestDeleteDraftGroup(id: string) {
  if (view.task.busy) return;
  confirmDeleteGroupId.value = id;
}

async function deleteDraftGroup(id: string) {
  confirmDeleteGroupId.value = '';
  if (view.task.busy) return;
  const prevDraft = clone(settings.state.draft);
  const prevSelected = selectedGroupId.value;
  settings.state.draft = draftGroups.value.filter(g => g.id !== id);
  if (selectedGroupId.value === id) {
    selectedGroupId.value = combinedGroupIds.value.find(item => item !== id) || '';
  }
  let saved = false;
  const ok = await view.run(async () => {
    saved = await settings.save();
    if (!saved) return false;
    try {
      await refreshRuntimeGroups();
    } catch (refreshErr) {
      const msg = refreshErr instanceof Error ? refreshErr.message : '未知错误';
      throw new Error(`已移除群组 ${id}，但刷新运行状态失败：${msg}`);
    }
    view.notify(`已移除群组 ${id}，配置已立即生效，无需重启宿主。`);
    return true;
  });
  if (!saved && !ok) {
    settings.state.draft = prevDraft;
    selectedGroupId.value = prevSelected;
  }
}

function submitBlacklist() {
  const id = selectedGroupId.value;
  if (!id || !blForm.player_name.trim()) return;
  void view.run(async () => {
    await api.addBlacklist(id, {
      player_name: blForm.player_name.trim(),
      reason: blForm.reason.trim(),
      kick: blForm.kick,
    });
    blForm.player_name = '';
    blForm.reason = '';
    await loadGroupData();
    await refreshRuntimeGroups();
    view.notify('已加入该群组隔离黑名单。');
  });
}

function requestRemoveBlacklist(name: string) {
  if (!selectedGroupId.value) return;
  confirmRemoveBlacklistName.value = name;
}

function removeBlacklist(name: string) {
  confirmRemoveBlacklistName.value = '';
  const id = selectedGroupId.value;
  if (!id) return;
  void view.run(async () => {
    await api.removeBlacklist(id, name);
    await loadGroupData();
    await refreshRuntimeGroups();
    view.notify(`已从群组 ${id} 移除黑名单记录。`);
  });
}

function runSimulation() {
  const id = selectedGroupId.value;
  if (!id || !simForm.command_name) return;
  void view.run(async () => {
    simResult.value = await api.simulateCommand(id, {
      command_name: simForm.command_name,
      args: simForm.argsText.trim() ? simForm.argsText.trim().split(/\s+/) : [],
      player_name: simForm.player_name.trim() || undefined,
      route_id: simForm.route_id || undefined,
    });
  });
}

function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return '—';
  return bytes < 1024 * 1024 * 1024
    ? `${(bytes / (1024 * 1024)).toFixed(0)} MiB`
    : `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GiB`;
}
</script>

<template>
  <PageShell :task="view.task">
    <UiCard title="自定义服务器群组">
      <p class="muted">
        每个服务器群组拥有独立的白名单、黑名单、单账号绑定配额与快捷命令作用域；同一个群组下可包含多个 Minecraft 节点（跨服共享白名单），也可以单服独立成组以实现彻底隔离。
      </p>

      <div class="actions">
        <button v-if="combinedGroupIds.length" type="button" class="primary" @click="openCreateGroup">
          <AppIcon name="add" :size="16" />
          新建服务器群组
        </button>
        <button type="button" @click="context.navigate('nodes')">管理服务器节点 ↗</button>
        <button type="button" @click="context.navigate('routes')">配置群聊路由 ↗</button>
      </div>

      <SettingsToolbar
        v-if="settings.dirty()"
        section="server_groups"
        :revision="settings.state.revision"
        :dirty="settings.dirty()"
        :draft="settings.state.draft"
        :busy="view.task.busy"
        @save="view.run(async () => { const saved = await settings.save(); if (saved) await refreshRuntimeGroups(); })"
        @reload="view.run(() => settings.load(true))"
      />

      <div v-if="combinedGroupIds.length" class="entity-grid">
        <article
          v-for="id in combinedGroupIds"
          :key="id"
          :class="['entity-card', selectedGroupId === id && 'selected']"
        >
          <div class="telemetry-card-head">
            <div class="telemetry-card-title">
              <h3>{{ draftGroups.find(g => g.id === id)?.name || runtimeGroups.find(g => g.id === id)?.name || id }}</h3>
              <small>ID: <code>{{ id }}</code></small>
            </div>
            <UiBadge :tone="runtimeGroups.find(g => g.id === id)?.whitelist_enabled ?? true ? 'success' : 'warning'">
              {{ (runtimeGroups.find(g => g.id === id)?.whitelist_enabled ?? true) ? '白名单开启' : '白名单关闭' }}
            </UiBadge>
          </div>
          <p class="muted">
            节点 {{ runtimeGroups.find(g => g.id === id)?.nodes.length ?? 0 }} ·
            路由 {{ runtimeGroups.find(g => g.id === id)?.routes.length ?? 0 }} ·
            命令 {{ runtimeGroups.find(g => g.id === id)?.commands.length ?? 0 }} ·
            黑名单 {{ runtimeGroups.find(g => g.id === id)?.blacklist_count ?? 0 }}
          </p>
          <div class="actions">
            <button type="button" :class="selectedGroupId === id && 'primary'" @click="selectGroup(id)">
              {{ selectedGroupId === id ? '当前选中' : '进入配置与管理' }}
            </button>
            <button
              v-if="draftGroups.some(g => g.id === id)"
              type="button"
              class="danger"
              @click="requestDeleteDraftGroup(id)"
            >
              移除
            </button>
          </div>
        </article>
      </div>

      <UiEmpty
        v-else
        title="还没有服务器群组"
        text="创建一个服务器群组（例如 survival 或 mini-games），然后将 Minecraft 节点加入对应群组。"
      >
        <template #action>
          <button type="button" class="primary" @click="openCreateGroup">新建服务器群组</button>
        </template>
      </UiEmpty>
    </UiCard>

    <UiCard v-if="selectedGroupId" :title="`群组工作区 · ${selectedDraft?.name || selectedRuntime?.name || selectedGroupId}`">
      <div class="group-tabs" role="tablist">
        <button type="button" :class="['group-tab', activeTab === 'policy' && 'active']" @click="activeTab = 'policy'">
          策略与绑定规则
        </button>
        <button type="button" :class="['group-tab', activeTab === 'access' && 'active']" @click="activeTab = 'access'">
          白名单与黑名单 ({{ blacklist.length }})
        </button>
        <button type="button" :class="['group-tab', activeTab === 'nodes' && 'active']" @click="activeTab = 'nodes'">
          组内服务器与路由
        </button>
        <button type="button" :class="['group-tab', activeTab === 'commands' && 'active']" @click="activeTab = 'commands'">
          专属命令与诊断 ({{ selectedRuntime?.commands.length ?? 0 }})
        </button>
      </div>

      <template v-if="activeTab === 'policy'">
        <UiBanner
          v-if="!selectedDraft"
          tone="info"
          title="此群组目前由节点隐式推断并继承全局规则"
          description="点击下方按钮将该群组升格为显式配置的 server_groups 实体，即可为它单独定制白名单、绑定上限与名称；保存后立即生效，无需重启宿主。"
        >
          <template #action>
            <button type="button" class="primary" @click="promoteGroupDraft(selectedGroupId)">开启该群组独立策略</button>
          </template>
        </UiBanner>

        <template v-if="selectedDraft">
          <div class="form-grid">
            <UiField
              label="群组显示名称"
              :model-value="selectedDraft.name"
              placeholder="例如 生存主服集群"
              @update:model-value="v => (selectedDraft!.name = String(v))"
            />
            <UiSelect
              label="玩家身份模式"
              :model-value="selectedDraft.identity_mode"
              :items="[
                { value: 'online', label: 'online · 正版 UUID' },
                { value: 'forwarded', label: 'forwarded · 代理转发 UUID' },
                { value: 'offline', label: 'offline · 离线玩家名' },
              ]"
              @update:model-value="v => (selectedDraft!.identity_mode = v as ServerGroupConfig['identity_mode'])"
            />
          </div>
          <UiField
            label="备注说明"
            :model-value="selectedDraft.notes"
            placeholder="例如：大厅与生存一区共享白名单"
            @update:model-value="v => (selectedDraft!.notes = String(v))"
          />

          <UiSwitchRow
            title="开启群组白名单准入"
            subtitle="关闭后，未在白名单的玩家也可进入本群组（黑名单依然会拦截）。"
            :model-value="selectedDraft.whitelist_enabled ?? true"
            @update:model-value="v => (selectedDraft!.whitelist_enabled = v)"
          />

          <template v-if="selectedDraft.binding">
            <UiSwitchRow
              title="启用社交账号验证绑定"
              subtitle="开启登录网关门禁时，未绑定玩家将收到 8 位验证码进行群聊自助绑定。"
              :model-value="selectedDraft.binding.enabled"
              @update:model-value="v => (selectedDraft!.binding!.enabled = v)"
            />
            <div class="form-grid">
              <UiField
                label="单社交账号最多绑定玩家数"
                :model-value="selectedDraft.binding.max_players_per_identity"
                type="number"
                :min="1"
                :max="100"
                @update:model-value="v => (selectedDraft!.binding!.max_players_per_identity = Number(v))"
              />
              <UiField
                label="验证码有效期（秒）"
                :model-value="selectedDraft.binding.code_ttl_seconds"
                type="number"
                :min="30"
                :max="3600"
                @update:model-value="v => (selectedDraft!.binding!.code_ttl_seconds = Number(v))"
              />
              <UiField
                label="最大验证尝试次数"
                :model-value="selectedDraft.binding.max_attempts"
                type="number"
                :min="1"
                :max="100"
                @update:model-value="v => (selectedDraft!.binding!.max_attempts = Number(v))"
              />
              <UiField
                label="限流窗口（秒）"
                :model-value="selectedDraft.binding.attempt_window_seconds"
                type="number"
                :min="30"
                :max="86400"
                @update:model-value="v => (selectedDraft!.binding!.attempt_window_seconds = Number(v))"
              />
            </div>
            <UiSwitchRow
              title="解绑后自动踢出在线玩家"
              subtitle="需要对应节点勾选 player.kick 权限。"
              :model-value="selectedDraft.binding.kick_on_unbind"
              @update:model-value="v => (selectedDraft!.binding!.kick_on_unbind = v)"
            />
          </template>
          <button v-else type="button" @click="promoteGroupDraft(selectedGroupId)">初始化该群组独立绑定参数</button>
        </template>
      </template>

      <template v-else-if="activeTab === 'access'">
        <div class="form-section">
          <h3>群组隔离黑名单（仅作用于 {{ selectedGroupId }}）</h3>
          <div class="form-grid">
            <UiField
              label="玩家名 *"
              :model-value="blForm.player_name"
              placeholder="输入要拉黑的玩家名"
              @update:model-value="v => (blForm.player_name = String(v))"
            />
            <UiField
              label="封禁原因"
              :model-value="blForm.reason"
              placeholder="可选，如：恶意破坏 / 作弊"
              @update:model-value="v => (blForm.reason = String(v))"
            />
          </div>
          <div class="actions">
            <UiCheckbox label="若玩家在线则尝试立即踢出" :model-value="blForm.kick" @update:model-value="v => (blForm.kick = v)" />
            <button type="button" class="danger" :disabled="!blForm.player_name.trim()" @click="submitBlacklist">
              加入群组黑名单
            </button>
          </div>

          <UiTable :headers="['玩家名', '原因', '添加时间', '操作']" :has-rows="blacklist.length > 0" no-data="此群组黑名单为空。">
            <tr v-for="entry in blacklist" :key="entry.player_name">
              <td><strong>{{ entry.player_name }}</strong></td>
              <td>{{ entry.reason || '—' }}</td>
              <td>{{ date(entry.created_at) }}</td>
              <td>
                <button type="button" class="danger" @click="requestRemoveBlacklist(entry.player_name)">解封移除</button>
              </td>
            </tr>
          </UiTable>
        </div>

        <div class="form-section">
          <div class="dashboard-card-heading">
            <h3>群组绑定与白名单（最近 100 条）</h3>
            <button type="button" class="text-link" @click="context.state.network = selectedGroupId; context.navigate('bindings')">
              打开完整绑定页 ↗
            </button>
          </div>
          <UiTable :headers="['玩家名', '模式', '关联社交身份', '更新时间']" :has-rows="bindings.length > 0" no-data="暂无绑定记录。">
            <tr v-for="item in bindings" :key="item.player.name">
              <td>{{ item.player.name }}</td>
              <td>{{ item.player.identity_mode }}</td>
              <td>{{ item.owner ? `${item.owner.platform}:${item.owner.id}` : '纯白名单' }}</td>
              <td>{{ date(item.updated_at) }}</td>
            </tr>
          </UiTable>
        </div>
      </template>

      <template v-else-if="activeTab === 'nodes'">
        <h3>组内服务器连接</h3>
        <UiTable
          :headers="['节点 ID', 'ServerID', '状态', '版本 / 兼容性', '玩家', '内存', 'CPU / TPS']"
          :has-rows="(selectedRuntime?.nodes.length ?? 0) > 0"
          no-data="该群组下尚无节点。请前往“服务器管理”添加节点并将网络 ID 设为此群组 ID。"
        >
          <tr v-for="n in selectedRuntime?.nodes || []" :key="n.id">
            <td><strong>{{ n.id }}</strong></td>
            <td>{{ n.server_id }}</td>
            <td>
              <UiStatusBadge :value="n.connected ? 'connected' : 'offline'" />
            </td>
            <td>
              <div class="group-node-version">
                <UiBadge v-if="n.compatibility" :tone="compatTone(n.compatibility.status)">
                  {{ compatLabel(n.compatibility.status) }}
                </UiBadge>
                <small class="muted">{{ nodeVersionSummary(n) }}</small>
              </div>
            </td>
            <td>{{ n.telemetry ? `${n.telemetry.online_players} / ${n.telemetry.max_players}` : '—' }}</td>
            <td>{{ n.telemetry?.used_memory_bytes ? formatBytes(n.telemetry.used_memory_bytes) : '—' }}</td>
            <td>
              {{ n.telemetry?.cpu_percent !== undefined ? `${n.telemetry.cpu_percent.toFixed(1)}%` : '—' }}
              /
              {{ n.telemetry?.tps !== undefined && n.telemetry?.tps !== null ? n.telemetry.tps.toFixed(1) : '—' }}
            </td>
          </tr>
        </UiTable>

        <div class="form-section">
          <h3>接入此群组的消息路由</h3>
          <UiTable
            :headers="['路由 ID', '连接', '会话', '命令前缀', '目标节点']"
            :has-rows="(selectedRuntime?.routes.length ?? 0) > 0"
            no-data="还没有连接到此群组的群聊路由。"
          >
            <tr v-for="r in selectedRuntime?.routes || []" :key="r.id">
              <td>{{ r.id }}</td>
              <td>{{ r.connection_id }}</td>
              <td>{{ r.conversation.kind }} · {{ r.conversation.id }}</td>
              <td><code>{{ r.command_prefix || '/ (默认)' }}</code></td>
              <td>{{ (r.node_ids || []).join(', ') }}</td>
            </tr>
          </UiTable>
        </div>
      </template>

      <template v-else-if="activeTab === 'commands'">
        <div class="dashboard-card-heading">
          <h3>群组命令诊断</h3>
          <button type="button" @click="view.run(loadGroupData)">重新诊断</button>
        </div>
        <UiTable
          :headers="['命令', '节点', '状态', '诊断提示']"
          :has-rows="diagnostics.length > 0"
          no-data="该群组暂未配置自定义命令。"
        >
          <tr v-for="d in diagnostics" :key="`${d.node_id}:${d.name}`">
            <td>/{{ d.name }}</td>
            <td>{{ d.node_id }}</td>
            <td><UiBadge :tone="d.ready ? 'success' : 'warning'">{{ d.ready ? '就绪' : '存在告警' }}</UiBadge></td>
            <td>{{ d.issues.length ? d.issues.join('；') : '一切正常' }}</td>
          </tr>
        </UiTable>

        <div class="form-section">
          <h3>命令试运行（不消耗冷却、不实际写入）</h3>
          <div class="form-grid">
            <UiSelect
              label="选择群组命令"
              :model-value="simForm.command_name"
              :items="(selectedRuntime?.commands || []).map(c => ({ value: c.name, label: `/${c.name} (${c.node_id})` }))"
              @update:model-value="v => (simForm.command_name = v)"
            />
            <UiSelect
              label="模拟触发路由（可选）"
              :model-value="simForm.route_id"
              :items="(selectedRuntime?.routes || []).map(r => ({ value: r.id, label: `${r.id} (${r.command_prefix || '默认 /'})` }))"
              placeholder="不限路由"
              @update:model-value="v => (simForm.route_id = v)"
            />
            <UiField
              label="模拟参数（空格分隔）"
              :model-value="simForm.argsText"
              placeholder="例如 Steve 64"
              @update:model-value="v => (simForm.argsText = String(v))"
            />
            <UiField
              label="模拟绑定玩家名（{player}）"
              :model-value="simForm.player_name"
              placeholder="用于开启绑定要求时的模板替换"
              @update:model-value="v => (simForm.player_name = String(v))"
            />
          </div>
          <div class="actions">
            <button type="button" class="primary" :disabled="!simForm.command_name" @click="runSimulation">
              运行模拟验证
            </button>
          </div>
          <UiPre v-if="simResult" :value="simResult" />
        </div>
      </template>
    </UiCard>

    <UiModal
      v-if="createModalOpen"
      title="新建服务器群组"
      subtitle="创建后立即生效，无需重启宿主；可挂载多台服务器连接并隔离白名单与规则。"
      size="sm"
      :busy="view.task.busy"
      :error="createError"
      @close="createModalOpen = false"
    >
      <div class="form-grid">
        <UiField
          label="群组 ID *"
          :model-value="createForm.id"
          placeholder="survival-cluster"
          hint="1–64 位字母、数字、点、下划线或短横线；对应节点的 network_id。"
          @update:model-value="v => (createForm.id = String(v))"
        />
        <UiField
          label="群组显示名称"
          :model-value="createForm.name"
          placeholder="生存主服集群"
          @update:model-value="v => (createForm.name = String(v))"
        />
        <UiSelect
          label="玩家身份模式"
          :model-value="createForm.identity_mode"
          :items="[
            { value: 'online', label: 'online · 正版 UUID' },
            { value: 'forwarded', label: 'forwarded · 代理转发 UUID' },
            { value: 'offline', label: 'offline · 离线玩家名' },
          ]"
          @update:model-value="v => (createForm.identity_mode = v as ServerGroupConfig['identity_mode'])"
        />
      </div>
      <UiField
        label="备注说明"
        :model-value="createForm.notes"
        placeholder="可选备注"
        @update:model-value="v => (createForm.notes = String(v))"
      />
      <UiCheckbox
        label="开启此群组白名单准入"
        :model-value="createForm.whitelist_enabled ?? true"
        @update:model-value="v => (createForm.whitelist_enabled = v)"
      />
      <template #footer>
        <button type="button" :disabled="view.task.busy" @click="createModalOpen = false">取消</button>
        <button type="button" class="primary" :disabled="!createForm.id.trim() || view.task.busy" @click="confirmCreateGroup">
          创建并立即生效
        </button>
      </template>
    </UiModal>

    <UiConfirmModal
      v-if="confirmDeleteGroupId"
      title="移除服务器群组"
      :message="`确认永久移除服务器群组「${confirmDeleteGroupId}」？移除后将立即保存生效（若仍有节点引用该群组，需先调整节点）。`"
      confirm-label="永久移除"
      cancel-label="保留"
      :danger="true"
      :busy="view.task.busy"
      @confirm="deleteDraftGroup(confirmDeleteGroupId)"
      @cancel="confirmDeleteGroupId = ''"
    />

    <UiConfirmModal
      v-if="confirmRemoveBlacklistName"
      title="解封黑名单玩家"
      :message="`确认将玩家「${confirmRemoveBlacklistName}」从服务器群组「${selectedGroupId}」的黑名单中移除？`"
      confirm-label="解封移除"
      cancel-label="取消"
      :danger="true"
      :busy="view.task.busy"
      @confirm="removeBlacklist(confirmRemoveBlacklistName)"
      @cancel="confirmRemoveBlacklistName = ''"
    />
  </PageShell>
</template>

<style scoped>
.group-node-version { display: flex; flex-direction: column; align-items: flex-start; gap: 4px; }
</style>
