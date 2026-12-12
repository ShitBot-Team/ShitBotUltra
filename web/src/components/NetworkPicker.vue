<script setup lang="ts">
import { computed } from 'vue';
import UiSelect from './UiSelect.vue';
import type { AppContext } from '@/types/api';

const props = defineProps<{
  context: AppContext;
}>();

const emit = defineEmits<{
  change: [networkId: string];
}>();

const items = computed(() =>
  props.context.state.networks.map(n => ({ value: n.id, label: n.id }))
);

function onChange(value: string) {
  props.context.state.network = value;
  emit('change', value);
}
</script>

<template>
  <UiSelect
    label="游戏网络"
    :model-value="context.state.network"
    :items="items"
    @update:model-value="onChange"
  />
</template>
