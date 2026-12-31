import { ref } from 'vue';

export interface ConfirmOptions {
  title: string;
  message: string;
  confirmLabel?: string;
  cancelLabel?: string;
  danger?: boolean;
}

interface ConfirmRequest extends ConfirmOptions {
  resolve: (accepted: boolean) => void;
}

const current = ref<ConfirmRequest | null>(null);

export function useConfirmState() {
  return current;
}

export function askConfirm(options: ConfirmOptions | string): Promise<boolean> {
  const normalized: ConfirmOptions =
    typeof options === 'string'
      ? { title: '请确认操作', message: options }
      : options;

  if (current.value) {
    current.value.resolve(false);
    current.value = null;
  }

  return new Promise<boolean>(resolve => {
    current.value = { ...normalized, resolve };
  });
}

export function resolveConfirm(accepted: boolean): void {
  const active = current.value;
  current.value = null;
  active?.resolve(accepted);
}
