<script setup lang="ts">
const props = withDefaults(
  defineProps<{
    label: string;
    modelValue: string | number | undefined;
    type?: string;
    placeholder?: string;
    readonly?: boolean;
    disabled?: boolean;
    required?: boolean;
    id?: string;
    autofocus?: boolean;
    maxLength?: number;
    inputMode?: 'none' | 'text' | 'tel' | 'url' | 'email' | 'numeric' | 'decimal' | 'search';
    pattern?: string;
    min?: number | string;
    max?: number | string;
    step?: number | string;
    autocomplete?: string;
    hint?: string;
  }>(),
  {
    type: 'text',
    placeholder: '',
  }
);

const emit = defineEmits<{
  'update:modelValue': [value: string | number];
}>();

function onInput(event: Event) {
  const target = event.target as HTMLInputElement;
  if (props.type === 'number') {
    emit('update:modelValue', target.value === '' ? '' : Number(target.value));
  } else {
    emit('update:modelValue', target.value);
  }
}
</script>

<template>
  <label class="field">
    <span>{{ label }}</span>
    <div v-if="$slots.append" class="field-control-row">
      <input
        :id="id"
        :type="type"
        :value="modelValue ?? ''"
        :placeholder="placeholder"
        :readonly="readonly"
        :disabled="disabled"
        :required="required"
        :autofocus="autofocus"
        :maxlength="maxLength"
        :inputmode="inputMode"
        :pattern="pattern"
        :min="min"
        :max="max"
        :step="step"
        :autocomplete="autocomplete || (type === 'password' ? 'new-password' : 'off')"
        @input="onInput"
      >
      <slot name="append" />
    </div>
    <input
      v-else
      :id="id"
      :type="type"
      :value="modelValue ?? ''"
      :placeholder="placeholder"
      :readonly="readonly"
      :disabled="disabled"
      :required="required"
      :autofocus="autofocus"
      :maxlength="maxLength"
      :inputmode="inputMode"
      :pattern="pattern"
      :min="min"
      :max="max"
      :step="step"
      :autocomplete="autocomplete || (type === 'password' ? 'new-password' : 'off')"
      @input="onInput"
    >
    <small v-if="hint">{{ hint }}</small>
  </label>
</template>
