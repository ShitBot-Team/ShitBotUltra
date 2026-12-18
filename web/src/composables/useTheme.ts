import { reactive } from 'vue';

// Only presentation preferences are persisted; authentication stays in memory.
const state = reactive<{ value: 'light' | 'dark'; blur: number }>({
  value: 'light',
  blur: 14,
});

function clampBlur(raw: unknown): number {
  const num = Number(raw);
  if (!Number.isFinite(num)) return 14;
  return Math.max(0, Math.min(32, Math.round(num / 2) * 2));
}

try {
  state.value = localStorage.getItem('sbu.theme') === 'dark' ? 'dark' : 'light';
  const storedBlur = localStorage.getItem('sbu.blur');
  if (storedBlur !== null) {
    state.blur = clampBlur(storedBlur);
  }
} catch {
  /* presentation still works when storage is unavailable */
}

if (typeof document !== 'undefined') {
  document.documentElement.dataset.theme = state.value;
  document.documentElement.dataset.blur = String(state.blur);
}

export function useTheme() {
  function setTheme(next: 'light' | 'dark') {
    state.value = next;
    if (typeof document !== 'undefined') {
      document.documentElement.dataset.theme = state.value;
    }
    try {
      localStorage.setItem('sbu.theme', state.value);
    } catch {
      /* keep the current preference for this page */
    }
  }

  function toggle() {
    setTheme(state.value === 'dark' ? 'light' : 'dark');
  }

  function setBlur(value: number) {
    state.blur = clampBlur(value);
    if (typeof document !== 'undefined') {
      document.documentElement.dataset.blur = String(state.blur);
    }
    try {
      localStorage.setItem('sbu.blur', String(state.blur));
    } catch {
      /* keep the current preference for this page */
    }
  }

  return { state, toggle, setTheme, setBlur };
}
