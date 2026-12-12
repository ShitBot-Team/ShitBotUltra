import { onBeforeUnmount, onMounted, reactive } from 'vue';
import type { AppContext, PageHooks } from '@/types/api';

export interface PageTaskState {
  busy: boolean;
  message: string;
  error: boolean;
  code: string;
}

export function usePage(
  context: AppContext,
  options?: {
    load?: (manual?: boolean) => Promise<unknown> | void;
    dirty?: () => boolean;
    dispose?: () => void;
  }
) {
  const controller = new AbortController();
  const task = reactive<PageTaskState>({
    busy: false,
    message: '',
    error: false,
    code: '',
  });

  function notify(message: string) {
    task.message = message;
    task.error = false;
    task.code = '';
  }

  async function run<T>(action: () => Promise<T> | T): Promise<T | undefined> {
    if (task.busy || controller.signal.aborted) return undefined;
    task.busy = true;
    task.message = '';
    task.code = '';
    try {
      return await action();
    } catch (error) {
      if (!controller.signal.aborted) {
        const err = error as { code?: string; name?: string; message?: string };
        task.error = true;
        task.code = err.code || '';
        task.message =
          err.name === 'AbortError'
            ? '请求已取消或超时。修改操作请先刷新状态，确认结果后再操作。'
            : err.message || '操作未完成';
      }
      return undefined;
    } finally {
      task.busy = false;
    }
  }

  const hooks: PageHooks = {
    refresh: () => run(() => options?.load?.(true)),
    dirty: () => task.busy || !!options?.dirty?.(),
  };

  if (options) {
    context.setHooks(hooks);
    onMounted(() => {
      if (options.load) run(() => options.load!(false));
    });
  }

  onBeforeUnmount(() => {
    controller.abort();
    if (options) {
      context.clearHooks(hooks);
      options.dispose?.();
    }
  });

  return {
    task,
    run,
    notify,
    signal: controller.signal,
    network: () => context.state.networks.find(item => item.id === context.state.network),
  };
}
