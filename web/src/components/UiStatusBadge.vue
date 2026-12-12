<script setup lang="ts">
import { computed } from 'vue';
import UiBadge from './UiBadge.vue';

const props = defineProps<{
  value?: string;
}>();

type Tone = '' | 'success' | 'warning' | 'danger';

const statuses: Record<string, [string, Tone]> = {
  running: ['运行中', 'success'],
  connected: ['已连接', 'success'],
  online: ['在线', 'success'],
  ready: ['已就绪', 'success'],
  enabled: ['已启用', 'success'],
  starting: ['启动中', 'warning'],
  connecting: ['连接中', 'warning'],
  reconnecting: ['重连中', 'warning'],
  stopping: ['停止中', 'warning'],
  failed: ['异常', 'danger'],
  error: ['异常', 'danger'],
  stopped: ['已停止', ''],
  offline: ['离线', ''],
  disconnected: ['已断开', ''],
  disabled: ['已停用', ''],
  new: ['等待启动', ''],
};

const resolved = computed<[string, Tone]>(() => {
  if (!props.value) return ['未知状态', ''];
  return statuses[props.value] || [props.value, ''];
});
</script>

<template>
  <UiBadge :tone="resolved[1]">{{ resolved[0] }}</UiBadge>
</template>
