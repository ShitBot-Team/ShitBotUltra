import { reactive } from 'vue';

// Only presentation preferences are persisted; authentication stays in memory.
const state = reactive<{ value: 'light' | 'dark' }>({ value: 'light' });

try {
  state.value = localStorage.getItem('sbu.theme') === 'dark' ? 'dark' : 'light';
} catch {
  /* presentation still works when storage is unavailable */
}
if (typeof document !== 'undefined') {
  document.documentElement.dataset.theme = state.value;
}

export function useTheme() {
  function toggle() {
    state.value = state.value === 'dark' ? 'light' : 'dark';
    document.documentElement.dataset.theme = state.value;
    try {
      localStorage.setItem('sbu.theme', state.value);
    } catch {
      /* keep the current preference for this page */
    }
  }
  return { state, toggle };
}
