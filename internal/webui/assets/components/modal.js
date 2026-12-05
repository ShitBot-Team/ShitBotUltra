import { h } from '../shared/vue.js';
import { icon } from './icon.js';

export function modal({
  title,
  subtitle = '',
  size = '',
  dismissible = true,
  busy = false,
  error = '',
  onClose,
  body = [],
  footer = []
}) {
  const tryClose = () => {
    if (dismissible && !busy) onClose?.();
  };
  return h(
    'div',
    {
      class: 'modal-backdrop',
      role: 'dialog',
      'aria-modal': 'true',
      'aria-label': title,
      onClick: event => {
        if (event.target === event.currentTarget) tryClose();
      },
      onKeydown: event => {
        if (event.key === 'Escape') {
          event.stopPropagation();
          tryClose();
        }
      }
    },
    [
      h('div', { class: ['modal-dialog', size ? 'modal-' + size : ''] }, [
        h('div', { class: 'modal-header' }, [
          h('div', { class: 'modal-title' }, [
            h('h2', title),
            subtitle ? h('p', { class: 'muted' }, subtitle) : null
          ]),
          dismissible
            ? h('button', {
              type: 'button',
              class: 'icon-button modal-close',
              title: '关闭',
              'aria-label': '关闭',
              disabled: busy,
              onClick: tryClose
            }, icon('close'))
            : null
        ]),
        h('div', { class: 'modal-body' }, [
          error ? h('p', { class: 'notice error', role: 'alert' }, error) : null,
          ...body
        ]),
        footer.length ? h('div', { class: 'modal-footer' }, footer) : null
      ])
    ]
  );
}
