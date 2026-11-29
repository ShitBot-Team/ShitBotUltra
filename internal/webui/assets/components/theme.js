import { reactive } from '../shared/vue.js';

// Only presentation preferences are persisted; authentication stays in memory.
export function useTheme() {
  const state = reactive({ value: 'light' });
  try {
    state.value = localStorage.getItem('sbu.theme') === 'dark' ? 'dark' : 'light';
  } catch { /* presentation still works when storage is unavailable */ }
  document.documentElement.dataset.theme = state.value;
  function toggle() {
    state.value = state.value === 'dark' ? 'light' : 'dark';
    document.documentElement.dataset.theme = state.value;
    try {
      localStorage.setItem('sbu.theme', state.value);
    } catch { /* keep the current preference for this page */ }
  }
  return { state, toggle };
}
