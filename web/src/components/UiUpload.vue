<script setup lang="ts">
defineProps<{
  label: string;
  accept?: string;
  multiple?: boolean;
  disabled?: boolean;
}>();

const emit = defineEmits<{
  select: [files: File[]];
}>();

function onChange(event: Event) {
  const input = event.target as HTMLInputElement;
  const files = Array.from(input.files || []);
  input.value = '';
  if (files.length) emit('select', files);
}
</script>

<template>
  <label class="upload">
    <strong>{{ label }}</strong>
    <span>选择本地文件</span>
    <input
      type="file"
      :accept="accept"
      :multiple="multiple"
      :disabled="disabled"
      @change="onChange"
    >
  </label>
</template>
