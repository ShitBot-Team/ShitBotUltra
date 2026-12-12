<script setup lang="ts">
defineProps<{
  label: string;
  modelValue: boolean | undefined;
  disabled?: boolean;
}>();

const emit = defineEmits<{
  'update:modelValue': [value: boolean];
}>();

function onChange(event: Event) {
  emit('update:modelValue', (event.target as HTMLInputElement).checked);
}
</script>

<template>
  <label class="check">
    <input
      type="checkbox"
      :checked="!!modelValue"
      :disabled="disabled"
      @change="onChange"
    >
    <span>{{ label }}</span>
  </label>
</template>
