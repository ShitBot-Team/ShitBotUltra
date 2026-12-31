<script setup lang="ts">
import { computed, reactive } from 'vue';
import PageShell from '@/components/PageShell.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCard from '@/components/UiCard.vue';
import UiCheckbox from '@/components/UiCheckbox.vue';
import UiField from '@/components/UiField.vue';
import UiPre from '@/components/UiPre.vue';
import UiSelect from '@/components/UiSelect.vue';
import UiTable from '@/components/UiTable.vue';
import { usePage } from '@/composables/usePage';
import {
  eventLabel,
  eventLevel,
  eventLevelLabel,
  eventLevelTone,
  eventSummary,
  type EventLevel,
} from '@/utils/events';
import { date, downloadJSON } from '@/utils/format';
import type { AppContext, AppEvent } from '@/types/api';

const props = defineProps<{
  context: AppContext;
}>();

const view = usePage(props.context);

const state = reactive<{
  filter: string;
  type: string;
  level: '' | EventLevel;
  paused: boolean;
  frozen: AppEvent[];
}>({
  filter: '',
  type: '',
  level: '',
  paused: false,
  frozen: [],
});

const levelOptions = [
  { value: 'info', label: 'INFO · 信息' },
  { value: 'warn', label: 'WARN · 警告' },
  { value: 'error', label: 'ERROR · 错误' },
];

const records = computed(() => (state.paused ? state.frozen : props.context.state.events));

const typeOptions = computed(() =>
  [...new Set(records.value.map(event => event.type))]
    .sort()
    .map(id => ({ value: id, label: eventLabel(id) }))
);

const items = computed(() => {
  const query = state.filter.trim().toLowerCase();
  return records.value.filter(event => {
    const level = eventLevel(event.type, event.data);
    if (state.level && level !== state.level) return false;
    if (state.type && event.type !== state.type) return false;
    if (!query) return true;
    const text = `${eventLabel(event.type, event.data)} ${event.type} ${eventSummary(event)} ${JSON.stringify(event.data)}`.toLowerCase();
    return text.includes(query);
  });
});

function eventTime(event: AppEvent): string | undefined {
  return (event as AppEvent & { time?: string }).time ?? event.at;
}

function togglePaused(value: boolean) {
  state.frozen = value ? [...props.context.state.events] : [];
  state.paused = value;
}

function exportCurrent() {
  void view.run(() => downloadJSON('core-events.json', items.value));
}

function clearRecords() {
  void view.run(() => {
    props.context.state.events = [];
    state.frozen = [];
    state.type = '';
    state.level = '';
  });
}
</script>

<template>
  <PageShell :task="view.task">
    <UiCard title="管理事件与日志">
      <div class="actions">
        <UiBadge :tone="state.paused ? 'warning' : 'success'">
          {{ state.paused ? '已暂停显示' : '实时接收' }}
        </UiBadge>
        <UiBadge tone="accent">INFO</UiBadge>
        <UiBadge tone="warning">WARN</UiBadge>
        <UiBadge tone="danger">ERROR</UiBadge>
      </div>

      <p class="muted">
        当前 WebSocket 通道：{{ context.state.streamState }} · 当前显示 {{ items.length }} 条。最多保留本次会话最近 100 条管理事件，展开摘要可查看原始数据；刷新或退出后清空。
      </p>

      <div class="events-toolbar">
        <UiField
          label="搜索事件或内容"
          placeholder="输入关键词筛选"
          :model-value="state.filter"
          @update:model-value="value => (state.filter = String(value))"
        />
        <UiSelect
          label="日志级别"
          v-model="state.level"
          :items="levelOptions"
          placeholder="全部级别"
        />
        <UiSelect
          label="事件类型"
          v-model="state.type"
          :items="typeOptions"
          placeholder="全部类型"
        />
        <div class="events-toolbar-actions">
          <UiCheckbox
            label="暂停显示"
            :model-value="state.paused"
            @update:model-value="togglePaused"
          />
          <button
            type="button"
            :disabled="view.task.busy || !items.length"
            @click="exportCurrent"
          >
            导出结果
          </button>
          <button
            type="button"
            :disabled="view.task.busy || !records.length"
            @click="clearRecords"
          >
            清空记录
          </button>
        </div>
      </div>

      <UiTable
        :headers="['时间', '级别', '事件', '摘要内容']"
        :has-rows="items.length > 0"
        no-data="暂时没有匹配的管理事件"
      >
        <tr v-for="(event, index) in items" :key="event.id ?? index">
          <td class="cell-nowrap">{{ date(eventTime(event)) }}</td>
          <td class="cell-nowrap">
            <UiBadge :tone="eventLevelTone(eventLevel(event.type, event.data))">
              {{ eventLevelLabel(eventLevel(event.type, event.data)) }}
            </UiBadge>
          </td>
          <td class="cell-nowrap" :title="event.type">
            <strong>{{ eventLabel(event.type, event.data) }}</strong>
          </td>
          <td>
            <details>
              <summary>{{ eventSummary(event) }}</summary>
              <UiPre :value="event.data" />
            </details>
          </td>
        </tr>
      </UiTable>
    </UiCard>
  </PageShell>
</template>
