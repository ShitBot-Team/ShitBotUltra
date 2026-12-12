<script setup lang="ts">
withDefaults(
  defineProps<{
    headers: string[];
    hasRows: boolean;
    noData?: string;
  }>(),
  {
    noData: '暂无记录',
  }
);
</script>

<template>
  <div class="table-wrap">
    <table>
      <thead>
        <tr>
          <th v-for="label in headers" :key="label" scope="col">{{ label }}</th>
        </tr>
      </thead>
      <tbody>
        <slot v-if="hasRows" />
        <tr v-else>
          <td :colspan="headers.length" class="empty">{{ noData }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
