<script setup lang="ts">
import { computed, reactive } from 'vue';
import NetworkPicker from '@/components/NetworkPicker.vue';
import PageShell from '@/components/PageShell.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCard from '@/components/UiCard.vue';
import UiCheckbox from '@/components/UiCheckbox.vue';
import UiEmpty from '@/components/UiEmpty.vue';
import UiField from '@/components/UiField.vue';
import UiPager from '@/components/UiPager.vue';
import UiSelect from '@/components/UiSelect.vue';
import UiTable from '@/components/UiTable.vue';
import UiUpload from '@/components/UiUpload.vue';
import { usePage } from '@/composables/usePage';
import { askConfirm } from '@/composables/useConfirm';
import { date, downloadJSON } from '@/utils/format';
import {
  importsAPI,
  type ImportPreviewRequest,
  type ImportReportData,
  type ImportReportRow,
  type ImportRowStatus,
  type ImportSourceUpload,
} from './api';
import type { AppContext, NodeConnection } from '@/types/api';

const props = defineProps<{
  context: AppContext;
}>();

interface ImportSourceEntry extends ImportSourceUpload {
  label: string;
  network_id: string;
  selected: boolean;
}

const statuses: Record<'all' | ImportRowStatus, string> = {
  all: '全部记录',
  add: '准备新增',
  duplicate: '重复记录',
  conflict: '冲突记录',
  excluded: '已排除',
};

const statusItems = Object.entries(statuses).map(([value, label]) => ({ value, label }));

const s = reactive<{
  sources: ImportSourceEntry[];
  report: ImportReportData | null;
  reportPage: number;
  reportFilter: 'all' | ImportRowStatus;
  reportFingerprint: string;
  excluded: Set<string>;
  reportID: string;
  includeStats: boolean;
  includeInventories: boolean;
  targetServerID: string;
  nodes: NodeConnection[];
}>({
  sources: [],
  report: null,
  reportPage: 0,
  reportFilter: 'all',
  reportFingerprint: '',
  excluded: new Set<string>(),
  reportID: '',
  includeStats: false,
  includeInventories: false,
  targetServerID: '',
  nodes: [],
});

const view = usePage(props.context, {
  load: loadSources,
  dirty: () =>
    s.sources.some(item => item.selected) &&
    (!s.report?.committed_at || s.reportFingerprint !== JSON.stringify(importRequest())),
});
const api = importsAPI(view.signal);

const networkItems = computed(() =>
  props.context.state.networks.map(network => ({ id: network.id, label: network.id }))
);

const selectedSources = computed(() => s.sources.filter(item => item.selected));

const validSources = computed(
  () =>
    selectedSources.value.length > 0 &&
    selectedSources.value.length <= 8 &&
    selectedSources.value.every(item =>
      props.context.state.networks.some(network => network.id === item.network_id)
    )
);

const filteredRows = computed<ImportReportRow[]>(() =>
  (s.report?.rows || []).filter(
    item => s.reportFilter === 'all' || item.status === s.reportFilter
  )
);

const pagedRows = computed<ImportReportRow[]>(() =>
  filteredRows.value.slice(s.reportPage, s.reportPage + 100)
);

const current = computed(
  () => !!s.report && s.reportFingerprint === JSON.stringify(importRequest())
);

const expired = computed(
  () =>
    !!s.report &&
    !s.report.committed_at &&
    new Date(s.report.expires_at).getTime() <= Date.now()
);

const reportSummaryText = computed(() => {
  const report = s.report;
  if (!report) return '';
  return (
    '任务 ' +
    report.id +
    ' · 新增 ' +
    report.added +
    ' · 重复 ' +
    report.duplicates +
    ' · 冲突 ' +
    report.conflicts +
    ' · 排除 ' +
    report.excluded +
    (report.stats_count ? ' · 玩家时长 ' + report.stats_count : '') +
    (report.inventories_count ? ' · 背包快照 ' + report.inventories_count : '')
  );
});

async function loadSources() {
  const previous = new Map(s.sources.map(item => [item.id, item]));
  const [result, conns] = await Promise.all([
    api.sources(),
    api.connections().catch(() => ({ nodes: [], adapters: [] })),
  ]);
  s.nodes = conns?.nodes || [];
  if (!s.targetServerID && s.nodes.length) {
    s.targetServerID = s.nodes[0].server_id || '';
  }
  s.sources = (result.items || []).map(item => ({
    ...item,
    label: previous.get(item.id)?.label || item.id,
    network_id: previous.get(item.id)?.network_id || props.context.state.network,
    selected: previous.get(item.id)?.selected || false,
  }));
}

function importRequest(): ImportPreviewRequest {
  return {
    sources: s.sources
      .filter(item => item.selected)
      .map(item => ({
        id: item.id,
        network_id: item.network_id,
        identity_mode:
          props.context.state.networks.find(n => n.id === item.network_id)?.identity_mode || '',
      })),
    exclude: Array.from(s.excluded).sort(),
    include_stats: !!s.includeStats,
    include_inventories: !!s.includeInventories,
    ...(s.includeInventories && s.targetServerID.trim()
      ? { target_server_id: s.targetServerID.trim() }
      : {}),
  };
}

function onUploadFiles(files: File[]) {
  view.run(async () => {
    if (files.length + s.sources.filter(item => item.selected).length > 8) {
      throw new Error('一次最多选择 8 个导入源，请先取消不需要的源文件。');
    }
    for (const file of files) {
      if (file.size > 64 * 1024 * 1024) {
        throw new Error(file.name + ' 超过 64 MiB');
      }
    }
    for (const file of files) {
      const item = await api.upload(file);
      const existing = s.sources.find(source => source.id === item.id);
      if (existing) {
        existing.label = file.name;
        existing.selected = true;
      } else {
        s.sources.push({
          ...item,
          label: file.name,
          network_id: props.context.state.network,
          selected: true,
        });
      }
    }
    view.notify('源文件已上传，请选择目标网络并生成预览。');
  });
}

function removeSource(item: ImportSourceEntry) {
  view.run(async () => {
    if (!(await askConfirm({
      title: '删除导入暂存副本？',
      message: `确认删除暂存副本「${item.label}」？本地原始文件不受影响。`,
      confirmLabel: '删除副本',
      cancelLabel: '保留',
      danger: true,
    }))) return;
    await api.remove(item.id);
    s.sources = s.sources.filter(source => source.id !== item.id);
    for (const id of Array.from(s.excluded)) {
      if (id.startsWith(item.id + ':')) s.excluded.delete(id);
    }
  });
}

function generatePreview() {
  view.run(async () => {
    if (!validSources.value) {
      throw new Error('请选择 1–8 个源文件，并为每个文件选择有效目标网络');
    }
    const req = importRequest();
    s.report = await api.preview(req);
    s.reportFingerprint = JSON.stringify(req);
    s.reportPage = 0;
    s.reportID = s.report.id;
  });
}

function clearExcluded() {
  view.run(() => {
    s.excluded.clear();
  });
}

function loadReport() {
  view.run(async () => {
    if (!s.reportID.trim()) throw new Error('请填写任务 ID');
    s.report = await api.report(s.reportID.trim());
    s.reportFingerprint = '';
    s.reportPage = 0;
  });
}

function downloadReport() {
  if (!s.report) return;
  const report = s.report;
  view.run(() => {
    downloadJSON('import-' + report.id + '.json', report);
  });
}

function excludeConflicts() {
  view.run(() => {
    for (const item of s.report?.rows || []) {
      if (item.status === 'conflict') s.excluded.add(item.id);
    }
    view.notify('冲突项已选为排除，请重新生成预览检查结果。');
  });
}

function onFilterChange(value: string) {
  s.reportFilter = (value || 'all') as 'all' | ImportRowStatus;
  s.reportPage = 0;
}

function toggleExcluded(id: string, checked: boolean) {
  if (checked) s.excluded.add(id);
  else s.excluded.delete(id);
}

function commitImport() {
  const report = s.report;
  if (!report) return;
  view.run(async () => {
    if (new Date(report.expires_at).getTime() <= Date.now()) {
      throw new Error('预览已过期，请重新生成');
    }
    if (
      !(await askConfirm({
        title: '提交导入预览？',
        message: `确认按当前预览新增 ${report.added} 条记录？Core 服务端会先自动备份目标数据库。`,
        confirmLabel: '确认提交',
        cancelLabel: '取消',
      }))
    ) {
      return;
    }
    s.report = await api.commit(report.id);
    view.notify('导入已提交，报告包含备份位置。');
  });
}

function restoreImport() {
  const report = s.report;
  if (!report) return;
  view.run(async () => {
    if (
      !(await askConfirm({
        title: '撤销此导入任务？',
        message: '将撤销本任务新增且尚未被后续业务修改的记录；若发生冲突则整批取消。',
        confirmLabel: '确认撤销',
        cancelLabel: '取消',
        danger: true,
      }))
    ) {
      return;
    }
    s.report = await api.restore(report.id);
    view.notify('导入已撤销。');
  });
}
</script>

<template>
  <PageShell :task="view.task">
    <UiCard title="导入源文件">
      <p class="muted">
        支持旧 ShitBot schema 7 或 EasyBot SQLite 的一致性副本。单次可选择 1 至 8 个源文件；导入前必须预览，无账号白名单会保留。
      </p>
      <NetworkPicker :context="context" />
      <UiUpload
        label="上传 SQLite 副本"
        accept=".sqlite,.db"
        :multiple="true"
        :disabled="view.task.busy"
        @select="onUploadFiles"
      />

      <UiEmpty
        v-if="!s.sources.length"
        title="还没有导入源"
        text="上传一个或多个 SQLite 一致性副本，再为每个源选择目标游戏网络。"
      />

      <UiTable
        v-if="s.sources.length"
        :headers="['选择', '源文件', '大小', '目标网络', '操作']"
        :has-rows="s.sources.length > 0"
      >
        <tr v-for="item in s.sources" :key="item.id">
          <td>
            <UiCheckbox label="纳入" v-model="item.selected" />
          </td>
          <td>{{ item.label }}</td>
          <td>{{ Math.ceil(item.size / 1024) }} KiB</td>
          <td>
            <UiSelect label="目标" v-model="item.network_id" :items="networkItems" />
          </td>
          <td>
            <button type="button" class="danger" @click="removeSource(item)">删除副本</button>
          </td>
        </tr>
      </UiTable>

      <div class="form-grid">
        <UiCheckbox
          label="同时迁移玩家累计在线时长 (player_stats)"
          v-model="s.includeStats"
        />
        <UiCheckbox
          label="同时迁移历史背包快照 (inventory_snapshots)"
          v-model="s.includeInventories"
        />
      </div>

      <UiField
        v-if="s.includeInventories"
        label="目标服务器标识 (server_id)"
        v-model="s.targetServerID"
        placeholder="survival"
        hint="当旧库背包记录未包含 server_id 时统一写入此子服；不覆盖 Core 已有记录。"
      />

      <div class="actions">
        <button
          type="button"
          class="primary"
          :disabled="view.task.busy || !validSources"
          @click="generatePreview"
        >
          生成 / 更新预览
        </button>
        <button
          type="button"
          :disabled="view.task.busy || !s.excluded.size"
          @click="clearExcluded"
        >
          清空排除选择
        </button>
      </div>

      <p v-if="selectedSources.length && !validSources" class="muted">
        每个选中的源文件都需要目标网络。新增群组或网络保存后立即生效，可直接用于数据导入。
      </p>
    </UiCard>

    <UiCard title="导入报告">
      <div class="form-grid">
        <UiField label="任务 ID" v-model="s.reportID" />
      </div>

      <div class="actions">
        <button
          type="button"
          :disabled="view.task.busy || !s.reportID.trim()"
          @click="loadReport"
        >
          读取报告
        </button>
        <button
          type="button"
          :disabled="view.task.busy || !s.report"
          @click="downloadReport"
        >
          下载报告
        </button>
      </div>

      <div v-if="s.report">
        <p class="muted">{{ reportSummaryText }}</p>
        <p class="muted">
          {{
            s.report.committed_at
              ? '已提交：' + date(s.report.committed_at) + ' · 备份：' + (s.report.backup || '')
              : '预览有效期：' + date(s.report.expires_at)
          }}
        </p>

        <p v-for="(warn, idx) in s.report.warnings || []" :key="'w-' + idx" class="notice">
          {{ warn }}
        </p>
        <p v-for="(err, idx) in s.report.errors || []" :key="'e-' + idx" class="notice error">
          {{ err }}
        </p>

        <p v-if="!current && !s.report.committed_at" class="muted">
          源文件、范围或排除项已变化，请重新生成预览后提交。
        </p>
        <p v-if="expired" class="muted">此预览已过期，请重新生成预览后提交。</p>

        <div class="actions">
          <button
            type="button"
            :disabled="view.task.busy || !!s.report.committed_at || !s.report.conflicts"
            @click="excludeConflicts"
          >
            排除本报告中的冲突项
          </button>
        </div>

        <UiSelect
          label="记录状态"
          :model-value="s.reportFilter"
          :items="statusItems"
          @update:model-value="onFilterChange"
        />

        <UiTable
          :headers="['排除', '玩家', '状态', '说明', '来源']"
          :has-rows="pagedRows.length > 0"
        >
          <tr v-for="item in pagedRows" :key="item.id">
            <td>
              <UiCheckbox
                label="排除"
                :model-value="s.excluded.has(item.id)"
                :disabled="!!s.report.committed_at"
                @update:model-value="val => toggleExcluded(item.id, val)"
              />
            </td>
            <td>{{ item.record.player.name }}</td>
            <td>
              <UiBadge
                :tone="
                  item.status === 'conflict'
                    ? 'danger'
                    : item.status === 'add'
                      ? 'success'
                      : ''
                "
              >
                {{ statuses[item.status] || item.status }}
              </UiBadge>
            </td>
            <td>{{ item.reason || '—' }}</td>
            <td>{{ item.sources.join(', ') }}</td>
          </tr>
        </UiTable>

        <UiPager
          :offset="s.reportPage"
          :length="Math.max(0, Math.min(100, filteredRows.length - s.reportPage))"
          :disabled="view.task.busy"
          @change="offset => { s.reportPage = offset; }"
        />

        <div class="actions">
          <button
            type="button"
            class="primary"
            :disabled="
              view.task.busy ||
              !current ||
              !s.report.ready ||
              !!s.report.committed_at ||
              expired
            "
            @click="commitImport"
          >
            提交此预览
          </button>
          <button
            type="button"
            class="danger"
            :disabled="view.task.busy || !s.report.committed_at || !!s.report.restored_at"
            @click="restoreImport"
          >
            撤销此导入
          </button>
        </div>

        <p v-if="s.report.restored_at" class="muted">
          已撤销：{{ date(s.report.restored_at) }}
        </p>
      </div>
      <p v-else class="muted">
        预览、提交和撤销共享同一个任务 ID。保留该 ID 可在重启后查询已提交报告。
      </p>
    </UiCard>
  </PageShell>
</template>
