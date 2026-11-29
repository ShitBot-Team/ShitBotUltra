import { h, reactive } from '../../shared/vue.js';
import { definePage, usePage } from '../../composables/page.js';
import { section, table, field, check, row, help, pre, select, badge } from '../../components/ui.js';
import { date, downloadJSON } from '../../shared/format.js';

export default definePage(context => {
  const view = usePage(context);
  const s = reactive({ filter: '', type: '', paused: false, frozen: [] });
  const records = () => s.paused ? s.frozen : context.state.events;
  const items = () => records().filter(event =>
    (!s.type || event.type === s.type) &&
    (event.type + ' ' + JSON.stringify(event.data)).toLowerCase().includes(s.filter.toLowerCase())
  );
  function detail(data) {
    const keys = data && typeof data === 'object' ? Object.keys(data) : [];
    const summary = keys.length ? keys.slice(0, 4).join(' · ') + (keys.length > 4 ? ' …' : '') : String(data ?? '无附加数据').slice(0, 100);
    return h('details', [h('summary', summary), pre(data)]);
  }
  return {
    view,
    render: () => [
      section('管理事件', [
        row([
          badge(s.paused ? '已暂停显示' : '实时接收', s.paused ? '' : 'success'),
          help('事件流：' + context.state.streamState + ' · 当前显示 ' + items().length + ' 条')
        ]),
        help('最多保留本次登录会话最近 100 条事件。展开摘要可查看详细数据；刷新或退出后会清空。'),
        row([
          field('搜索类型或内容', s.filter, value => s.filter = value),
          select('事件类型', s.type, [...new Set(records().map(event => event.type))].sort().map(id => ({ id })), value => s.type = value, '全部类型'),
          check('暂停显示', s.paused, value => {
            s.frozen = value ? [...context.state.events] : [];
            s.paused = value;
          }),
          view.button('导出当前结果', () => downloadJSON('core-events.json', items()), { disabled: !items().length }),
          view.button('清空页面记录', () => {
            context.state.events = [];
            s.frozen = [];
            s.type = '';
          }, { disabled: !records().length })
        ]),
        table(['时间', '类型', '详细内容'], items().map(event => [date(event.time), h('code', event.type), detail(event.data)]), '暂时没有匹配的管理事件')
      ])
    ]
  };
});
