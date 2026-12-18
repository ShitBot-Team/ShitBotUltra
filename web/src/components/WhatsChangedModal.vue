<script setup lang="ts">
import { computed } from 'vue';
import UiBadge from './UiBadge.vue';
import UiEmpty from './UiEmpty.vue';
import UiModal from './UiModal.vue';
import { date, safeLink } from '@/utils/format';
import type { ReleaseNoteEntry } from '@/types/api';

const props = withDefaults(
  defineProps<{
    title?: string;
    subtitle?: string;
    fromVersion?: string;
    toVersion?: string;
    repository?: string;
    items: ReleaseNoteEntry[];
    loading?: boolean;
    error?: string;
    fallbackMessage?: string;
    acknowledgeLabel?: string;
    showClose?: boolean;
  }>(),
  {
    title: "What's Changed · 版本更新日志",
    subtitle: '',
    fromVersion: '',
    toVersion: '',
    repository: '',
    loading: false,
    error: '',
    fallbackMessage: '',
    acknowledgeLabel: '我知道了',
    showClose: true,
  }
);

const emit = defineEmits<{
  acknowledge: [];
  close: [];
}>();

const resolvedSubtitle = computed(() => {
  if (props.subtitle) return props.subtitle;
  if (props.fromVersion && props.toVersion) {
    return `已汇总 ${props.fromVersion} → ${props.toVersion} 之间的全部版本变更说明`;
  }
  if (props.toVersion) {
    return `当前展示截至 ${props.toVersion} 的版本更新日志`;
  }
  return '汇总展示多个版本之间的完整更新说明';
});

const rangeLabel = computed(() => {
  if (props.fromVersion && props.toVersion) {
    return `${props.fromVersion} → ${props.toVersion}`;
  }
  return props.toVersion || props.fromVersion || '最新版本';
});
</script>

<template>
  <UiModal
    :title="title"
    :subtitle="resolvedSubtitle"
    size="lg"
    :busy="loading"
    :error="error"
    @close="emit('close')"
  >
    <div class="whats-changed-summary">
      <div class="actions">
        <UiBadge tone="accent">{{ rangeLabel }}</UiBadge>
        <UiBadge>{{ items.length }} 个版本记录</UiBadge>
        <UiBadge v-if="repository">{{ repository }}</UiBadge>
      </div>
    </div>

    <p v-if="loading" class="loading" role="status">正在加载跨版本更新日志…</p>

    <div v-else-if="items.length" class="whats-changed-list">
      <article v-for="entry in items" :key="entry.version" class="changelog-entry">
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

    <UiEmpty
      v-else
      title="暂无版本更新日志明细"
      :text="fallbackMessage || '当前宿主未启用在线更新源或暂无更早版本的发行说明记录。'"
    />

    <template #footer>
      <button v-if="showClose" type="button" :disabled="loading" @click="emit('close')">
        关闭
      </button>
      <button type="button" class="primary" :disabled="loading" @click="emit('acknowledge')">
        {{ acknowledgeLabel }}
      </button>
    </template>
  </UiModal>
</template>
