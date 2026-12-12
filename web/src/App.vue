<script setup lang="ts">
import AppShell from './app/AppShell.vue';
import LoginView from './app/LoginView.vue';
import { createSession } from './composables/useSession';

const session = createSession();
</script>

<template>
  <AppShell v-if="session.state.authenticated" :context="session" />
  <LoginView v-else :context="session" />
</template>
