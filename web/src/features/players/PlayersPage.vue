<script setup lang="ts">
import { computed, reactive } from 'vue';
import NetworkPicker from '@/components/NetworkPicker.vue';
import PageShell from '@/components/PageShell.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCard from '@/components/UiCard.vue';
import UiCheckbox from '@/components/UiCheckbox.vue';
import UiEmpty from '@/components/UiEmpty.vue';
import UiField from '@/components/UiField.vue';
import UiModal from '@/components/UiModal.vue';
import UiPager from '@/components/UiPager.vue';
import UiPre from '@/components/UiPre.vue';
import UiSecretField from '@/components/UiSecretField.vue';
import UiSelect from '@/components/UiSelect.vue';
import UiStatusBadge from '@/components/UiStatusBadge.vue';
import UiSwitchRow from '@/components/UiSwitchRow.vue';
import UiTable from '@/components/UiTable.vue';
import { usePage } from '@/composables/usePage';
import { date, downloadJSON, duration } from '@/utils/format';
import {
  playersAPI,
  type InventoryItemEntry,
  type InventoryPayload,
  type NetworkNodeRef,
  type PlayerInventorySnapshot,
  type PlayerProfile,
} from './api';
import type {
  AppContext,
  PasswordResetOutcome,
  PasswordResetRecord,
  PlayerEmailBinding,
} from '@/types/api';

const props = defineProps<{
  context: AppContext;
}>();

interface InventoryModalState {
  busy: boolean;
  error: string;
  name: string;
  server: string;
  inventory: PlayerInventorySnapshot | null;
}

interface ResetModalState {
  busy: boolean;
  error: string;
  playerName: string;
  nodeId: string;
  deliveryMode: string;
  newPassword: string;
  requireForceChange: boolean;
  reason: string;
  outcome: PasswordResetOutcome | null;
  copied: boolean;
}

interface EmailModalState {
  busy: boolean;
  error: string;
  playerName: string;
  email: string;
}

interface InventorySlotCard {
  zone: string;
  slot: number | string;
  id: string;
  count: number;
}

const s = reactive<{
  players: PlayerProfile[];
  emails: PlayerEmailBinding[];
  resetRecords: PasswordResetRecord[];
  offset: number;
  onlineOnly: boolean;
  filter: string;
  modal: InventoryModalState | null;
  resetModal: ResetModalState | null;
  emailModal: EmailModalState | null;
}>({
  players: [],
  emails: [],
  resetRecords: [],
  offset: 0,
  onlineOnly: true,
  filter: '',
  modal: null,
  resetModal: null,
  emailModal: null,
});

const view = usePage(props.context, { load });
const api = playersAPI(view.signal);

const currentNodes = computed<NetworkNodeRef[]>(() => {
  const net = view.network() as unknown as { nodes?: unknown } | undefined;
  return Array.isArray(net?.nodes) ? (net.nodes as NetworkNodeRef[]) : [];
});

const servers = computed<string[]>(() => [
  ...new Set(currentNodes.value.map(node => node.server_id)),
]);

const emailByPlayer = computed<Record<string, string>>(() => {
  const map: Record<string, string> = {};
  for (const item of s.emails) {
    map[item.player_name] = item.email;
  }
  return map;
});

const visible = computed<PlayerProfile[]>(() => {
  const query = s.filter.trim().toLowerCase();
  return s.players.filter(player =>
    (
      player.player.name +
      ' ' +
      (player.player.uuid || '') +
      ' ' +
      (player.node_id || '') +
      ' ' +
      (emailByPlayer.value[player.player.name] || '')
    )
      .toLowerCase()
      .includes(query)
  );
});

const inventorySlots = computed<InventorySlotCard[]>(() => {
  const data = s.modal?.inventory?.data;
  if (!data) return [];
  const slots: InventorySlotCard[] = [];
  const collect = (list: unknown, zone: string) => {
    if (!Array.isArray(list)) return;
    for (const raw of list) {
      if (!raw || typeof raw !== 'object') continue;
      const item = raw as InventoryItemEntry;
      slots.push({
        zone,
        slot: item.slot ?? '',
        id: item.display_name || item.name || item.id || item.material || '未知物品',
        count: item.count ?? item.amount ?? 1,
      });
    }
  };
  if (Array.isArray(data)) {
    collect(data, '物品');
  } else if (typeof data === 'object') {
    const obj = data as InventoryPayload;
    collect(obj.armor, '护甲');
    collect(obj.offhand, '副手');
    collect(obj.items, '背包');
    collect(obj.contents, '背包');
    collect(obj.ender_chest, '末影箱');
  }
  return slots;
});

async function loadPasswordData(network: string) {
  const [emailsRes, resetsRes] = await Promise.all([
    api.listRecoveryEmails(network).catch(() => ({ items: [] })),
    api.listPasswordResets(network, 25, 0).catch(() => ({ items: [] })),
  ]);
  s.emails = emailsRes.items || [];
  s.resetRecords = resetsRes.items || [];
}

async function load() {
  s.players = [];
  s.emails = [];
  s.resetRecords = [];
  const net = props.context.state.network;
  if (net) {
    const [playersRes] = await Promise.all([
      api.list(net, s.onlineOnly, s.offset),
      loadPasswordData(net),
    ]);
    s.players = playersRes.items || [];
  }
}

function serverIdFor(nodeId?: string): string {
  if (!nodeId) return '';
  return currentNodes.value.find(item => item.id === nodeId)?.server_id || '';
}

function onNetworkChange() {
  s.offset = 0;
  view.run(load);
}

function onOnlineOnlyChange(value: boolean) {
  s.onlineOnly = value;
  s.offset = 0;
  view.run(load);
}

function onPageChange(nextOffset: number) {
  view.run(async () => {
    s.offset = nextOffset;
    await load();
  });
}

async function fetchInventory(dlg: InventoryModalState) {
  if (!props.context.state.network || !dlg.name || !dlg.server) {
    dlg.error = '请选择服务器并填写玩家名';
    return;
  }
  dlg.busy = true;
  dlg.error = '';
  try {
    dlg.inventory = await api.inventory(props.context.state.network, dlg.server, dlg.name);
    view.notify('已读取保存的背包快照。');
  } catch (error) {
    dlg.inventory = null;
    dlg.error = error instanceof Error ? error.message : '读取背包快照失败';
  } finally {
    if (s.modal === dlg) dlg.busy = false;
  }
}

async function openInventoryModal(playerName = '', serverId = '') {
  const serverList = servers.value;
  const initialServer =
    serverId && serverList.includes(serverId)
      ? serverId
      : serverList.length === 1
        ? serverList[0]
        : serverList[0] || '';
  s.modal = {
    busy: false,
    error: '',
    name: playerName,
    server: initialServer,
    inventory: null,
  };
  const dlg = s.modal;
  if (playerName && initialServer) {
    await fetchInventory(dlg);
  }
}

function closeModal() {
  if (s.modal && !s.modal.busy) {
    s.modal = null;
  }
}

function onModalNameChange(value: string | number) {
  if (!s.modal) return;
  s.modal.name = String(value);
  s.modal.inventory = null;
}

function onModalServerChange(value: string) {
  if (!s.modal) return;
  s.modal.server = value;
  s.modal.inventory = null;
}

function openResetModal(playerName = '', nodeId = '') {
  s.resetModal = {
    busy: false,
    error: '',
    playerName,
    nodeId,
    deliveryMode: 'admin',
    newPassword: '',
    requireForceChange: true,
    reason: '管理员在 WebUI 操作重置',
    outcome: null,
    copied: false,
  };
}

function closeResetModal() {
  if (s.resetModal && !s.resetModal.busy) {
    s.resetModal = null;
  }
}

async function submitPasswordReset() {
  const dlg = s.resetModal;
  const net = props.context.state.network;
  if (!dlg || !net || dlg.busy) return;
  if (!dlg.playerName.trim()) {
    dlg.error = '请填写玩家名';
    return;
  }
  dlg.busy = true;
  dlg.error = '';
  dlg.copied = false;
  try {
    dlg.outcome = await api.triggerPasswordReset({
      network_id: net,
      node_id: dlg.nodeId || undefined,
      player_name: dlg.playerName.trim(),
      new_password: dlg.newPassword.trim() || undefined,
      delivery_mode: dlg.deliveryMode || 'admin',
      require_force_change: dlg.requireForceChange,
      reason: dlg.reason.trim() || undefined,
    });
    dlg.newPassword = '';
    await loadPasswordData(net);
    view.notify(`已为玩家 ${dlg.outcome.player_name} 完成密码重置。`);
  } catch (error) {
    dlg.error = error instanceof Error ? error.message : '密码重置失败';
  } finally {
    if (s.resetModal === dlg) dlg.busy = false;
  }
}

async function copyGeneratedPassword() {
  const pwd = s.resetModal?.outcome?.generated_password;
  if (!pwd || !s.resetModal) return;
  try {
    await navigator.clipboard?.writeText(pwd);
    s.resetModal.copied = true;
  } catch {
    s.resetModal.copied = false;
  }
}

function openEmailModal(playerName = '') {
  s.emailModal = {
    busy: false,
    error: '',
    playerName,
    email: playerName ? emailByPlayer.value[playerName] || '' : '',
  };
}

function closeEmailModal() {
  if (s.emailModal && !s.emailModal.busy) {
    s.emailModal = null;
  }
}

async function submitRecoveryEmail() {
  const dlg = s.emailModal;
  const net = props.context.state.network;
  if (!dlg || !net || dlg.busy) return;
  if (!dlg.playerName.trim() || !dlg.email.trim()) {
    dlg.error = '请填写玩家名和有效的找回邮箱地址';
    return;
  }
  dlg.busy = true;
  dlg.error = '';
  try {
    await api.setRecoveryEmail({
      network_id: net,
      player_name: dlg.playerName.trim(),
      email: dlg.email.trim(),
    });
    await loadPasswordData(net);
    view.notify(`已为 ${dlg.playerName.trim()} 绑定找回邮箱 ${dlg.email.trim()}`);
    s.emailModal = null;
  } catch (error) {
    dlg.error = error instanceof Error ? error.message : '绑定找回邮箱失败';
  } finally {
    if (s.emailModal === dlg) dlg.busy = false;
  }
}

function deliveryModeLabel(mode: string): string {
  const labels: Record<string, string> = {
    auto: '自动',
    private_message: '机器人私聊',
    email: 'SMTP 邮件',
    both: '私聊 + 邮件',
    reply: '会话回复',
    admin: '管理员回显',
  };
  return labels[mode] || mode || '—';
}
</script>

<template>
  <PageShell :task="view.task">
    <UiCard title="玩家与背包">
      <div class="panel-toolbar">
        <div class="actions">
          <NetworkPicker :context="context" @change="onNetworkChange" />
          <UiField
            label="筛选当前页"
            v-model="s.filter"
            type="search"
            placeholder="玩家名、节点或邮箱"
          />
          <UiCheckbox
            label="只看在线玩家"
            :model-value="s.onlineOnly"
            @update:model-value="onOnlineOnlyChange"
          />
        </div>
        <div class="actions">
          <button
            type="button"
            :disabled="view.task.busy || !context.state.network"
            @click="view.run(() => openInventoryModal('', ''))"
          >
            查询背包快照
          </button>
          <button
            type="button"
            :disabled="view.task.busy || !context.state.network"
            @click="openEmailModal('')"
          >
            绑定找回邮箱
          </button>
          <button
            type="button"
            :disabled="view.task.busy || !context.state.network"
            @click="openResetModal('', '')"
          >
            重置玩家密码
          </button>
          <button
            type="button"
            class="primary"
            :disabled="view.task.busy"
            @click="view.run(() => context.navigate('bindings'))"
          >
            前往添加白名单 / 绑定
          </button>
        </div>
      </div>

      <UiEmpty
        v-if="!context.state.network"
        title="还没有游戏网络"
        text="请先添加服务器群组或节点并保存，随后可在这里查看上报的玩家。"
      />

      <UiTable
        :headers="['玩家', '状态', '找回邮箱', '累计在线', '最后记录', '节点', '操作']"
        :has-rows="visible.length > 0"
        :no-data="s.filter ? '当前页没有符合筛选条件的玩家' : '尚未收到玩家记录'"
      >
        <tr v-for="player in visible" :key="player.player.name + ':' + (player.node_id || '')">
          <td>
            <strong :title="player.player.uuid ? 'UUID: ' + player.player.uuid : undefined">
              {{ player.player.name }}
            </strong>
          </td>
          <td>
            <UiStatusBadge :value="player.online ? 'online' : 'offline'" />
          </td>
          <td>
            <UiBadge v-if="emailByPlayer[player.player.name]" tone="accent">
              {{ emailByPlayer[player.player.name] }}
            </UiBadge>
            <span v-else class="muted">未绑定</span>
          </td>
          <td>{{ duration(player.total_seconds || 0) }}</td>
          <td>{{ date(player.last_seen_at) }}</td>
          <td>{{ player.node_id || '—' }}</td>
          <td>
            <div class="actions">
              <button
                type="button"
                @click="view.run(() => openInventoryModal(player.player.name, serverIdFor(player.node_id)))"
              >
                查看背包
              </button>
              <button
                type="button"
                @click="openResetModal(player.player.name, player.node_id)"
              >
                重置密码
              </button>
              <button
                type="button"
                @click="openEmailModal(player.player.name)"
              >
                找回邮箱
              </button>
            </div>
          </td>
        </tr>
      </UiTable>

      <UiPager
        :offset="s.offset"
        :length="s.players.length"
        :disabled="view.task.busy"
        @change="onPageChange"
      />

      <p class="muted">每页最多 100 条。在线状态由游戏节点上报，累计在线时长来自 Core 保存的记录。</p>

      <button
        type="button"
        :disabled="view.task.busy || !s.players.length"
        @click="view.run(() => downloadJSON('players.json', { network_id: context.state.network, items: visible }))"
      >
        导出当前页
      </button>
    </UiCard>

    <UiCard
      title="最近密码重置审计记录"
      subtitle="展示当前网络的密码重置与改密审计流水（不记录任何明文密码）；需先在“配置与凭据”开启密码重置功能。"
    >
      <div class="actions">
        <button
          type="button"
          :disabled="view.task.busy || !context.state.network"
          @click="view.run(() => loadPasswordData(context.state.network))"
        >
          刷新审计记录
        </button>
        <UiBadge>已绑定邮箱：{{ s.emails.length }} 位玩家</UiBadge>
      </div>

      <UiTable
        :headers="['时间', '玩家', '节点', '投递方式', '状态', '强制改密', '结果说明']"
        :has-rows="s.resetRecords.length > 0"
        no-data="暂无密码重置审计记录"
      >
        <tr v-for="rec in s.resetRecords" :key="rec.id">
          <td>{{ date(rec.created_at) }}</td>
          <td><strong>{{ rec.player_name }}</strong></td>
          <td>{{ rec.node_id || '—' }}</td>
          <td>{{ deliveryModeLabel(rec.delivery_mode) }}</td>
          <td>
            <UiStatusBadge :value="rec.status === 'success' ? 'succeeded' : 'failed'" />
          </td>
          <td>{{ rec.require_force_change ? '是' : '否' }}</td>
          <td>
            <span>{{ rec.message || rec.error_code || '—' }}</span>
          </td>
        </tr>
      </UiTable>

      <details v-if="s.emails.length > 0">
        <summary>查看已绑定找回邮箱列表（{{ s.emails.length }} 条）</summary>
        <UiTable
          :headers="['玩家', '找回邮箱', '更新时间', '操作']"
          :has-rows="s.emails.length > 0"
          no-data="暂无找回邮箱记录"
        >
          <tr v-for="item in s.emails" :key="item.player_name">
            <td><strong>{{ item.player_name }}</strong></td>
            <td><code>{{ item.email }}</code></td>
            <td>{{ date(item.updated_at) }}</td>
            <td>
              <button type="button" @click="openEmailModal(item.player_name)">修改</button>
            </td>
          </tr>
        </UiTable>
      </details>
    </UiCard>

    <UiModal
      v-if="s.modal"
      :title="s.modal.name ? `背包快照 · ${s.modal.name}` : '查询玩家背包快照'"
      subtitle="读取服务器已保存的有效快照；实时采集请前往“远程动作”。"
      size="lg"
      :busy="s.modal.busy"
      :error="s.modal.error"
      @close="closeModal"
    >
      <div class="form-grid">
        <UiField
          label="玩家名 *"
          :model-value="s.modal.name"
          placeholder="输入准确的玩家名称"
          @update:model-value="onModalNameChange"
        />
        <UiSelect
          label="服务器 *"
          :model-value="s.modal.server"
          :items="servers.map(id => ({ id }))"
          @update:model-value="onModalServerChange"
        />
      </div>

      <div v-if="s.modal.inventory">
        <p class="muted">
          玩家：{{ s.modal.inventory.player.name }} · 采集时间：{{ date(s.modal.inventory.captured_at) }}
        </p>
        <p v-if="!inventorySlots.length" class="muted">已保存的背包快照中没有物品。</p>
        <div v-else class="slot-grid">
          <div v-for="(item, idx) in inventorySlots" :key="idx" class="slot-card">
            <div class="slot-card-top">
              <UiBadge>{{ item.slot !== '' ? `${item.zone} #${item.slot}` : item.zone }}</UiBadge>
              <strong>× {{ item.count }}</strong>
            </div>
            <strong>{{ String(item.id) }}</strong>
          </div>
        </div>
        <details>
          <summary>查看原始快照 JSON</summary>
          <UiPre :value="s.modal.inventory.data" />
        </details>
      </div>
      <UiEmpty
        v-else
        title="暂无快照展示"
        text="选择服务器并点击下方“读取快照”。"
      />

      <template #footer>
        <button
          v-if="s.modal.inventory"
          type="button"
          @click="downloadJSON('inventory.json', s.modal.inventory)"
        >
          导出快照
        </button>
        <button type="button" :disabled="s.modal.busy" @click="closeModal">关闭</button>
        <button
          type="button"
          class="primary"
          :disabled="s.modal.busy || !s.modal.name || !s.modal.server"
          @click="fetchInventory(s.modal)"
        >
          {{ s.modal.busy ? '读取中…' : '读取快照' }}
        </button>
      </template>
    </UiModal>

    <UiModal
      v-if="s.resetModal"
      :title="s.resetModal.playerName ? `重置玩家密码 · ${s.resetModal.playerName}` : '重置玩家游戏密码'"
      subtitle="通过 MC Bridge 或命令模板修改游戏内认证密码，并按指定方式下发临时密码。"
      size="sm"
      :busy="s.resetModal.busy"
      :error="s.resetModal.error"
      @close="closeResetModal"
    >
      <form id="player-password-reset-form" @submit.prevent="submitPasswordReset">
        <UiField
          label="玩家名 *"
          v-model="s.resetModal.playerName"
          placeholder="输入准确的玩家用户名"
          :required="true"
          :autofocus="!s.resetModal.playerName"
        />
        <div class="form-grid">
          <UiSelect
            label="目标节点"
            :model-value="s.resetModal.nodeId"
            placeholder="自动选择在线支持节点"
            :items="currentNodes.map(node => ({ value: node.id, label: `${node.id} (${node.server_id})` }))"
            @update:model-value="v => { if (s.resetModal) s.resetModal.nodeId = v; }"
          />
          <UiSelect
            label="密码投递方式"
            :model-value="s.resetModal.deliveryMode"
            :items="[
              { value: 'admin', label: '管理员控制台回显 · admin' },
              { value: 'auto', label: '自动（私聊 / 找回邮箱）· auto' },
              { value: 'email', label: '仅发送找回邮箱 · email' },
              { value: 'private_message', label: '仅机器人私聊 · private_message' },
              { value: 'both', label: '私聊 + 邮箱双发 · both' },
            ]"
            @update:model-value="v => { if (s.resetModal) s.resetModal.deliveryMode = v; }"
          />
        </div>
        <UiSecretField
          label="自定义新密码（可选）"
          v-model="s.resetModal.newPassword"
          placeholder="留空由系统自动生成安全随机临时密码"
          hint="若填写须为 6–64 位，不能包含空格、引号、分号或反斜杠。"
        />
        <UiField
          label="操作备注（可选）"
          v-model="s.resetModal.reason"
          placeholder="管理员在 WebUI 操作重置"
        />
        <UiSwitchRow
          title="要求玩家下次登录强制修改密码"
          subtitle="在支持的认证插件（如 AuthMe 等）中生效。"
          :model-value="s.resetModal.requireForceChange"
          @update:model-value="v => { if (s.resetModal) s.resetModal.requireForceChange = v; }"
        />
      </form>

      <div v-if="s.resetModal.outcome" class="notice password-outcome-box" role="status">
        <strong>密码重置已完成</strong>
        <p>
          执行节点：<code>{{ s.resetModal.outcome.node_id }}</code> ·
          模式：<code>{{ s.resetModal.outcome.execution_mode }}</code>
          <span v-if="s.resetModal.outcome.plugin"> · 插件：<code>{{ s.resetModal.outcome.plugin }}</code></span>
        </p>
        <p>
          投递渠道：{{ (s.resetModal.outcome.delivered_via || []).join('、') || s.resetModal.outcome.delivery_mode }}
        </p>
        <p v-if="s.resetModal.outcome.require_force_change">
          强制改密：已要求（插件已执行：{{ s.resetModal.outcome.force_change_applied ? '是' : '否' }}）
        </p>
        <div v-if="s.resetModal.outcome.generated_password" class="generated-password-row">
          <div>
            <small>新临时密码（仅显示这一次）：</small>
            <code class="generated-password-code">{{ s.resetModal.outcome.generated_password }}</code>
          </div>
          <button type="button" @click="copyGeneratedPassword">
            {{ s.resetModal.copied ? '已复制' : '复制临时密码' }}
          </button>
        </div>
        <p v-if="s.resetModal.outcome.warnings?.length" class="muted">
          提示：{{ s.resetModal.outcome.warnings.join('；') }}
        </p>
      </div>

      <template #footer>
        <button type="button" :disabled="s.resetModal.busy" @click="closeResetModal">关闭</button>
        <button
          type="submit"
          form="player-password-reset-form"
          class="primary"
          :disabled="s.resetModal.busy || !s.resetModal.playerName.trim()"
        >
          {{ s.resetModal.busy ? '执行中…' : '立即重置密码' }}
        </button>
      </template>
    </UiModal>

    <UiModal
      v-if="s.emailModal"
      title="绑定玩家找回邮箱"
      subtitle="设置或更新玩家在当前网络下的找回密码收件邮箱，用于 SMTP 密码重置投递。"
      size="sm"
      :busy="s.emailModal.busy"
      :error="s.emailModal.error"
      @close="closeEmailModal"
    >
      <form id="player-recovery-email-form" @submit.prevent="submitRecoveryEmail">
        <UiField
          label="玩家名 *"
          v-model="s.emailModal.playerName"
          placeholder="输入准确的玩家名"
          :required="true"
          :autofocus="!s.emailModal.playerName"
        />
        <UiField
          label="找回邮箱地址 *"
          v-model="s.emailModal.email"
          type="email"
          placeholder="player@example.com"
          hint="仅允许纯邮箱地址（不包含尖括号或显示名称）。"
          :required="true"
          :autofocus="!!s.emailModal.playerName"
        />
      </form>
      <template #footer>
        <button type="button" :disabled="s.emailModal.busy" @click="closeEmailModal">取消</button>
        <button
          type="submit"
          form="player-recovery-email-form"
          class="primary"
          :disabled="s.emailModal.busy || !s.emailModal.playerName.trim() || !s.emailModal.email.trim()"
        >
          {{ s.emailModal.busy ? '保存中…' : '保存找回邮箱' }}
        </button>
      </template>
    </UiModal>
  </PageShell>
</template>
