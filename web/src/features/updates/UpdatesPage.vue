<script setup lang="ts">
import { computed, reactive } from 'vue';
import PageShell from '@/components/PageShell.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCard from '@/components/UiCard.vue';
import UiPre from '@/components/UiPre.vue';
import WhatsChangedModal from '@/components/WhatsChangedModal.vue';
import { usePage } from '@/composables/usePage';
import { askConfirm } from '@/composables/useConfirm';
import { date, safeLink } from '@/utils/format';
import { updatesAPI, type ReleaseNoteEntry } from './api';
import type { AppContext } from '@/types/api';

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

const SEMVER_PATTERN = /^v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/;

const props = defineProps<{
  context: AppContext;
}>();

const view = usePage(props.context, {
  load,
  dirty: () => false,
});

const api = updatesAPI(view.signal);

const modal = reactive<{
  open: boolean;
  loading: boolean;
  error: string;
  from: string;
  to: string;
  items: ReleaseNoteEntry[];
  fallback: string;
}>({
  open: false,
  loading: false,
  error: '',
  from: '',
  to: '',
  items: [],
  fallback: '',
});

const updateState = computed(() => props.context.state.updates);
const release = computed(() => updateState.value.release);
const locked = computed(() =>
  ['checking', 'downloading', 'handing_off', 'handed_off'].includes(updateState.value.phase || '')
);
const phaseLabel = computed(
  () => phases[updateState.value.phase || ''] || updateState.value.phase || '未启用'
);
const releaseUrl = computed(() => safeLink(release.value?.url));

const aggregatedChangelog = computed<ReleaseNoteEntry[]>(() => {
  const rel = release.value;
  if (!rel) return [];
  if (Array.isArray(rel.changelog) && rel.changelog.length > 0) {
    return rel.changelog;
  }
  if (rel.notes || rel.version) {
    return [
      {
        version: rel.version,
        name: rel.version,
        url: rel.url || '',
        notes: rel.notes || '此版本未提供更新说明。',
      },
    ];
  }
  return [];
});

async function load() {
  props.context.state.updates = await api.status();
}

function checkUpdates() {
  view.run(async () => {
    try {
      props.context.state.updates = await api.check();
    } finally {
      try {
        props.context.state.updates = await api.status();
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
    if (!(await askConfirm({
      title: `升级到 ${rel.version}？`,
      message: 'Core 服务端将先校验并备份数据，交由宿主接管升级后可能退出或重启。',
      confirmLabel: '确认升级',
      cancelLabel: '取消',
    }))) {
      return;
    }
    props.context.state.updates = await api.install(rel.version, rel.sha256);
    view.notify('更新任务已受理，请观察任务状态。');
  });
}

async function openWhatsChanged() {
  const cur = (updateState.value.current_version || props.context.state.status.version || '').trim();
  const rel = release.value;
  modal.open = true;
  modal.error = '';
  modal.fallback = '';

  if (rel && Array.isArray(rel.changelog) && rel.changelog.length > 0) {
    modal.from = cur;
    modal.to = rel.version;
    modal.items = rel.changelog;
    modal.loading = false;
    return;
  }

  const targetTo = rel?.version || (SEMVER_PATTERN.test(cur) ? cur : '');
  const targetFrom = rel && SEMVER_PATTERN.test(cur) ? cur : '';
  modal.from = targetFrom;
  modal.to = targetTo;

  if (!updateState.value.enabled || !targetTo) {
    modal.items = aggregatedChangelog.value;
    modal.fallback = '当前宿主未启用在线更新服务或版本号非语义化格式，无法拉取跨版本 Release 列表。';
    return;
  }

  modal.loading = true;
  modal.items = [];
  try {
    const res = await api.changelog(targetFrom, targetTo);
    modal.from = res.from_version || targetFrom;
    modal.to = res.to_version || targetTo;
    modal.items = Array.isArray(res.items) && res.items.length > 0 ? res.items : aggregatedChangelog.value;
  } catch (error) {
    modal.items = aggregatedChangelog.value;
    modal.error = error instanceof Error ? error.message : '拉取版本更新日志失败';
  } finally {
    modal.loading = false;
  }
}
</script>

<template>
  <PageShell :task="view.task">
    <UiCard title="Core 服务端版本更新">
      <p class="muted">
        {{
          updateState.enabled
            ? `仓库：${updateState.repository} · 当前版本：${updateState.current_version}`
            : '当前运行环境未注册自动更新功能，请按 CLI / Desktop 对应方式升级。'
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
        <button
          type="button"
          :disabled="locked"
          @click="openWhatsChanged"
        >
          查看更新日志
        </button>
      </div>

      <div v-if="release" class="form-section">
        <h3>候选版本 {{ release.version }}</h3>
        <p class="muted">
          {{ release.available ? '发现较新的可用版本。' : '当前版本无需升级。' }}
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

        <section class="whats-changed-box" aria-label="版本更新日志">
          <div class="whats-changed-head">
            <div>
              <h4>
                版本更新日志
                <span class="muted">
                  ({{ updateState.current_version || '当前版本' }} → {{ release.version }})
                </span>
              </h4>
              <p class="muted">更新前可在此一次性阅览期间所有版本的变更说明。</p>
            </div>
            <UiBadge tone="accent">{{ aggregatedChangelog.length }} 个版本</UiBadge>
          </div>
          <div class="whats-changed-list">
            <article
              v-for="entry in aggregatedChangelog"
              :key="entry.version"
              class="changelog-entry"
            >
              <header class="changelog-entry-head">
                <div class="changelog-entry-title">
                  <UiBadge tone="accent">{{ entry.version }}</UiBadge>
                  <strong v-if="entry.name && entry.name !== entry.version">{{ entry.name }}</strong>
                </div>
                <div class="changelog-entry-meta">
                  <span v-if="entry.published_at" class="muted">{{ date(entry.published_at) }}</span>
                  <a
                    v-if="safeLink(entry.url)"
                    :href="safeLink(entry.url)"
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    Release ↗
                  </a>
                </div>
              </header>
              <pre class="changelog-notes">{{ entry.notes || '此版本未提供更新说明。' }}</pre>
            </article>
          </div>
        </section>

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

    <WhatsChangedModal
      v-if="modal.open"
      :from-version="modal.from"
      :to-version="modal.to"
      :repository="updateState.repository"
      :items="modal.items"
      :loading="modal.loading"
      :error="modal.error"
      :fallback-message="modal.fallback"
      acknowledge-label="知道了"
      :show-close="true"
      @acknowledge="modal.open = false"
      @close="modal.open = false"
    />
  </PageShell>
</template>
