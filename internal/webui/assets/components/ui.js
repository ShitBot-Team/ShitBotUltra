import { h, ref } from '../shared/vue.js';
import { json } from '../shared/format.js';
import { icon } from './icon.js';

export const help = text => h('p', { class: 'muted' }, text);

export const row = children => h('div', { class: 'actions' }, children);

export const grid = children => h('div', { class: 'form-grid' }, children);

export const section = (title, children, subtitle) => h('section', { class: 'card' }, [
  h('div', { class: 'card-heading' }, [h('h2', title), subtitle ? help(subtitle) : null]),
  ...children
]);

export const pre = value => h('pre', { class: 'output' }, typeof value === 'string' ? value : json(value));

export const badge = (label, tone = '') => h('span', { class: ['badge', tone] }, label);

export const empty = (title, text, action) => h('div', { class: 'empty-state' }, [
  h('span', { class: 'empty-state-icon' }, icon('box')),
  h('strong', title),
  text ? help(text) : null,
  action || null
]);

const statuses = {
  running: ['运行中', 'success'], connected: ['已连接', 'success'], online: ['在线', 'success'],
  ready: ['已就绪', 'success'], enabled: ['已启用', 'success'],
  starting: ['启动中', 'warning'], connecting: ['连接中', 'warning'], reconnecting: ['重连中', 'warning'],
  stopping: ['停止中', 'warning'], failed: ['异常', 'danger'], error: ['异常', 'danger'],
  stopped: ['已停止', ''], offline: ['离线', ''], disconnected: ['已断开', ''], disabled: ['已停用', ''],
  new: ['等待启动', '']
};

export const statusBadge = value => {
  const [label, tone] = statuses[value] || [value || '未知状态', ''];
  return badge(label, tone);
};

export function field(label, value, change, options = {}) {
  return h(
    'label',
    { class: 'field' },
    [
      h('span', label),
      h(
        'input',
        {
          type: options.type || 'text',
          value,
          placeholder: options.placeholder || '',
          readonly: !!options.readonly,
          disabled: !!options.disabled,
          required: !!options.required,
          id: options.id,
          autofocus: !!options.autofocus,
          maxlength: options.maxLength,
          inputmode: options.inputMode,
          pattern: options.pattern,
          min: options.min,
          max: options.max,
          step: options.step,
          autocomplete: options.autocomplete || (options.type === 'password' ? 'new-password' : 'off'),
          onInput: event => change(options.type === 'number' ? (event.target.value === '' ? '' : Number(event.target.value)) : event.target.value)
        }
      ),
      options.hint ? h('small', options.hint) : null
    ]
  );
}

const SecretField = {
  props: ['label', 'modelValue', 'onUpdate', 'options'],
  setup(props) {
    const visible = ref(false);
    return () => {
      const opts = props.options || {};
      const readonly = !!opts.readonly;
      return h('div', { class: 'field' }, [
        h('span', props.label),
        h('div', { class: 'secret-control' }, [
          h('input', {
            type: visible.value || readonly ? 'text' : 'password',
            value: props.modelValue,
            placeholder: opts.placeholder || '',
            readonly,
            disabled: !!opts.disabled,
            required: !!opts.required,
            id: opts.id,
            autocomplete: opts.autocomplete || 'new-password',
            onInput: event => props.onUpdate(event.target.value)
          }),
          !readonly ? h('button', {
            type: 'button',
            class: 'secret-toggle',
            title: visible.value ? '隐藏内容' : '显示内容',
            'aria-label': visible.value ? '隐藏内容' : '显示内容',
            'aria-pressed': visible.value,
            disabled: !!opts.disabled,
            onClick: () => visible.value = !visible.value
          }, icon(visible.value ? 'eyeOff' : 'eye')) : null
        ]),
        opts.hint ? h('small', opts.hint) : null
      ]);
    };
  }
};

export function secretField(label, value, change, options = {}) {
  return h(SecretField, { label, modelValue: value, onUpdate: change, options });
}

export function switchRow(title, subtitle, value, change, disabled = false) {
  return h('label', { class: ['switch-row', disabled && 'disabled'] }, [
    h('div', { class: 'switch-copy' }, [
      h('strong', title),
      subtitle ? h('small', subtitle) : null
    ]),
    h('span', { class: 'switch-pill' }, [
      h('input', {
        type: 'checkbox',
        role: 'switch',
        checked: !!value,
        disabled,
        onChange: event => change(event.target.checked)
      }),
      h('span', { class: 'switch-track', 'aria-hidden': 'true' })
    ])
  ]);
}

export function banner(tone, title, description, action = null) {
  return h('div', { class: ['banner', tone], role: tone === 'danger' ? 'alert' : 'status' }, [
    h('span', { class: 'banner-icon', 'aria-hidden': 'true' }, icon(tone === 'success' ? 'check' : tone === 'warning' || tone === 'danger' ? 'alert' : 'info')),
    h('div', { class: 'banner-copy' }, [
      h('strong', title),
      description ? h('p', { class: 'muted' }, description) : null
    ]),
    action ? h('div', { class: 'banner-action' }, [action]) : null
  ]);
}

export function area(label, value, change, lines = 8) {
  return h('label', { class: 'field' }, [
      h('span', label),
      h('textarea', {
        value,
        rows: lines,
        spellcheck: false,
        onInput: event => change(event.target.value)
      })
  ]);
}

export function select(label, value, items, change, placeholder = '请选择') {
  return h(
    'label',
    { class: 'field' },
    [
      h('span', label),
      h(
        'select',
        {
        value, onChange: event => change(event.target.value)
        },
        [
          h('option', { value: '' }, placeholder),
          ...items.map(item => h('option', {
          key: item.value ?? item.id, value: item.value ?? item.id, disabled: !!item.disabled
          }, item.label ?? item.id))
        ]
      )
    ]
  );
}

export function check(label, value, change, disabled = false) {
  return h(
    'label',
    { class: 'check' },
    [
      h('input', {
        type: 'checkbox',
        checked: value,
        disabled,
        onChange: event => change(event.target.checked)
      }),
      h('span', label)
    ]
  );
}

export function choices(label, values, items, change) {
  return h(
    'div',
    { class: 'field' },
    [
      h('span', label),
      h(
        'div',
        { class: 'choice-list' },
        items.map(item => {
          const id = item.value ?? item.id;
          return check(item.label ?? id, (values || []).includes(id), checked => change(checked ? [...(values || []), id] : values.filter(v => v !== id)));
        })
      )
    ]
  );
}

export function table(headers, rows, noData = '暂无记录', options = {}) {
  return h(
    'div',
    { class: 'table-wrap' },
    [
      h(
        'table',
        [
          h('thead', [h('tr', headers.map(label => h('th', { scope: 'col' }, label)))]),
          h(
            'tbody',
            rows.length ? rows.map((cells, index) => h('tr', { key: options.rowKeys?.[index] ?? index, class: options.rowClass?.(index) }, cells.map(value => h('td', value ?? '—'))))
            : [h('tr', [h('td', { colspan: headers.length, class: 'empty' }, noData)])]
          )
        ]
      )
    ]
  );
}

export function controls(task, run) {
  function button(label, action, options = {}) {
    return h(
      'button',
      {
        type: 'button',
        class: [options.danger ? 'danger' : options.primary ? 'primary' : '', options.class],
        disabled: task.busy || !!options.disabled,
        onClick: () => run(action),
        title: options.title
      },
      label
    );
  }
  function upload(label, accept, multiple, action) {
    return h(
      'label',
      { class: 'upload' },
      [
        h('strong', label),
        h('span', '选择本地文件'),
        h(
          'input',
          {
            type: 'file',
            accept,
            multiple,
            disabled: task.busy,
            onChange: event => {
              const files = Array.from(event.target.files || []);
              event.target.value = '';
              if (files.length) run(() => action(files));
            }
          }
        )
      ]
    );
  }
  function pager(offset, length, change) {
    return row([
      button('上一页', () => change(Math.max(0, offset - 100)), { disabled: offset === 0 }),
      help('第 ' + (Math.floor(offset / 100) + 1) + ' 页'),
      button('下一页', () => change(offset + 100), { disabled: length < 100 })
    ]);
  }
  return { button, upload, pager };
}
