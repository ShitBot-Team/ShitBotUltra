<script setup lang="ts">
import AppIcon, { type IconName } from './AppIcon.vue';

withDefaults(
  defineProps<{
    title: string;
    text?: string;
    icon?: IconName;
  }>(),
  { icon: 'box' }
);
</script>

<template>
  <div class="empty-state">
    <span class="empty-state-icon">
      <AppIcon :name="icon" />
    </span>
    <strong>{{ title }}</strong>
    <p v-if="text" class="muted">{{ text }}</p>
    <slot name="action" />
  </div>
</template>
