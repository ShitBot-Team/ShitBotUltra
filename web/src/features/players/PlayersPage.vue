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
import UiSelect from '@/components/UiSelect.vue';
import UiStatusBadge from '@/components/UiStatusBadge.vue';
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
import type { AppContext } from '@/types/api';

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

interface InventorySlotCard {
  zone: string;
  slot: number | string;
  id: string;
  count: number;
}

const s = reactive<{
  players: PlayerProfile[];
  offset: number;
  onlineOnly: boolean;
  filter: string;
  modal: InventoryModalState | null;
}>({
  players: [],
  offset: 0,
  onlineOnly: true,
  filter: '',
  modal: null,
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

const visible = computed<PlayerProfile[]>(() => {
  const query = s.filter.trim().toLowerCase();
  return s.players.filter(player =>
    (
      player.player.name +
      ' ' +
      (player.player.uuid || '') +
      ' ' +
      (player.node_id || '')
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

async function load() {
  s.players = [];
  if (props.context.state.network) {
    s.players = (await api.list(props.context.state.network, s.onlineOnly, s.offset)).items || [];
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
            placeholder="玩家名或节点"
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
        text="先添加服务器节点并重启 Core，随后可在这里查看上报的玩家。"
      />

      <UiTable
        :headers="['玩家', '状态', '累计在线', '最后记录', '节点', '操作']"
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
          <td>{{ duration(player.total_seconds || 0) }}</td>
          <td>{{ date(player.last_seen_at) }}</td>
          <td>{{ player.node_id || '—' }}</td>
          <td>
            <button
              type="button"
              @click="view.run(() => openInventoryModal(player.player.name, serverIdFor(player.node_id)))"
            >
              查看背包
            </button>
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
  </PageShell>
</template>
