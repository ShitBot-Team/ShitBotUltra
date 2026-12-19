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
import { date, downloadJSON } from '@/utils/format';
import type { AppContext, AppEvent } from '@/types/api';

const props = defineProps<{
  context: AppContext;
}>();

const view = usePage(props.context);

const state = reactive<{
  filter: string;
  type: string;
  paused: boolean;
  frozen: AppEvent[];
}>({
  filter: '',
  type: '',
  paused: false,
  frozen: [],
});

const records = computed(() => (state.paused ? state.frozen : props.context.state.events));

const typeOptions = computed(() =>
  [...new Set(records.value.map(event => event.type))].sort().map(id => ({ id }))
);

const items = computed(() => {
  const query = state.filter.toLowerCase();
  return records.value.filter(
    event =>
      (!state.type || event.type === state.type) &&
      `${event.type} ${JSON.stringify(event.data)}`.toLowerCase().includes(query)
  );
});

function eventTime(event: AppEvent): string | undefined {
  return (event as AppEvent & { time?: string }).time ?? event.at;
}

function detailSummary(data: unknown): string {
  const keys = data && typeof data === 'object' ? Object.keys(data as Record<string, unknown>) : [];
  if (keys.length) {
    return keys.slice(0, 4).join(' · ') + (keys.length > 4 ? ' …' : '');
  }
  return String(data ?? '无附加数据').slice(0, 100);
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
  });
}
</script>

<template>
  <PageShell :task="view.task">
    <UiCard title="管理事件">
      <div class="actions">
        <UiBadge :tone="state.paused ? '' : 'success'">
          {{ state.paused ? '已暂停显示' : '实时接收' }}
        </UiBadge>
        <p class="muted">
          WebSocket 实时通道：{{ context.state.streamState }} · 当前显示 {{ items.length }} 条
        </p>
      </div>

      <p class="muted">
        最多保留本次登录会话最近 100 条事件。展开摘要可查看详细数据；刷新或退出后会清空。
      </p>

      <div class="actions">
        <UiField
          label="搜索类型或内容"
          :model-value="state.filter"
          @update:model-value="value => (state.filter = String(value))"
        />
        <UiSelect
          label="事件类型"
          v-model="state.type"
          :items="typeOptions"
          placeholder="全部类型"
        />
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
          导出当前结果
        </button>
        <button
          type="button"
          :disabled="view.task.busy || !records.length"
          @click="clearRecords"
        >
          清空页面记录
        </button>
      </div>

      <UiTable
        :headers="['时间', '类型', '详细内容']"
        :has-rows="items.length > 0"
        no-data="暂时没有匹配的管理事件"
      >
        <tr v-for="(event, index) in items" :key="event.id ?? index">
          <td>{{ date(eventTime(event)) }}</td>
          <td><code>{{ event.type }}</code></td>
          <td>
            <details>
              <summary>{{ detailSummary(event.data) }}</summary>
              <UiPre :value="event.data" />
            </details>
          </td>
        </tr>
      </UiTable>
    </UiCard>
  </PageShell>
</template>
