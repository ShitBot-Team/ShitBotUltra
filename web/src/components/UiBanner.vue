<script setup lang="ts">
import { computed } from 'vue';
import AppIcon from './AppIcon.vue';

const props = withDefaults(
  defineProps<{
    tone?: 'info' | 'success' | 'warning' | 'danger';
    title: string;
    description?: string;
  }>(),
  { tone: 'info' }
);

const iconName = computed(() =>
  props.tone === 'success'
    ? 'check'
    : props.tone === 'warning' || props.tone === 'danger'
      ? 'alert'
      : 'info'
);
</script>

<template>
  <div :class="['banner', tone]" :role="tone === 'danger' ? 'alert' : 'status'">
    <span class="banner-icon" aria-hidden="true">
      <AppIcon :name="iconName" :size="18" />
    </span>
    <div class="banner-copy">
      <strong>{{ title }}</strong>
      <p v-if="description" class="muted">{{ description }}</p>
    </div>
    <div v-if="$slots.action" class="banner-action">
      <slot name="action" />
    </div>
  </div>
</template>
