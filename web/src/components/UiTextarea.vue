<script setup lang="ts">
withDefaults(
  defineProps<{
    label: string;
    modelValue: string | undefined;
    rows?: number;
    placeholder?: string;
    disabled?: boolean;
    readonly?: boolean;
    hint?: string;
  }>(),
  {
    rows: 8,
  }
);

const emit = defineEmits<{
  'update:modelValue': [value: string];
}>();

function onInput(event: Event) {
  emit('update:modelValue', (event.target as HTMLTextAreaElement).value);
}
</script>

<template>
  <label class="field">
    <span>{{ label }}</span>
    <textarea
      :value="modelValue ?? ''"
      :rows="rows"
      :placeholder="placeholder"
      :disabled="disabled"
      :readonly="readonly"
      :spellcheck="false"
      @input="onInput"
    />
    <small v-if="hint">{{ hint }}</small>
  </label>
</template>
