<script setup lang="ts">
import { computed } from 'vue';
import AppIcon from './AppIcon.vue';
import UiBadge from './UiBadge.vue';
import UiModal from './UiModal.vue';
import { date } from '@/utils/format';
import type { AppContext } from '@/types/api';

const props = defineProps<{
  context: AppContext;
}>();

const emit = defineEmits<{
  logout: [];
}>();

const ws = computed(() => props.context.state.ws);

const initialConnecting = computed(() => ws.value.phase === 'connecting' && ws.value.attempt === 0);

const modalTitle = computed(() =>
  initialConnecting.value ? '正在连接 WebSocket…' : 'WebSocket 连接已断开'
);

const modalSubtitle = computed(() =>
  initialConnecting.value
    ? '正在建立与 Core 的实时 WebSocket 连接，请稍候。'
    : '正在自动尝试重新建立与 Core 的实时 WebSocket 连接。'
);

const phaseBadge = computed<{ label: string; tone: 'warning' | 'danger' }>(() => {
  if (ws.value.phase === 'connecting') return { label: '连接中', tone: 'warning' };
  if (ws.value.phase === 'reconnecting') return { label: '重连中', tone: 'danger' };
  return { label: '已断开', tone: 'danger' };
});

const retryStatusText = computed(() => {
  if (ws.value.phase === 'connecting') return '正在尝试连接…';
  if (ws.value.phase === 'reconnecting' && ws.value.nextRetrySeconds > 0) {
    return `${ws.value.nextRetrySeconds} 秒后自动重连`;
  }
  return '准备重新连接…';
});
</script>

<template>
  <UiModal
    :title="modalTitle"
    :subtitle="modalSubtitle"
    size="sm"
    @close="context.dismissWsModal()"
  >
    <div class="ws-status-card">
      <div class="ws-status-head">
        <span class="ws-status-title">
          <AppIcon name="alert" :size="16" />
          <strong>实时事件通道中断</strong>
        </span>
        <UiBadge :tone="phaseBadge.tone">{{ phaseBadge.label }}</UiBadge>
      </div>

      <p class="ws-status-reason">
        {{ ws.reason || '与 Core 的实时通道已中断' }}
      </p>

      <dl class="detail-list ws-status-meta">
        <dt>重试进度</dt>
        <dd>
          {{ ws.attempt > 0 ? `第 ${ws.attempt} 次重试` : '首次重连' }} · {{ retryStatusText }}
        </dd>
        <template v-if="ws.lastConnectedAt">
          <dt>上次连接</dt>
          <dd>{{ date(ws.lastConnectedAt) }}</dd>
        </template>
      </dl>
    </div>

    <template #footer>
      <div class="ws-modal-footer-split">
        <button type="button" class="danger" @click="emit('logout')">
          <AppIcon name="logout" :size="15" />
          返回登录
        </button>
        <div class="ws-modal-footer-actions">
          <button type="button" @click="context.dismissWsModal()">
            收起到顶栏
          </button>
          <button
            type="button"
            class="primary"
            :disabled="ws.phase === 'connecting' && ws.attempt === 0"
            @click="context.reconnectNow()"
          >
            <AppIcon name="refresh" :size="15" />
            立即重连
          </button>
        </div>
      </div>
    </template>
  </UiModal>
</template>
