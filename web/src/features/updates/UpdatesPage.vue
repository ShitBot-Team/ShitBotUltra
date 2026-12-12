<script setup lang="ts">
import { computed } from 'vue';
import PageShell from '@/components/PageShell.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCard from '@/components/UiCard.vue';
import UiPre from '@/components/UiPre.vue';
import { usePage } from '@/composables/usePage';
import { date, safeLink } from '@/utils/format';
import { updatesAPI, type HostUpdateState } from './api';
import type { AppContext, UpdateState } from '@/types/api';

const phases: Record<string, string> = {
  idle: '等待检查',
  checking: '正在检查',
  available: '发现更新',
  up_to_date: '已是最新',
  downloading: '正在下载',
  handing_off: '正在交给宿主',
  handed_off: '宿主已接管',
  failed: '更新失败',
  disabled: '未启用',
};

const props = defineProps<{
  context: AppContext;
}>();

const view = usePage(props.context, {
  load,
  dirty: () => false,
});

const api = updatesAPI(view.signal);

const updateState = computed(
  () => props.context.state.updates as unknown as HostUpdateState
);
const release = computed(() => updateState.value.release);
const locked = computed(() =>
  ['checking', 'downloading', 'handing_off', 'handed_off'].includes(updateState.value.phase)
);
const phaseLabel = computed(
  () => phases[updateState.value.phase] || updateState.value.phase || '未启用'
);
const releaseUrl = computed(() => safeLink(release.value?.url));

async function load() {
  props.context.state.updates = (await api.status()) as unknown as UpdateState;
}

function checkUpdates() {
  view.run(async () => {
    try {
      props.context.state.updates = (await api.check()) as unknown as UpdateState;
    } finally {
      try {
        props.context.state.updates = (await api.status()) as unknown as UpdateState;
      } catch {
        // Preserve check failure when follow-up status check also fails.
      }
    }
  });
}

function refreshStatus() {
  view.run(load);
}

function installUpdate() {
  const rel = release.value;
  if (!rel) return;
  view.run(async () => {
    if (!confirm(`升级到 ${rel.version}？Core 将先校验并备份，宿主接管后可能退出或重启。`)) {
      return;
    }
    props.context.state.updates = (await api.install(rel.version, rel.sha256)) as unknown as UpdateState;
    view.notify('更新任务已受理，请观察任务状态。');
  });
}
</script>

<template>
  <PageShell :task="view.task">
    <UiCard title="宿主版本更新">
      <p class="muted">
        {{
          updateState.enabled
            ? `仓库：${updateState.repository} · 当前宿主版本：${updateState.current_version}`
            : '当前宿主没有注册更新功能。请由 CLI / Desktop 按其安装方式管理版本。'
        }}
      </p>
      <div class="actions">
        <UiBadge :tone="updateState.last_error ? 'danger' : ''">
          {{ phaseLabel }}
        </UiBadge>
        <p class="muted">最近检查：{{ date(updateState.checked_at) }}</p>
      </div>
      <p v-if="updateState.last_error" class="notice error" role="alert">
        最后错误：{{ updateState.last_error }}
      </p>
      <p v-if="updateState.backup" class="muted">
        数据库备份：{{ updateState.backup }}
      </p>
      <div class="actions">
        <button
          type="button"
          :disabled="!updateState.enabled || locked"
          @click="checkUpdates"
        >
          检查更新
        </button>
        <button type="button" @click="refreshStatus">刷新任务状态</button>
      </div>

      <div v-if="release">
        <h3>候选版本 {{ release.version }}</h3>
        <p class="muted">
          {{ release.available ? '有较新的宿主版本。' : '当前版本无需升级。' }}
        </p>
        <p v-if="releaseUrl">
          <a :href="releaseUrl" target="_blank" rel="noopener noreferrer">
            查看 Release 与人工下载入口
          </a>
        </p>
        <p class="muted">
          资产：{{ release.asset_name }} ·
          {{ release.size ? `${Math.ceil(release.size / 1024 / 1024)} MiB` : '无法确定' }}
        </p>
        <UiPre :value="`SHA-256: ${release.sha256 || '缺少可用摘要，禁止自动安装'}`" />
        <UiPre :value="release.notes || '此版本未提供更新说明。'" />
        <div class="actions">
          <button
            type="button"
            class="primary"
            :disabled="!updateState.can_install || !release.available || !release.sha256 || locked"
            @click="installUpdate"
          >
            下载、校验并交给宿主升级
          </button>
        </div>
      </div>

      <p v-if="updateState.phase === 'handed_off'" class="muted">
        安装资产已交给宿主，尚未确认新版本运行。请等待宿主操作完成后重新连接。
      </p>
      <p class="muted">
        自动检查不会自动安装；程序替换、协议兼容检查与失败回退由拥有当前进程的宿主执行。
      </p>
    </UiCard>
  </PageShell>
</template>
