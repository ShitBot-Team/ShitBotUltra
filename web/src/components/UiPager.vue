<script setup lang="ts">
import { computed } from 'vue';

const props = withDefaults(
  defineProps<{
    offset: number;
    length: number;
    disabled?: boolean;
    pageSize?: number;
  }>(),
  { pageSize: 100 }
);

const emit = defineEmits<{
  change: [nextOffset: number];
}>();

const pageNumber = computed(() => Math.floor(props.offset / props.pageSize) + 1);
</script>

<template>
  <div class="actions">
    <button
      type="button"
      :disabled="disabled || offset === 0"
      @click="emit('change', Math.max(0, offset - pageSize))"
    >
      上一页
    </button>
    <p class="muted">第 {{ pageNumber }} 页</p>
    <button
      type="button"
      :disabled="disabled || length < pageSize"
      @click="emit('change', offset + pageSize)"
    >
      下一页
    </button>
  </div>
</template>
