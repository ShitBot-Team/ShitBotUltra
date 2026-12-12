<script setup lang="ts">
import { computed } from 'vue';
import { json } from '@/utils/format';

const props = defineProps<{
  value: unknown;
}>();

const formatted = computed(() =>
  typeof props.value === 'string' ? props.value : json(props.value)
);
</script>

<template>
  <pre class="output">{{ formatted }}</pre>
</template>
