<script setup lang="ts">
import UiCheckbox from './UiCheckbox.vue';

export interface ChoiceItem {
  value?: string;
  id?: string;
  label?: string;
}

const props = defineProps<{
  label: string;
  modelValue: string[] | undefined;
  items: ChoiceItem[];
  disabled?: boolean;
}>();

const emit = defineEmits<{
  'update:modelValue': [value: string[]];
}>();

function toggle(id: string, checked: boolean) {
  const current = props.modelValue || [];
  emit(
    'update:modelValue',
    checked ? [...current.filter(v => v !== id), id] : current.filter(v => v !== id)
  );
}
</script>

<template>
  <div class="field">
    <span>{{ label }}</span>
    <div class="choice-list">
      <UiCheckbox
        v-for="item in items"
        :key="item.value ?? item.id"
        :label="item.label ?? item.id ?? item.value ?? ''"
        :model-value="(modelValue || []).includes((item.value ?? item.id) || '')"
        :disabled="disabled"
        @update:model-value="checked => toggle((item.value ?? item.id) || '', checked)"
      />
    </div>
  </div>
</template>
