<script setup lang="ts">
defineProps<{
  title: string;
  subtitle?: string;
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
  <label :class="['switch-row', disabled && 'disabled']">
    <div class="switch-copy">
      <strong>{{ title }}</strong>
      <small v-if="subtitle">{{ subtitle }}</small>
    </div>
    <span class="switch-pill">
      <input
        type="checkbox"
        role="switch"
        :checked="!!modelValue"
        :disabled="disabled"
        @change="onChange"
      >
      <span class="switch-track" aria-hidden="true" />
    </span>
  </label>
</template>
