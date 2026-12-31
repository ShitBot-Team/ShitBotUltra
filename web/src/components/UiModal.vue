<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue';
import AppIcon from './AppIcon.vue';

const props = withDefaults(
  defineProps<{
    title: string;
    subtitle?: string;
    size?: '' | 'sm' | 'lg';
    dismissible?: boolean;
    busy?: boolean;
    error?: string;
  }>(),
  {
    subtitle: '',
    size: '',
    dismissible: true,
    busy: false,
    error: '',
  }
);

const emit = defineEmits<{
  close: [];
}>();

const backdropRef = ref<HTMLElement | null>(null);

function tryClose() {
  if (props.dismissible && !props.busy) emit('close');
}

function onBackdropClick(event: MouseEvent) {
  if (event.target === event.currentTarget) tryClose();
}

function onWindowKeydown(event: KeyboardEvent) {
  if (event.key !== 'Escape') return;
  const modals = document.querySelectorAll('.modal-backdrop');
  const topModal = modals[modals.length - 1];
  if (!topModal || topModal !== backdropRef.value) return;
  event.preventDefault();
  event.stopPropagation();
  tryClose();
}

onMounted(() => {
  window.addEventListener('keydown', onWindowKeydown);
});

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onWindowKeydown);
});
</script>

<template>
  <div
    ref="backdropRef"
    class="modal-backdrop"
    role="dialog"
    aria-modal="true"
    :aria-label="title"
    @click="onBackdropClick"
  >
    <div :class="['modal-dialog', size ? 'modal-' + size : '']">
      <div class="modal-header">
        <div class="modal-title">
          <h2>{{ title }}</h2>
          <p v-if="subtitle" class="muted">{{ subtitle }}</p>
        </div>
        <button
          v-if="dismissible"
          type="button"
          class="icon-button modal-close"
          title="关闭"
          aria-label="关闭"
          :disabled="busy"
          @click="tryClose"
        >
          <AppIcon name="close" :size="18" />
        </button>
      </div>
      <div class="modal-body">
        <p v-if="error" class="notice error" role="alert">{{ error }}</p>
        <slot />
      </div>
      <div v-if="$slots.footer" class="modal-footer">
        <slot name="footer" />
      </div>
    </div>
  </div>
</template>
