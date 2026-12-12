<script setup lang="ts">
export interface SelectItem {
  value?: string;
  id?: string;
  label?: string;
  disabled?: boolean;
}

withDefaults(
  defineProps<{
    label: string;
    modelValue: string | undefined;
    items: SelectItem[];
    placeholder?: string;
    disabled?: boolean;
    hint?: string;
  }>(),
  {
    placeholder: '请选择',
  }
);

const emit = defineEmits<{
  'update:modelValue': [value: string];
}>();

function onChange(event: Event) {
  emit('update:modelValue', (event.target as HTMLSelectElement).value);
}
</script>

<template>
  <label class="field">
    <span>{{ label }}</span>
    <select :value="modelValue ?? ''" :disabled="disabled" @change="onChange">
      <option value="">{{ placeholder }}</option>
      <option
        v-for="item in items"
        :key="item.value ?? item.id"
        :value="item.value ?? item.id"
        :disabled="!!item.disabled"
      >
        {{ item.label ?? item.id ?? item.value }}
      </option>
    </select>
    <small v-if="hint">{{ hint }}</small>
  </label>
</template>
