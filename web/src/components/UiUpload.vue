<script setup lang="ts">
import { ref } from 'vue';
import AppIcon from './AppIcon.vue';

const props = defineProps<{
  label: string;
  accept?: string;
  multiple?: boolean;
  disabled?: boolean;
}>();

const emit = defineEmits<{
  select: [files: File[]];
}>();

const inputRef = ref<HTMLInputElement | null>(null);

function triggerPick() {
  if (!props.disabled) inputRef.value?.click();
}

function onChange(event: Event) {
  const input = event.target as HTMLInputElement;
  const files = Array.from(input.files || []);
  input.value = '';
  if (files.length) emit('select', files);
}
</script>

<template>
  <div class="upload">
    <div class="upload-copy">
      <strong>{{ label }}</strong>
      <span v-if="accept" class="muted">支持格式：{{ accept }}</span>
    </div>
    <button type="button" :disabled="disabled" @click="triggerPick">
      <AppIcon name="upload" :size="15" />
      选择本地文件
    </button>
    <input
      ref="inputRef"
      class="sr-only-input"
      type="file"
      :accept="accept"
      :multiple="multiple"
      :disabled="disabled"
      @change="onChange"
    >
  </div>
</template>
