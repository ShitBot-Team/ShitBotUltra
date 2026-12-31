<script setup lang="ts">
import UiModal from './UiModal.vue';

withDefaults(
  defineProps<{
    title: string;
    message: string;
    confirmLabel?: string;
    cancelLabel?: string;
    danger?: boolean;
    busy?: boolean;
  }>(),
  {
    confirmLabel: '确认',
    cancelLabel: '取消',
    danger: false,
    busy: false,
  }
);

const emit = defineEmits<{
  confirm: [];
  cancel: [];
}>();
</script>

<template>
  <UiModal
    :title="title"
    size="sm"
    :busy="busy"
    @close="emit('cancel')"
  >
    <p class="confirm-message">{{ message }}</p>
    <template #footer>
      <button type="button" :disabled="busy" @click="emit('cancel')">
        {{ cancelLabel }}
      </button>
      <button
        type="button"
        :class="danger ? 'danger danger-solid' : 'primary'"
        :disabled="busy"
        @click="emit('confirm')"
      >
        {{ busy ? '处理中…' : confirmLabel }}
      </button>
    </template>
  </UiModal>
</template>
