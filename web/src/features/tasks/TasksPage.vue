<script setup lang="ts">
import { computed, onBeforeUnmount, reactive } from 'vue';
import CollectionShell from '@/components/CollectionShell.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiBanner from '@/components/UiBanner.vue';
import UiCard from '@/components/UiCard.vue';
import UiEmpty from '@/components/UiEmpty.vue';
import UiField from '@/components/UiField.vue';
import UiPager from '@/components/UiPager.vue';
import UiPre from '@/components/UiPre.vue';
import UiSelect from '@/components/UiSelect.vue';
import UiSwitchRow from '@/components/UiSwitchRow.vue';
import UiTable from '@/components/UiTable.vue';
import UiTextarea from '@/components/UiTextarea.vue';
import type { usePage } from '@/composables/usePage';
import { askConfirm } from '@/composables/useConfirm';
import { date } from '@/utils/format';
import { tasksAPI } from './api';
import type {
  AppContext,
  Configuration,
  NodeAction,
  TaskAction,
  TaskConfig,
  TaskRun,
  TaskSchedule,
  TaskSnapshot,
} from '@/types/api';

type TaskRecord = {
  [K in keyof TaskConfig]: TaskConfig[K];
};

type PageView = ReturnType<typeof usePage>;

defineProps<{
  context: AppContext;
}>();

const encoder = new TextEncoder();
const controlCharacters = /[\x00-\x1f\x7f-\x9f]/;
const idPattern = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;

const actionOptions: { id: TaskAction['kind']; label: string }[] = [
  { id: 'bot.message', label: '机器人会话消息' },
  { id: 'chat.send', label: '发送游戏消息' },
  { id: 'command.execute', label: '执行游戏控制台命令' },
];

const scheduleOptions = [
  { id: 'interval', label: '固定间隔' },
  { id: 'daily', label: '每日时间' },
];

const statusLabels: Record<TaskRun['status'], string> = {
  queued: '排队中',
  running: '执行中',
  succeeded: '成功',
  failed: '失败',
  unknown: '结果未知',
  skipped: '已跳过',
  canceled: '已取消',
};

const finalStatuses = new Set<TaskRun['status']>(['succeeded', 'failed', 'skipped', 'canceled']);
const definitiveRunErrors = new Set([
  'INVALID_INPUT',
  'FORBIDDEN',
  'NOT_FOUND',
  'REVISION_CONFLICT',
  'BUSY',
  'RATE_LIMITED',
]);

let taskSequence = 0;

const controller = new AbortController();
const api = tasksAPI(controller.signal);

onBeforeUnmount(() => {
  controller.abort();
});

const state = reactive<{
  snapshot: TaskSnapshot | null;
  history: TaskRun[];
  offset: number;
  filterTaskID: string;
  activeTaskID: string;
  pendingRunID: string;
  acknowledgedUnknownRunID: string;
  selectedRun: TaskRun | null;
}>({
  snapshot: null,
  history: [],
  offset: 0,
  filterTaskID: '',
  activeTaskID: '',
  pendingRunID: '',
  acknowledgedUnknownRunID: '',
  selectedRun: null,
});

const headers = ['名称', '启用', '调度', '动作'];
const snapshotHeaders = ['任务', '状态', '下次时点', '动作'];
const historyHeaders = ['创建时间', '任务', '触发方式', '动作', '目标', '状态', '结果'];

const activeItem = computed(
  () => state.snapshot?.items?.find(item => item.config.id === state.activeTaskID) || null
);

const filterOptions = computed(() => {
  const values = new Map<string, string>();
  for (const item of state.snapshot?.items || []) values.set(item.config.id, item.config.name);
  for (const run of state.history) {
    if (!values.has(run.task_id)) values.set(run.task_id, run.task_name);
  }
  if (state.filterTaskID && !values.has(state.filterTaskID)) {
    values.set(state.filterTaskID, state.filterTaskID);
  }
  return Array.from(values, ([id, name]) => ({ value: id, label: `${name} (${id})` }));
});

function statusTone(status: TaskRun['status']): '' | 'success' | 'warning' | 'danger' {
  if (status === 'succeeded') return 'success';
  if (status === 'failed' || status === 'unknown') return 'danger';
  if (status === 'queued' || status === 'running') return 'warning';
  return '';
}

function statusLabel(status: TaskRun['status']): string {
  return statusLabels[status] || status || '未知';
}

function scheduleLabel(schedule?: Partial<TaskSchedule>): string {
  if (schedule?.kind === 'daily') {
    return `${schedule.at || '--:--'} · ${schedule.timezone || '未设置时区'}`;
  }
  return `每 ${schedule?.every_seconds || 0} 秒`;
}

function actionLabel(action?: Partial<TaskAction>): string {
  const label = actionOptions.find(item => item.id === action?.kind)?.label || action?.kind || '未设置';
  const target = action?.kind === 'bot.message' ? action?.route_id : action?.node_id;
  return target ? `${label} · ${target}` : label;
}

function nextAtLabel(value?: string): string {
  return !value || value.startsWith('0001-01-01') ? '—' : date(value);
}

function textByteLength(value?: string): number {
  return encoder.encode(value || '').length;
}

function requestID(): string {
  if (!globalThis.crypto?.getRandomValues) {
    throw new Error('当前浏览器不支持安全随机数，无法安全生成请求 ID');
  }
  const bytes = globalThis.crypto.getRandomValues(new Uint8Array(16));
  const random = Array.from(bytes, value => value.toString(16).padStart(2, '0')).join('');
  return `${Date.now()}-${random}`;
}

function createTask(config: Partial<Configuration>): TaskRecord {
  const route = (config.routes || [])[0];
  return {
    id: `task-${Date.now().toString(36)}-${(++taskSequence).toString(36)}`,
    name: '新建任务',
    enabled: false,
    schedule: { kind: 'interval', every_seconds: 3600 },
    action: { kind: 'bot.message', route_id: route?.id || '', text: '' },
  };
}

function validateTasks(list: TaskRecord[], config: Partial<Configuration>): void {
  if (list.length > 128) throw new Error('任务数量不能超过 128');
  const ids = new Set<string>();
  const routesList = config.routes || [];
  const nodesList = config.nodes || [];
  const connectionsList = config.connections || [];

  for (const task of list) {
    if (!idPattern.test(task.id) || ids.has(task.id)) {
      throw new Error(`任务 ID 无效或重复：${task.id}`);
    }
    ids.add(task.id);
    if (!task.name?.trim() || encoder.encode(task.name).length > 128 || controlCharacters.test(task.name)) {
      throw new Error(`任务 ${task.id} 的名称为空、超长或包含控制字符`);
    }

    const schedule = task.schedule || ({} as Partial<TaskSchedule>);
    if (schedule.kind === 'interval') {
      if (
        !Number.isInteger(schedule.every_seconds) ||
        (schedule.every_seconds ?? 0) < 60 ||
        (schedule.every_seconds ?? 0) > 604800 ||
        schedule.at ||
        schedule.timezone
      ) {
        throw new Error(`任务 ${task.id} 的间隔必须为 60–604800 秒`);
      }
    } else if (schedule.kind === 'daily') {
      if (
        !/^([01]\d|2[0-3]):[0-5]\d$/.test(schedule.at || '') ||
        !schedule.timezone ||
        schedule.timezone === 'Local' ||
        schedule.timezone.length > 128 ||
        schedule.every_seconds
      ) {
        throw new Error(`任务 ${task.id} 需要有效的每日时间和 IANA 时区`);
      }
      try {
        new Intl.DateTimeFormat('en', { timeZone: schedule.timezone });
      } catch {
        throw new Error(`任务 ${task.id} 的时区不是有效的 IANA 时区`);
      }
    } else {
      throw new Error(`任务 ${task.id} 的调度类型无效`);
    }

    const action = task.action || ({} as Partial<TaskAction>);
    if (!action.text?.trim() || encoder.encode(action.text).length > 2000 || controlCharacters.test(action.text)) {
      throw new Error(`任务 ${task.id} 的消息必须为 1–2000 UTF-8 字节，且不能包含控制字符`);
    }
    if (action.kind === 'bot.message') {
      const route = routesList.find(item => item.id === action.route_id);
      if (!route || action.node_id) {
        throw new Error(`任务 ${task.id} 必须选择有效的机器人路由`);
      }
      if (task.enabled) {
        const connection = connectionsList.find(item => item.id === route.connection_id);
        if (connection && !connection.enabled) {
          throw new Error(`启用任务 ${task.id} 的机器人连接也必须启用`);
        }
      }
    } else if (action.kind === 'chat.send' || action.kind === 'command.execute') {
      const nodeKind: NodeAction = action.kind;
      const node = nodesList.find(item => item.id === action.node_id && (item.actions || []).includes(nodeKind));
      if (!node || action.route_id) {
        throw new Error(`任务 ${task.id} 必须选择允许 ${action.kind} 的节点`);
      }
      if (action.kind === 'command.execute' && (action.text.startsWith('/') || action.text.trim() !== action.text)) {
        throw new Error(`任务 ${task.id} 的命令不能以 / 开头或包含首尾空白`);
      }
    } else {
      throw new Error(`任务 ${task.id} 的动作类型无效`);
    }
  }
}

function setScheduleKind(task: TaskRecord, kind: string) {
  if (kind !== 'interval' && kind !== 'daily') return;
  task.schedule =
    kind === 'daily'
      ? { kind: 'daily', at: '20:00', timezone: 'Asia/Shanghai' }
      : { kind: 'interval', every_seconds: 3600 };
}

function setActionKind(task: TaskRecord, kind: string, config: Partial<Configuration>) {
  if (kind !== 'bot.message' && kind !== 'chat.send' && kind !== 'command.execute') return;
  if (kind === 'bot.message') {
    const route = (config.routes || [])[0];
    task.action = { kind, route_id: route?.id || '', text: '' };
    return;
  }
  const node = (config.nodes || []).find(item => (item.actions || []).includes(kind));
  task.action = { kind, node_id: node?.id || '', text: '' };
}

function targetOptions(kind: TaskAction['kind'], config: Partial<Configuration>) {
  if (kind === 'bot.message') {
    return (config.routes || []).map(item => ({
      id: item.id,
      label: `${item.id} · ${item.connection_id || ''}`,
    }));
  }
  const nodeKind: NodeAction = kind;
  return (config.nodes || [])
    .filter(item => (item.actions || []).includes(nodeKind))
    .map(item => ({
      id: item.id,
      label: `${item.id} · ${item.server_id || item.id}`,
    }));
}

function targetConnection(task: TaskRecord, config: Partial<Configuration>) {
  if (task.action.kind !== 'bot.message') return undefined;
  const route = (config.routes || []).find(item => item.id === task.action.route_id);
  return route ? (config.connections || []).find(item => item.id === route.connection_id) : undefined;
}

async function loadRuns() {
  const result = await api.runs(state.filterTaskID, 100, state.offset);
  state.history = result.items || [];
}

async function loadRuntime() {
  const snapshot = await api.snapshot();
  state.snapshot = snapshot;
  if (!snapshot.items.some(item => item.config.id === state.activeTaskID)) {
    state.activeTaskID = snapshot.items[0]?.config.id || '';
  }
  state.offset = 0;
  await loadRuns();
}

async function runActive(view: PageView) {
  await view.run(async () => {
    const item = activeItem.value;
    if (!item || !item.config.enabled) throw new Error('只能手动执行已启用的运行中任务');
    if (state.snapshot?.paused) throw new Error(state.snapshot.reason || '调度器已暂停');
    if (item.running) throw new Error('任务已在排队或执行中');
    if (state.pendingRunID) throw new Error('最近一次手动请求尚未确认，请先查询原请求 ID');

    const latest = await api.runs(item.config.id, 1, 0);
    if (latest.items?.[0]?.status === 'unknown' && state.acknowledgedUnknownRunID !== latest.items[0].id) {
      if (
        !(await askConfirm({
          title: '核实上次未知结果',
          message: '该任务最近一次执行结果未知。请先在目标端核实无副作用后，再继续执行。你已核实吗？',
          confirmLabel: '已核实，继续',
          cancelLabel: '暂不执行',
          danger: true,
        }))
      ) {
        return;
      }
      state.acknowledgedUnknownRunID = latest.items[0].id;
    }

    if (!(await askConfirm({
      title: `立即执行「${item.config.name}」？`,
      message: '此操作不会移动下一次定时时点，且失败不会自动重试。',
      confirmLabel: '立即执行',
      cancelLabel: '取消',
    }))) {
      return;
    }

    const id = requestID();
    state.pendingRunID = id;
    state.selectedRun = null;
    try {
      const run = await api.run(item.config.id, id, state.snapshot!.revision);
      state.selectedRun = run;
      if (finalStatuses.has(run.status)) state.pendingRunID = '';
      state.snapshot = await api.snapshot();
      state.offset = 0;
      await loadRuns();
      view.notify('手动任务已受理；请以执行记录中的最终状态为准。');
    } catch (error) {
      const err = error as { code?: string };
      if (err.code && definitiveRunErrors.has(err.code)) state.pendingRunID = '';
      throw error;
    }
  });
}

async function queryPending(view: PageView) {
  await view.run(async () => {
    if (!state.pendingRunID) throw new Error('没有可查询的请求 ID');
    try {
      const run = await api.getRun(state.pendingRunID);
      state.selectedRun = run;
      if (finalStatuses.has(run.status)) state.pendingRunID = '';
      state.snapshot = await api.snapshot();
      await loadRuns();
      view.notify('已查询最近一次手动请求。');
    } catch (error) {
      const err = error as { code?: string };
      if (err.code === 'NOT_FOUND') {
        view.task.error = true;
        view.task.code = 'NOT_FOUND';
        view.task.message =
          '暂未找到记录。并发受理可能尚未完成，请稍后使用同一 ID 继续查询，不要生成新 ID 重发。';
        return;
      }
      throw error;
    }
  });
}

async function acknowledgeUnknown(view: PageView) {
  if (
    !state.pendingRunID ||
    state.selectedRun?.id !== state.pendingRunID ||
    state.selectedRun.status !== 'unknown'
  ) {
    return;
  }
  if (
    !(await askConfirm({
      title: '解除未知结果限制？',
      message: '请确认你已经在目标端核实该次执行结果，继续操作不会造成重复副作用。',
      confirmLabel: '确认解除',
      cancelLabel: '取消',
      danger: true,
    }))
  ) {
    return;
  }
  state.acknowledgedUnknownRunID = state.selectedRun.id;
  state.pendingRunID = '';
  view.notify('已解除本次未知结果的执行限制。');
}

async function changeFilter(view: PageView, value: string) {
  await view.run(async () => {
    state.filterTaskID = value;
    state.offset = 0;
    await loadRuns();
  });
}

async function changePage(view: PageView, nextOffset: number) {
  await view.run(async () => {
    state.offset = nextOffset;
    await loadRuns();
  });
}
</script>

<template>
  <CollectionShell
    :context="context"
    section="tasks"
    title="任务配置"
    singular="任务"
    hint="点击“新建任务”在弹窗中填写配置。一个任务只执行一个目标的一个动作，不调用 Shell。"
    modal-size="lg"
    :headers="headers"
    :create="createTask"
    :validate="validateTasks"
    :on-load="loadRuntime"
  >
    <template #cells="{ record }">
      <td>{{ record.name }}</td>
      <td>
        <UiBadge :tone="record.enabled ? 'success' : ''">
          {{ record.enabled ? '启用' : '禁用' }}
        </UiBadge>
      </td>
      <td>{{ scheduleLabel(record.schedule) }}</td>
      <td>{{ actionLabel(record.action) }}</td>
    </template>

    <template #modal="{ draft, config, persisted, clearError }">
      <div class="form-grid">
        <UiField
          label="任务 ID *"
          :model-value="draft.id"
          :readonly="persisted"
          placeholder="daily-notice"
          @update:model-value="value => { draft.id = String(value); clearError(); }"
        />
        <UiField
          label="显示名称 *"
          :model-value="draft.name"
          placeholder="每晚提醒"
          @update:model-value="value => { draft.name = String(value); clearError(); }"
        />
      </div>

      <UiSwitchRow
        title="启用任务"
        subtitle="启用后由 Core 调度器按周期或每日时间自动触发。"
        :model-value="draft.enabled"
        @update:model-value="value => { draft.enabled = value; clearError(); }"
      />

      <UiSelect
        label="调度类型"
        :model-value="draft.schedule.kind"
        :items="scheduleOptions"
        @update:model-value="value => { setScheduleKind(draft, value); clearError(); }"
      />

      <UiField
        v-if="draft.schedule.kind === 'interval'"
        label="执行间隔（秒）"
        :model-value="draft.schedule.every_seconds"
        type="number"
        :min="60"
        :max="604800"
        :step="1"
        @update:model-value="value => { draft.schedule.every_seconds = value as number; clearError(); }"
      />

      <div v-else class="form-grid">
        <UiField
          label="执行时间"
          :model-value="draft.schedule.at"
          type="time"
          placeholder="20:00"
          @update:model-value="value => { draft.schedule.at = String(value); clearError(); }"
        />
        <UiField
          label="IANA 时区"
          :model-value="draft.schedule.timezone"
          placeholder="Asia/Shanghai"
          @update:model-value="value => { draft.schedule.timezone = String(value); clearError(); }"
        />
      </div>

      <UiSelect
        label="执行动作"
        :model-value="draft.action.kind"
        :items="actionOptions"
        @update:model-value="value => { setActionKind(draft, value, config); clearError(); }"
      />

      <UiSelect
        :label="draft.action.kind === 'bot.message' ? '目标机器人路由' : '目标游戏节点'"
        :model-value="draft.action.kind === 'bot.message' ? draft.action.route_id : draft.action.node_id"
        :items="targetOptions(draft.action.kind, config)"
        @update:model-value="value => {
          if (draft.action.kind === 'bot.message') draft.action.route_id = value;
          else draft.action.node_id = value;
          clearError();
        }"
      />

      <p v-if="!targetOptions(draft.action.kind, config).length" class="muted">
        {{
          draft.action.kind === 'bot.message'
            ? '当前没有可选路由，请先创建机器人连接和消息路由。'
            : '当前没有允许该动作的节点，请先在服务器管理中配置节点动作权限。'
        }}
      </p>

      <p v-if="targetConnection(draft, config)?.type === 'qq.official'" class="muted">
        QQ 官方定时消息属于主动发送，受平台权限与配额限制。
      </p>

      <UiTextarea
        label="动作正文"
        :model-value="draft.action.text"
        :rows="4"
        @update:model-value="value => { draft.action.text = value; clearError(); }"
      />

      <p class="muted">
        正文 {{ textByteLength(draft.action.text) }}/2000 UTF-8 字节。不能包含换行；command.execute 不能以 / 开头。
      </p>
    </template>

    <template #extra="{ view }">
      <UiCard title="运行快照">
        <UiEmpty
          v-if="!state.snapshot"
          title="尚未读取"
          text="刷新页面状态以获取当前 Core 调度器信息。"
        />

        <template v-else>
          <UiBanner
            :tone="state.snapshot.paused ? 'danger' : 'success'"
            :title="state.snapshot.paused ? '调度器已暂停' : '调度器运行中'"
            :description="state.snapshot.reason || '运行快照反映当前正在调度的已保存配置；修改任务并保存后立即热更新生效。'"
          >
            <template #action>
              <button type="button" :disabled="view.task.busy" @click="view.run(loadRuntime)">
                刷新快照
              </button>
            </template>
          </UiBanner>

          <UiTable
            v-if="state.snapshot.items.length"
            :headers="snapshotHeaders"
            :has-rows="state.snapshot.items.length > 0"
          >
            <tr v-for="entry in state.snapshot.items" :key="entry.config.id">
              <td>{{ entry.config.name }}</td>
              <td>
                <div class="actions">
                  <UiBadge :tone="entry.config.enabled ? 'success' : ''">
                    {{ entry.config.enabled ? '启用' : '禁用' }}
                  </UiBadge>
                  <UiBadge v-if="entry.running" tone="warning">排队或执行中</UiBadge>
                </div>
              </td>
              <td>{{ nextAtLabel(entry.next_at) }}</td>
              <td>{{ actionLabel(entry.config.action) }}</td>
            </tr>
          </UiTable>

          <UiEmpty
            v-else
            title="暂无运行任务"
            text="当前运行配置中没有定时任务；保存任务配置后立即热更新并显示在这里。"
          />

          <UiSelect
            label="选择立即执行的运行任务"
            v-model="state.activeTaskID"
            :items="state.snapshot.items.map(entry => ({ id: entry.config.id, label: `${entry.config.name} (${entry.config.id})` }))"
          />

          <div class="actions">
            <button
              type="button"
              class="primary"
              :disabled="view.task.busy || !activeItem || !activeItem.config.enabled || activeItem.running || state.snapshot.paused || !!state.pendingRunID"
              @click="runActive(view)"
            >
              立即执行一次
            </button>
            <UiBadge v-if="activeItem?.running" tone="warning">排队或执行中</UiBadge>
          </div>

          <div v-if="state.pendingRunID" class="form-section">
            <h3>最近一次手动请求</h3>
            <UiPre :value="state.pendingRunID" />
            <div class="actions">
              <button type="button" :disabled="view.task.busy" @click="queryPending(view)">
                查询这次请求
              </button>
              <button
                v-if="state.selectedRun?.id === state.pendingRunID && state.selectedRun.status === 'unknown'"
                type="button"
                class="danger"
                :disabled="view.task.busy"
                @click="acknowledgeUnknown(view)"
              >
                已核实目标状态，解除执行限制
              </button>
            </div>
          </div>

          <p class="muted">
            运行配置版本：<code>{{ state.snapshot.revision }}</code>；手动执行不会移动下一次定时时点。若网络中断，页面会在上方「最近一次手动请求」保留原请求 ID 供原样查询，切勿新建请求重发。
          </p>
        </template>
      </UiCard>

      <UiCard title="执行记录">
        <div class="panel-toolbar">
          <UiSelect
            label="记录筛选"
            :model-value="state.filterTaskID"
            :items="filterOptions"
            placeholder="全部任务"
            @update:model-value="value => changeFilter(view, value)"
          />
          <div class="actions">
            <button type="button" :disabled="view.task.busy" @click="view.run(loadRuns)">
              刷新记录
            </button>
          </div>
        </div>

        <UiTable
          v-if="state.history.length"
          :headers="historyHeaders"
          :has-rows="state.history.length > 0"
        >
          <tr
            v-for="run in state.history"
            :key="run.id"
            :class="{ selected: state.selectedRun?.id === run.id }"
          >
            <td>{{ date(run.created_at) }}</td>
            <td>{{ run.task_name }} ({{ run.task_id }})</td>
            <td>{{ run.trigger === 'manual' ? '手动' : '定时' }}</td>
            <td>{{ run.action_kind }}</td>
            <td>{{ run.target_id }}</td>
            <td>
              <UiBadge :tone="statusTone(run.status)">
                {{ statusLabel(run.status) }}
              </UiBadge>
            </td>
            <td>
              <div class="actions">
                <span>{{ run.message || run.error_code || '—' }}</span>
                <button type="button" @click="state.selectedRun = run">详情</button>
              </div>
            </td>
          </tr>
        </UiTable>

        <UiEmpty
          v-else
          title="暂无执行记录"
          text="任务执行后，受限的结果摘要会显示在这里。"
        />

        <UiPager
          :offset="state.offset"
          :length="state.history.length"
          :disabled="view.task.busy"
          @change="nextOffset => changePage(view, nextOffset)"
        />

        <div v-if="state.selectedRun" class="form-section">
          <div class="panel-toolbar">
            <h3>记录详情</h3>
            <button type="button" @click="state.selectedRun = null">收起详情</button>
          </div>
          <UiPre :value="state.selectedRun" />
        </div>

        <p class="muted">记录不保存消息正文或远端错误原文；unknown 表示结果无法确认，需先核实目标状态。</p>
      </UiCard>
    </template>
  </CollectionShell>
</template>
