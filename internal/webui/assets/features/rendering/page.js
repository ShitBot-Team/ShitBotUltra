import { reactive } from '../../shared/vue.js';
import { definePage, usePage } from '../../composables/page.js';
import { useSettings } from '../../composables/settings.js';
import { section, help, field, grid, badge, row, select } from '../../components/ui.js';
import { renderingAPI } from './api.js';

const localID = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;
const templateFields = [
  ['online_template', '在线玩家列表'], ['profile_template', '玩家资料'],
  ['inventory_template', '玩家背包'], ['performance_template', '服务器性能']
];

export default definePage(context => {
  const view = usePage(context);
  const api = renderingAPI(view.signal);
  const state = reactive({ templates: [] });
  const settings = useSettings(context, view, 'rendering', {
    onLoad: async () => state.templates = (await api.templates()).items || [],
    validate: rendering => {
      if (!!rendering.browser_path !== !!rendering.browser_version) throw new Error('浏览器路径与精确版本需要同时填写，或同时留空');
      for (const [key, name, min, max] of [['concurrency', '并发数', 1, 4], ['queue_size', '队列长度', 1, 64], ['timeout_seconds', '任务超时', 1, 120]]) {
        if (!Number.isInteger(rendering[key]) || rendering[key] < min || rendering[key] > max) throw new Error(`${name}需要是 ${min}–${max} 范围内的整数`);
      }
      for (const [key, name] of templateFields) if (!localID.test(rendering[key])) throw new Error(`${name}模板需要有效的模板 ID`);
    }
  });
  function options(value) {
    const items = state.templates.filter(item => item.published).map(item => ({ id: item.id, label: item.id }));
    if (value && !items.some(item => item.id === value)) items.unshift({ id: value, label: value + ' · 当前值，未找到已发布版本' });
    return items;
  }
  return {
    view, load: settings.load, dirty: settings.dirty,
    render() {
      const rendering = settings.state.draft;
      if (!rendering) return [help('正在读取配置…')];
      return [
        section('图片渲染', [
          settings.toolbar(),
          row([
            badge(context.state.rendering.enabled ? '当前运行配置：已启用' : '当前运行配置：未启用', context.state.rendering.enabled ? 'success' : ''),
            badge(rendering.browser_path ? '配置文件：已设置浏览器' : '配置文件：未设置浏览器')
          ]),
          help('Core 管理 Chromium 渲染图片。路径与版本留空时，机器人查询会使用文字回复；配置变更需重启 Core。'),
          grid([
            field('浏览器可执行文件路径', rendering.browser_path, value => rendering.browser_path = value, { placeholder: 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe', hint: '填写运行 Core 的机器上的路径，也可以使用相对配置目录的路径。' }),
            field('浏览器精确版本', rendering.browser_version, value => rendering.browser_version = value, { placeholder: 'Chrome/实际版本号', hint: '填写 CDP Browser.getVersion 返回的完整 product 字符串。' })
          ])
        ]),
        section('队列与资源', [
          grid([
            field('并发渲染任务', rendering.concurrency, value => rendering.concurrency = value, { type: 'number', min: 1, max: 4, step: 1 }),
            field('等待队列长度', rendering.queue_size, value => rendering.queue_size = value, { type: 'number', min: 1, max: 64, step: 1 }),
            field('单个任务超时（秒）', rendering.timeout_seconds, value => rendering.timeout_seconds = value, { type: 'number', min: 1, max: 120, step: 1 })
          ]),
          help('较高的并发需要更多内存。队列满或渲染失败时，会向机器人回复文字结果。')
        ]),
        section('默认图片模板', [
          grid(templateFields.map(([key, name]) => select(name, rendering[key], options(rendering[key]), value => { if (value) rendering[key] = value; }))),
          help('选择已发布的模板。当前值缺少已发布版本时会保留显示，可到模板管理导入并发布。'),
          view.button('管理图片模板', () => context.navigate('templates'))
        ])
      ];
    }
  };
});
