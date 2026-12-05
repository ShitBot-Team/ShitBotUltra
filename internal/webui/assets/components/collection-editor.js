import { definePage, usePage } from '../composables/page.js';
import { useSettings } from '../composables/settings.js';
import { h, reactive } from '../shared/vue.js';
import { clone } from '../shared/format.js';
import { section, table, row, help, field, badge, empty } from './ui.js';
import { modal } from './modal.js';
import { icon } from './icon.js';
import { configurationAPI } from '../features/config/api.js';

function cleanDraftRecord(record) {
  const copy = clone(record);
  delete copy._rawSecret;
  delete copy._generateSecret;
  delete copy._secretPreview;
  return copy;
}

async function resolveInlineSecret(api, record, fallbackPrefix) {
  if (!record._generateSecret && !record._rawSecret) return cleanDraftRecord(record);
  const raw = record._generateSecret ? '' : String(record._rawSecret || '').trim();
  if (!record._generateSecret && (raw.length < 32 || raw.length > 4096 || /[\r\n\0]/.test(raw))) {
    throw new Error('自定义密钥内容须为 32–4096 个字符，不能包含换行；也可留空使用随机生成，或直接填写 file:/env: 引用');
  }
  let base = String(record.id || fallbackPrefix || 'secret').replace(/[^A-Za-z0-9_.-]/g, '-').replace(/^\.+|\.+$/g, '');
  if (!base || /^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])$/i.test(base.split('.')[0])) base = fallbackPrefix + '-secret';
  const candidate = base.slice(0, 56) + '.token';
  let result;
  try {
    result = await api.secret(candidate, raw);
  } catch (error) {
    if (error.code !== 'REVISION_CONFLICT') throw error;
    const alt = `${base.slice(0, 44)}-${Date.now().toString(36)}.token`;
    result = await api.secret(alt, raw);
  }
  const clean = cleanDraftRecord(record);
  clean.token = result.reference;
  return clean;
}

export function collectionPage(definitionOrFactory) {
  return definePage(context => {
    const view = usePage(context);
    const configApi = configurationAPI(view.signal);
    const definition = typeof definitionOrFactory === 'function'
      ? definitionOrFactory(context, view)
      : definitionOrFactory;
    const settings = useSettings(context, view, definition.section, {
      validate: definition.validate,
      onLoad: definition.load
    });
    const s = settings.state;
    const local = reactive({ search: '', modal: null });

    function openCreate() {
      const candidate = { ...s.config, [definition.section]: s.draft };
      local.modal = {
        mode: 'create',
        index: -1,
        persisted: false,
        draft: clone(definition.create(candidate, context)),
        busy: false,
        error: ''
      };
    }

    function openEdit(index) {
      local.modal = {
        mode: 'edit',
        index,
        persisted: !!s.persisted[index],
        draft: clone(s.draft[index]),
        busy: false,
        error: ''
      };
    }

    async function commitModal(persistNow) {
      const dlg = local.modal;
      if (!dlg || dlg.busy) return;
      dlg.busy = true;
      dlg.error = '';
      const prevDraft = clone(s.draft);
      const prevPersisted = [...s.persisted];
      try {
        const prepared = await resolveInlineSecret(configApi, dlg.draft, definition.section);
        const nextDraft = clone(s.draft);
        const nextPersisted = [...s.persisted];
        if (dlg.mode === 'create') {
          nextDraft.push(prepared);
          nextPersisted.push(false);
        } else {
          nextDraft[dlg.index] = prepared;
        }
        await definition.validate?.(nextDraft, s.config);
        s.draft = nextDraft;
        s.persisted = nextPersisted;
        if (persistNow) {
          await settings.save();
          if (definition.load) await definition.load(s.config);
        } else {
          view.notify(`已将 ${definition.singular} 暂存到草稿，点击上方“保存此分区”后生效。`);
        }
        local.modal = null;
      } catch (error) {
        s.draft = prevDraft;
        s.persisted = prevPersisted;
        dlg.error = error.message || '保存失败，请检查表单内容';
      } finally {
        if (local.modal === dlg) dlg.busy = false;
      }
    }

    return {
      view,
      load: settings.load,
      dirty: () => settings.dirty(),
      render() {
        if (s.draft === null) return [help('正在读取配置…')];
        const query = local.search.trim().toLocaleLowerCase();
        const items = s.draft.map((record, index) => ({ record, index })).filter(({ record }) => !query || JSON.stringify(record).toLocaleLowerCase().includes(query));
        const dlg = local.modal;
        const modalHelpers = {
          setType: next => {
            if (dlg) dlg.error = '';
            return next;
          }
        };
        return [
          section(definition.title, [
            help(definition.hint),
            h('div', { class: 'panel-toolbar' }, [
              field('搜索' + definition.singular, local.search, value => local.search = value, { type: 'search', placeholder: '按名称、ID 或配置内容搜索' }),
              row([
                h('span', { class: 'panel-meta' }, query ? items.length + ' / ' + s.draft.length + ' 条记录' : '共 ' + s.draft.length + ' 条记录'),
                view.button([icon('add'), '新建' + definition.singular], openCreate, { primary: true })
              ])
            ]),
            settings.dirty() ? h('div', { class: 'collection-toolbar' }, settings.toolbar()) : null,
            s.draft.length ? table(
              [...definition.headers, '操作'],
              items.map(({ record, index }) => [
                ...definition.cells(record, context),
                row([
                  view.button('编辑', () => openEdit(index)),
                  view.button('移除', async () => {
                    if (!confirm('移除此' + definition.singular + '？')) return;
                    const prevDraft = clone(s.draft);
                    const prevPersisted = [...s.persisted];
                    s.draft.splice(index, 1);
                    s.persisted.splice(index, 1);
                    try {
                      await definition.validate?.(s.draft, s.config);
                      await settings.save();
                    } catch (error) {
                      if (!confirm(`直接保存失败（${error.message}），是否仅保留在待保存草稿中？`)) {
                        s.draft = prevDraft;
                        s.persisted = prevPersisted;
                      }
                    }
                  }, { danger: true })
                ])
              ]),
              '没有匹配的记录，请调整搜索条件。',
              { rowKeys: items.map(item => item.index) }
            ) : empty('还没有' + definition.singular, '点击右上角“新建' + definition.singular + '”，在弹窗中填写设置。', view.button([icon('add'), '新建' + definition.singular], openCreate, { primary: true }))
          ]),
          definition.extra?.(context, view),
          dlg ? modal({
            title: (dlg.mode === 'create' ? '新建' : '编辑') + definition.singular,
            subtitle: dlg.persisted ? '已有标识保持稳定；修改后需保存并重启 Core 生效。' : '填写配置并保存后生效；若需要跨分区联动配置，可先暂存草稿。',
            size: definition.modalSize || '',
            busy: dlg.busy,
            error: dlg.error,
            onClose: () => { if (!dlg.busy) local.modal = null; },
            body: [
              ...(definition.modalTop ? definition.modalTop(dlg.draft, s.config, dlg.persisted, context, modalHelpers) : []),
              ...definition.fields(dlg.draft, s.config, dlg.persisted, context, modalHelpers)
            ],
            footer: [
              h('button', { type: 'button', disabled: dlg.busy, onClick: () => local.modal = null }, '取消'),
              h('button', { type: 'button', disabled: dlg.busy, onClick: () => commitModal(false) }, '暂存草稿'),
              h('button', { type: 'button', class: 'primary', disabled: dlg.busy, onClick: () => commitModal(true) }, dlg.mode === 'create' ? '创建' + definition.singular : '保存修改')
            ]
          }) : null
        ];
      }
    };
  });
}
