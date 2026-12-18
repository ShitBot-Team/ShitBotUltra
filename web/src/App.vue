<script setup lang="ts">
import { onMounted } from 'vue';
import AppShell from './app/AppShell.vue';
import LoginView from './app/LoginView.vue';
import { createSession } from './composables/useSession';

const session = createSession();

onMounted(() => {
  void session.autoConnectLocalhost();
});
</script>

<template>
  <AppShell v-if="session.state.authenticated" :context="session" />
  <div v-else-if="session.state.autoConnecting" class="boot-message" role="status">
    正在免密连接本机 Core 实例…
  </div>
  <LoginView v-else :context="session" />
</template>
