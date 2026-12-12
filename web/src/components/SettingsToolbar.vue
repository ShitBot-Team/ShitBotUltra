<script setup lang="ts">
import UiBadge from './UiBadge.vue';
import { downloadJSON } from '@/utils/format';

defineProps<{
  section: string;
  revision: string;
  dirty: boolean;
  draft: unknown;
}>();

const emit = defineEmits<{
  save: [];
  reload: [];
}>();
</script>

<template>
  <div class="actions">
    <button
      type="button"
      class="primary"
      :disabled="!revision || !dirty"
      @click="emit('save')"
    >
      保存此分区
    </button>
    <button type="button" @click="emit('reload')">重新读取</button>
    <button
      type="button"
      :disabled="draft === null || draft === undefined"
      @click="downloadJSON(`${section}-draft.json`, draft)"
    >
      导出草稿
    </button>
    <UiBadge v-if="dirty" tone="warning">有未保存的修改</UiBadge>
    <UiBadge v-else>已与文件同步</UiBadge>
    <p class="muted">保存时校验引用关系并备份；运行中的连接保持到重启。</p>
  </div>
</template>
