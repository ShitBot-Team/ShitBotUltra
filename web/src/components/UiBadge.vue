<script setup lang="ts">
defineProps<{
  tone?: '' | 'success' | 'warning' | 'danger' | 'error' | 'accent';
}>();
</script>

<template>
  <span :class="['badge', tone]">
    <slot />
  </span>
</template>
