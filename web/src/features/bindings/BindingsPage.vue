<script setup lang="ts">
import { computed, reactive } from 'vue';
import AppIcon from '@/components/AppIcon.vue';
import NetworkPicker from '@/components/NetworkPicker.vue';
import PageShell from '@/components/PageShell.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCard from '@/components/UiCard.vue';
import UiEmpty from '@/components/UiEmpty.vue';
import UiField from '@/components/UiField.vue';
import UiModal from '@/components/UiModal.vue';
import UiPager from '@/components/UiPager.vue';
import UiSelect from '@/components/UiSelect.vue';
import UiTable from '@/components/UiTable.vue';
import { usePage } from '@/composables/usePage';
import { askConfirm } from '@/composables/useConfirm';
import { date, downloadJSON } from '@/utils/format';
import { bindingsAPI, type AddBindingRequest } from './api';
import type { AppContext, Binding, BotConnectionConfig } from '@/types/api';

const props = defineProps<{
  context: AppContext;
}>();

type OwnerKind = 'whitelist' | 'numeric' | 'official' | 'channel' | 'discord' | 'custom';
type KindFilter = 'all' | 'bound' | 'whitelist';

interface BindingModalState {
  busy: boolean;
  error: string;
  playerName: string;
  playerUUID: string;
  ownerKind: OwnerKind;
  ownerPlatform: string;
  ownerScope: string;
  ownerID: string;
  connectionID: string;
}

const identityKinds: { value: OwnerKind; label: string }[] = [
  { value: 'whitelist', label: '仅加入白名单' },
  { value: 'numeric', label: '绑定 OneBot QQ 账号' },
  { value: 'official', label: '绑定 QQ 官方群 / 私聊账号' },
  { value: 'channel', label: '绑定 QQ 官方频道账号' },
  { value: 'discord', label: '绑定 Discord 账号' },
  { value: 'custom', label: '自定义平台身份' },
];

const kindFilterItems: { value: KindFilter; label: string }[] = [
  { value: 'all', label: '全部记录' },
  { value: 'bound', label: '已绑定账号' },
  { value: 'whitelist', label: '无账号白名单' },
];

const identityModeLabels: Record<string, string> = {
  offline: '离线模式',
  online: '正版验证',
  forwarded: '代理转发',
};

const s = reactive<{
  bindings: Binding[];
  offset: number;
  filter: string;
  kindFilter: KindFilter;
  connections: BotConnectionConfig[];
  modal: BindingModalState | null;
}>({
  bindings: [],
  offset: 0,
  filter: '',
  kindFilter: 'all',
  connections: [],
  modal: null,
});

const view = usePage(props.context, { load });
const api = bindingsAPI(view.signal);

const visible = computed<Binding[]>(() => {
  const query = s.filter.trim().toLowerCase();
  return s.bindings.filter(item => {
    if ((s.kindFilter === 'bound' && !item.owner) || (s.kindFilter === 'whitelist' && item.owner)) {
      return false;
    }
    return [item.player.name, item.player.uuid, item.owner?.platform, item.owner?.scope, item.owner?.id]
      .filter(Boolean)
      .join(' ')
      .toLowerCase()
      .includes(query);
  });
});

const modalSubtitle = computed(() => {
  const mode = view.network()?.identity_mode;
  const label = (mode && identityModeLabels[mode]) || mode || '—';
  return `目标网络：${props.context.state.network || '未选择'}（${label}）`;
});

const modalScopedConnections = computed<BotConnectionConfig[]>(() => {
  if (!s.modal) return [];
  return scopedConnections(s.modal.ownerKind);
});

function scopedConnections(kind: OwnerKind): BotConnectionConfig[] {
  const targetType = kind === 'discord' ? 'discord' : 'qq.official';
  return s.connections.filter(item => item.type === targetType);
}

async function load() {
  try {
    const result = await api.connections();
    s.connections = (result.config.connections || []).filter(
      item => item.type === 'qq.official' || item.type === 'discord'
    );
  } catch (error) {
    const err = error as { code?: string };
    if (view.signal.aborted || err.code === 'UNAUTHORIZED') throw error;
    s.connections = [];
  }
  s.bindings = [];
  if (props.context.state.network) {
    s.bindings = (await api.list(props.context.state.network, s.offset)).items || [];
  }
  if (props.context.state.network && !s.bindings.length && s.offset > 0) {
    s.offset = Math.max(0, s.offset - 100);
    s.bindings = (await api.list(props.context.state.network, s.offset)).items || [];
  }
}

function onNetworkChange() {
  s.offset = 0;
  view.run(load);
}

function onKindFilterChange(value: string) {
  s.kindFilter = (value || 'all') as KindFilter;
}

function onPageChange(nextOffset: number) {
  view.run(async () => {
    s.offset = nextOffset;
    await load();
  });
}

function openAddModal() {
  s.modal = {
    busy: false,
    error: '',
    playerName: '',
    playerUUID: '',
    ownerKind: 'whitelist',
    ownerPlatform: 'qq.numeric',
    ownerScope: 'global',
    ownerID: '',
    connectionID: '',
  };
}

function closeModal() {
  if (s.modal && !s.modal.busy) {
    s.modal = null;
  }
}

function changeOwnerKind(dlg: BindingModalState, rawValue: string) {
  if (!rawValue) return;
  const value = rawValue as OwnerKind;
  dlg.ownerKind = value;
  dlg.ownerID = '';
  if (value === 'numeric') {
    dlg.ownerPlatform = 'qq.numeric';
    dlg.ownerScope = 'global';
    dlg.connectionID = '';
  }
  if (value === 'official' || value === 'channel' || value === 'discord') {
    const list = scopedConnections(value);
    const conn = list[0];
    dlg.ownerPlatform =
      value === 'official' ? 'qq.official' : value === 'channel' ? 'qq.channel' : 'discord';
    dlg.connectionID = conn?.id || '';
    dlg.ownerScope = conn?.account_id || '';
  }
  if (value === 'custom') {
    dlg.ownerPlatform = '';
    dlg.ownerScope = '';
    dlg.connectionID = '';
  }
}

function onConnectionChange(dlg: BindingModalState, value: string) {
  dlg.connectionID = value;
  dlg.ownerScope = s.connections.find(item => item.id === value)?.account_id || '';
}

async function submitModal() {
  const dlg = s.modal;
  if (!dlg || dlg.busy) return;
  dlg.error = '';
  const network = view.network();
  if (!network) {
    dlg.error = '请先选择游戏网络';
    return;
  }
  if (!dlg.playerName || dlg.playerName.trim() !== dlg.playerName) {
    dlg.error = '请输入玩家名，保留名称大小写；开头和结尾不能包含空格';
    return;
  }
  const body: AddBindingRequest = {
    network_id: props.context.state.network,
    player: {
      name: dlg.playerName,
      uuid: dlg.playerUUID.trim(),
      identity_mode: network.identity_mode,
    },
  };
  if (dlg.ownerKind !== 'whitelist') {
    if (!dlg.ownerID.trim() || !dlg.ownerPlatform.trim() || !dlg.ownerScope.trim()) {
      dlg.error = '绑定账号必须同时填写平台、作用域和账号 ID';
      return;
    }
    body.owner = {
      platform: dlg.ownerPlatform.trim(),
      scope: dlg.ownerScope.trim(),
      id: dlg.ownerID.trim(),
    };
    if (dlg.ownerKind === 'numeric' && !/^[1-9][0-9]*$/.test(body.owner.id)) {
      dlg.error = 'OneBot QQ 账号须为数字 QQ 号';
      return;
    }
  }
  dlg.busy = true;
  try {
    await api.add(body);
    s.modal = null;
    s.offset = 0;
    await load();
    view.notify('已添加绑定 / 白名单记录。');
  } catch (error) {
    dlg.error = error instanceof Error ? error.message : '添加失败';
  } finally {
    if (s.modal === dlg) dlg.busy = false;
  }
}

function removeBinding(item: Binding) {
  view.run(async () => {
    if (
      !(await askConfirm({
        title: '撤销白名单 / 绑定',
        message: `确定撤销玩家「${item.player.name}」的白名单 / 绑定？启用解绑踢人规则时将尝试踢出在线玩家。`,
        confirmLabel: '确认撤销',
        cancelLabel: '保留',
        danger: true,
      }))
    ) {
      return;
    }
    await api.remove(item.network_id, item.player.name);
    await load();
    view.notify('记录已撤销。');
  });
}
</script>

<template>
  <PageShell :task="view.task">
    <UiCard title="准入名单与绑定记录">
      <div class="panel-toolbar">
        <div class="actions">
          <NetworkPicker :context="context" @change="onNetworkChange" />
          <UiField
            label="筛选当前页"
            v-model="s.filter"
            type="search"
            placeholder="玩家名或账号 ID"
          />
          <UiSelect
            label="记录类型"
            :model-value="s.kindFilter"
            :items="kindFilterItems"
            @update:model-value="onKindFilterChange"
          />
        </div>
        <button
          type="button"
          class="primary"
          :disabled="view.task.busy || !context.state.network"
          @click="view.run(openAddModal)"
        >
          <AppIcon name="add" :size="16" />
          添加白名单 / 绑定
        </button>
      </div>

      <UiEmpty
        v-if="!context.state.network"
        title="还没有游戏网络"
        text="请先添加服务器群组或节点并保存，保存后将立即生效。"
      />

      <UiTable
        v-if="context.state.network"
        :headers="['玩家', '身份', '账号', '加入时间', '操作']"
        :has-rows="visible.length > 0"
        :no-data="!s.bindings.length && !s.filter.trim() && s.kindFilter === 'all' ? '当前服务器群组暂无绑定或白名单记录' : '当前页没有符合筛选条件的记录'"
      >
        <tr v-for="item in visible" :key="item.network_id + ':' + item.player.name">
          <td>
            <strong :title="item.player.uuid ? 'UUID: ' + item.player.uuid : undefined">
              {{ item.player.name }}
            </strong>
          </td>
          <td>
            <UiBadge :tone="item.owner ? 'success' : ''">
              {{ item.owner ? '已绑定' : '白名单' }}
            </UiBadge>
          </td>
          <td>
            <div v-if="item.owner">
              <code>{{ item.owner.id }}</code>
              <p class="muted">{{ item.owner.platform }} / {{ item.owner.scope }}</p>
            </div>
            <template v-else>无社交账号</template>
          </td>
          <td>{{ date(item.created_at) }}</td>
          <td>
            <button type="button" class="danger" @click="removeBinding(item)">撤销</button>
          </td>
        </tr>
      </UiTable>

      <UiPager
        :offset="s.offset"
        :length="s.bindings.length"
        :disabled="view.task.busy"
        @change="onPageChange"
      />

      <p class="muted">每页最多 100 条。筛选和导出只包含当前页。</p>

      <button
        type="button"
        :disabled="view.task.busy || !s.bindings.length"
        @click="view.run(() => downloadJSON('bindings.json', { network_id: context.state.network, items: visible }))"
      >
        导出当前页
      </button>
    </UiCard>

    <UiModal
      v-if="s.modal"
      title="添加玩家白名单 / 绑定"
      :subtitle="modalSubtitle"
      :busy="s.modal.busy"
      :error="s.modal.error"
      @close="closeModal"
    >
      <div class="form-grid">
        <UiField
          label="玩家名 *"
          v-model="s.modal.playerName"
          placeholder="输入游戏内玩家 ID"
          :autofocus="true"
          hint="与游戏内名称完全一致，保留大小写。"
        />
        <UiField
          label="UUID（可选）"
          v-model="s.modal.playerUUID"
          placeholder="正版或转发模式需填写玩家 UUID"
        />
      </div>

      <UiSelect
        label="准入方式"
        :model-value="s.modal.ownerKind"
        :items="identityKinds"
        @update:model-value="value => s.modal && changeOwnerKind(s.modal, value)"
      />

      <div v-if="s.modal.ownerKind !== 'whitelist'" class="form-grid">
        <UiSelect
          v-if="['official', 'channel', 'discord'].includes(s.modal.ownerKind) && modalScopedConnections.length"
          :label="s.modal.ownerKind === 'discord' ? '使用 Discord 机器人' : '使用官方应用'"
          :model-value="s.modal.connectionID"
          :items="modalScopedConnections.map(item => ({ value: item.id, label: `${item.id} · ID ${item.account_id}` }))"
          @update:model-value="value => s.modal && onConnectionChange(s.modal, value)"
        />
        <UiField
          label="身份平台 *"
          v-model="s.modal.ownerPlatform"
          :readonly="s.modal.ownerKind !== 'custom'"
          placeholder="与适配器输出平台一致"
        />
        <UiField
          label="作用域 / AppID *"
          v-model="s.modal.ownerScope"
          :readonly="s.modal.ownerKind === 'numeric'"
          placeholder="global、AppID 或 Bot ID"
        />
        <UiField
          label="社交账号 ID *"
          v-model="s.modal.ownerID"
          :placeholder="
            s.modal.ownerKind === 'numeric'
              ? '输入数字 QQ 号'
              : s.modal.ownerKind === 'discord'
                ? '输入 Discord 用户数字 ID'
                : '输入对应账号或 OpenID'
          "
        />
      </div>

      <p
        v-if="['official', 'channel', 'discord'].includes(s.modal.ownerKind)"
        class="muted"
      >
        {{
          s.modal.ownerKind === 'discord'
            ? 'Discord 作用域为 Bot/Application ID，账号使用发送者数字 User ID。'
            : 'QQ 官方作用域为应用 AppID，账号使用 author.id，与数字 QQ 号相互独立。'
        }}
      </p>

      <template #footer>
        <button type="button" :disabled="s.modal.busy" @click="closeModal">取消</button>
        <button
          type="button"
          class="primary"
          :disabled="s.modal.busy || !s.modal.playerName"
          @click="submitModal"
        >
          {{ s.modal.busy ? '添加中…' : '确认添加' }}
        </button>
      </template>
    </UiModal>
  </PageShell>
</template>
