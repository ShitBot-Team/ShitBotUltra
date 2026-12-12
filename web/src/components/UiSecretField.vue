<script setup lang="ts">
import { ref } from 'vue';
import AppIcon from './AppIcon.vue';

const props = withDefaults(
  defineProps<{
    label: string;
    modelValue: string | undefined;
    placeholder?: string;
    readonly?: boolean;
    disabled?: boolean;
    required?: boolean;
    id?: string;
    autocomplete?: string;
    hint?: string;
  }>(),
  {
    placeholder: '',
    autocomplete: 'new-password',
  }
);

const emit = defineEmits<{
  'update:modelValue': [value: string];
}>();

const visible = ref(false);

function onInput(event: Event) {
  emit('update:modelValue', (event.target as HTMLInputElement).value);
}
</script>

<template>
  <div class="field">
    <span>{{ label }}</span>
    <div class="secret-control">
      <input
        :id="id"
        :type="visible || readonly ? 'text' : 'password'"
        :value="modelValue ?? ''"
        :placeholder="placeholder"
        :readonly="readonly"
        :disabled="disabled"
        :required="required"
        :autocomplete="autocomplete"
        @input="onInput"
      >
      <button
        v-if="!readonly"
        type="button"
        class="secret-toggle"
        :title="visible ? '隐藏内容' : '显示内容'"
        :aria-label="visible ? '隐藏内容' : '显示内容'"
        :aria-pressed="visible"
        :disabled="disabled"
        @click="visible = !visible"
      >
        <AppIcon :name="visible ? 'eyeOff' : 'eye'" :size="16" />
      </button>
    </div>
    <small v-if="hint">{{ hint }}</small>
  </div>
</template>
