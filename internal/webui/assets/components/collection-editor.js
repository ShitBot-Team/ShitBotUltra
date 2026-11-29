import { definePage, usePage } from '../composables/page.js';
import { useSettings } from '../composables/settings.js';
import { h, reactive, nextTick } from '../shared/vue.js';
import { section, table, row, help, pre, field, badge, empty } from './ui.js';
import { icon } from './icon.js';

// Each feature supplies its own data, validation and fields. Factories are
// evaluated per page instance so auxiliary lists never outlive the session.
export function collectionPage(definitionOrFactory) {
  return definePage(context => {
    const view = usePage(context);
    const definition = typeof definitionOrFactory === 'function'
      ? definitionOrFactory(context, view)
      : definitionOrFactory;
    const settings = useSettings(context, view, definition.section, {
      validate: definition.validate,
      onLoad: definition.load
    });
    const s = settings.state;
    const local = reactive({ search: '' });
    const focusEditor = () => nextTick(() => document.getElementById('collection-editor-title')?.focus());
    function add() {
      // Defaults for another record must include earlier edits in this page,
      // such as a network's authority node added before the first save.
      s.draft.push(definition.create({ ...s.config, [definition.section]: s.draft }, context));
      s.persisted.push(false);
      s.selected = s.draft.length - 1;
      local.search = '';
      focusEditor();
    }
    return {
      view,
      load: settings.load,
      dirty: settings.dirty,
      render() {
        if (s.draft === null) return [help('正在读取配置…')];
        const item = s.draft[s.selected];
        const itemID = item?.[definition.key || 'id'];
        const persisted = !!s.persisted[s.selected];
        const query = local.search.trim().toLocaleLowerCase();
        const items = s.draft.map((record, index) => ({ record, index })).filter(({ record }) => !query || JSON.stringify(record).toLocaleLowerCase().includes(query));
        return [
          h('div', { class: 'collection-layout' }, [
            section(definition.title, [
              help(definition.hint),
              h('div', { class: 'collection-toolbar' }, settings.toolbar()),
              h('div', { class: 'panel-toolbar' }, [
                field('搜索' + definition.singular, local.search, value => local.search = value, { type: 'search', placeholder: '按名称、ID 或配置内容搜索' }),
                row([
                  h('span', { class: 'panel-meta' }, query ? items.length + ' / ' + s.draft.length + ' 条草稿记录' : '共 ' + s.draft.length + ' 条草稿记录'),
                  view.button([icon('add'), '添加' + definition.singular], add, { primary: true })
                ])
              ]),
              s.draft.length ? table(
                [...definition.headers, '操作'],
                items.map(({ record, index }) => [
                  ...definition.cells(record, context),
                  row([
                    view.button(s.selected === index ? '正在编辑' : '编辑', () => {
                      s.selected = index;
                      focusEditor();
                    }, { class: s.selected === index ? 'collection-editing' : '' }),
                    view.button('移除', () => {
                      if (!confirm('将此记录从草稿移除？保存后才会生效，仍被其他配置引用时会拒绝保存。')) return;
                      s.draft.splice(index, 1);
                      s.persisted.splice(index, 1);
                      s.selected = s.selected === index ? -1 : s.selected > index ? s.selected - 1 : s.selected;
                    }, { danger: true })
                  ])
                ]),
                '没有匹配的记录，请调整搜索条件。',
                { rowClass: index => items[index].index === s.selected ? 'selected' : '', rowKeys: items.map(item => item.index) }
              ) : empty('还没有' + definition.singular, '添加第一条记录，填写设置并保存。配置会在重启 Core 后生效。', view.button('添加' + definition.singular, add, { primary: true }))
            ]),
            item ? h('section', { class: 'card', 'aria-labelledby': 'collection-editor-title' }, [
              h('div', { class: 'card-heading' }, [
                h('h2', { id: 'collection-editor-title', tabindex: -1 }, '编辑' + definition.singular),
                help('修改保留在本页草稿，保存整个分区后才会写入配置。')
              ]),
              h('div', { class: 'editor-heading' }, [
                itemID ? h('code', itemID) : badge('新记录', 'accent'),
                persisted ? badge('已保存的记录') : badge('尚未保存', 'warning')
              ]),
              ...definition.fields(item, s.config, persisted, context),
              persisted ? help('已有标识不可在此更名；如需更名及同步引用，请在配置原文中一次性修改。') : null,
              h('details', [h('summary', '查看当前记录 JSON'), pre(item)])
            ]) : null,
            definition.extra?.(context, view)
          ])
        ];
      }
    };
  });
}
