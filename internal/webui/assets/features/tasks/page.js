import { reactive, h } from '../../shared/vue.js';
import { definePage, usePage } from '../../composables/page.js';
import { useSettings } from '../../composables/settings.js';
import { tasksAPI } from './api.js';
import { clone, date, downloadJSON } from '../../shared/format.js';
import { area, badge, check, empty, field, grid, help, pre, row, section, select, table } from '../../components/ui.js';
import { modal } from '../../components/modal.js';
import { icon } from '../../components/icon.js';

const encoder = new TextEncoder();
const controlCharacters = /[\x00-\x1f\x7f-\x9f]/;
const idPattern = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;

const actionOptions = [
  { id: 'bot.message', label: '机器人会话消息' },
  { id: 'chat.send', label: '发送游戏消息' },
  { id: 'command.execute', label: '执行游戏控制台命令' }
];

const statusLabels = {
  queued: '排队中',
  running: '执行中',
  succeeded: '成功',
  failed: '失败',
  unknown: '结果未知',
  skipped: '已跳过',
  canceled: '已取消'
};

const finalStatuses = new Set(['succeeded', 'failed', 'skipped', 'canceled']);
const definitiveRunErrors = new Set(['INVALID_INPUT', 'FORBIDDEN', 'NOT_FOUND', 'REVISION_CONFLICT', 'BUSY', 'RATE_LIMITED']);

function statusTone(status) {
  if (status === 'succeeded') return 'success';
  if (status === 'failed' || status === 'unknown') return 'danger';
  if (status === 'queued' || status === 'running') return 'warning';
  return '';
}

function statusLabel(status) {
  return statusLabels[status] || status || '未知';
}

function scheduleLabel(schedule = {}) {
  if (schedule.kind === 'daily') return `${schedule.at || '--:--'} · ${schedule.timezone || '未设置时区'}`;
  return `每 ${schedule.every_seconds || 0} 秒`;
}

function actionLabel(action = {}) {
  const label = actionOptions.find(item => item.id === action.kind)?.label || action.kind || '未设置';
  const target = action.kind === 'bot.message' ? action.route_id : action.node_id;
  return target ? `${label} · ${target}` : label;
}

function nextAtLabel(value) {
  return !value || value.startsWith('0001-01-01') ? '—' : date(value);
}

function requestID() {
  if (!globalThis.crypto?.getRandomValues) throw new Error('当前浏览器不支持安全随机数，无法安全生成请求 ID');
  const bytes = globalThis.crypto.getRandomValues(new Uint8Array(16));
  const random = Array.from(bytes, value => value.toString(16).padStart(2, '0')).join('');
  return `${Date.now()}-${random}`;
}

let taskSequence = 0;

export default definePage(context => {
  const view = usePage(context);
  const settings = useSettings(context, view, 'tasks');
  const api = tasksAPI(view.signal);
  const state = reactive({
    snapshot: null,
    history: [],
    offset: 0,
    filterTaskID: 'all',
    activeTaskID: '',
    pendingRunID: '',
    acknowledgedUnknownRunID: '',
    selectedRun: null,
    search: '',
    modal: null
  });

  const config = () => settings.state.config || {};
  const draft = () => Array.isArray(settings.state.draft) ? settings.state.draft : [];
  const routes = () => Array.isArray(config().routes) ? config().routes : [];
  const nodes = () => Array.isArray(config().nodes) ? config().nodes : [];
  const activeItem = () => state.snapshot?.items?.find(item => item.config.id === state.activeTaskID) || null;

  async function loadRuns() {
    const taskID = state.filterTaskID === 'all' ? '' : state.filterTaskID;
    const result = await api.runs(taskID, 100, state.offset);
    state.history = result.items || [];
  }

  async function load() {
    const loaded = await settings.load();
    if (!loaded) return;
    const snapshot = await api.snapshot();
    state.snapshot = snapshot;
    if (!snapshot.items.some(item => item.config.id === state.activeTaskID)) {
      state.activeTaskID = snapshot.items[0]?.config.id || '';
    }
    state.offset = 0;
    await loadRuns();
  }

  function openCreateTask() {
    if (draft().length >= 128) { view.notify('任务数量已达到 128 个上限'); return; }
    const route = routes()[0];
    state.modal = {
      mode: 'create',
      index: -1,
      persisted: false,
      busy: false,
      error: '',
      task: {
        id: `task-${Date.now().toString(36)}-${(++taskSequence).toString(36)}`,
        name: '新建任务',
        enabled: false,
        schedule: { kind: 'interval', every_seconds: 3600 },
        action: { kind: 'bot.message', route_id: route?.id || '', text: '' }
      }
    };
  }

  function openEditTask(index) {
    state.modal = {
      mode: 'edit',
      index,
      persisted: !!settings.state.persisted[index],
      busy: false,
      error: '',
      task: clone(draft()[index])
    };
  }

  async function removeTask(index) {
    const task = draft()[index];
    if (!task || !confirm(`确定删除任务“${task.name}”？`)) return;
    const prev = clone(settings.state.draft);
    const prevPersisted = [...settings.state.persisted];
    settings.state.draft.splice(index, 1);
    settings.state.persisted.splice(index, 1);
    try {
      validateTasks(settings.state.draft);
      await settings.save();
    } catch (error) {
      if (!confirm(`直接保存失败（${error.message}），是否仅保留在草稿中？`)) {
        settings.state.draft = prev;
        settings.state.persisted = prevPersisted;
      }
    }
  }

  function setScheduleKind(task, kind) {
    task.schedule = kind === 'daily'
      ? { kind: 'daily', at: '20:00', timezone: 'Asia/Shanghai' }
      : { kind: 'interval', every_seconds: 3600 };
  }

  function setActionKind(task, kind) {
    if (kind === 'bot.message') {
      task.action = { kind, route_id: routes()[0]?.id || '', text: '' };
      return;
    }
    const node = nodes().find(item => (item.actions || []).includes(kind));
    task.action = { kind, node_id: node?.id || '', text: '' };
  }

  function validateTasks(list = draft()) {
    if (list.length > 128) throw new Error('任务数量不能超过 128');
    const ids = new Set();
    for (const task of list) {
      if (!idPattern.test(task.id) || ids.has(task.id)) throw new Error(`任务 ID 无效或重复：${task.id}`);
      ids.add(task.id);
      if (!task.name?.trim() || encoder.encode(task.name).length > 128 || controlCharacters.test(task.name)) {
        throw new Error(`任务 ${task.id} 的名称为空、超长或包含控制字符`);
      }
      const schedule = task.schedule || {};
      if (schedule.kind === 'interval') {
        if (!Number.isInteger(schedule.every_seconds) || schedule.every_seconds < 60 || schedule.every_seconds > 604800 || schedule.at || schedule.timezone) {
          throw new Error(`任务 ${task.id} 的间隔必须为 60–604800 秒`);
        }
      } else if (schedule.kind === 'daily') {
        if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(schedule.at || '') || !schedule.timezone || schedule.timezone === 'Local' || schedule.timezone.length > 128 || schedule.every_seconds) {
          throw new Error(`任务 ${task.id} 需要有效的每日时间和 IANA 时区`);
        }
        try {
          new Intl.DateTimeFormat('en', { timeZone: schedule.timezone });
        } catch {
          throw new Error(`任务 ${task.id} 的时区不是有效的 IANA 时区`);
        }
      } else {
        throw new Error(`任务 ${task.id} 的调度类型无效`);
      }
      const action = task.action || {};
      if (!action.text?.trim() || encoder.encode(action.text).length > 2000 || controlCharacters.test(action.text)) {
        throw new Error(`任务 ${task.id} 的消息必须为 1–2000 UTF-8 字节，且不能包含控制字符`);
      }
      if (action.kind === 'bot.message') {
        const route = routes().find(item => item.id === action.route_id);
        if (!route || action.node_id) throw new Error(`任务 ${task.id} 必须选择有效的机器人路由`);
        if (task.enabled) {
          const connection = (config().connections || []).find(item => item.id === route.connection_id);
          if (connection && !connection.enabled) throw new Error(`启用任务 ${task.id} 的机器人连接也必须启用`);
        }
      } else if (action.kind === 'chat.send' || action.kind === 'command.execute') {
        const node = nodes().find(item => item.id === action.node_id && (item.actions || []).includes(action.kind));
        if (!node || action.route_id) throw new Error(`任务 ${task.id} 必须选择允许 ${action.kind} 的节点`);
        if (action.kind === 'command.execute' && (action.text.startsWith('/') || action.text.trim() !== action.text)) {
          throw new Error(`任务 ${task.id} 的命令不能以 / 开头或包含首尾空白`);
        }
      } else {
        throw new Error(`任务 ${task.id} 的动作类型无效`);
      }
    }
  }

  async function commitTaskModal(persistNow) {
    const dlg = state.modal;
    if (!dlg || dlg.busy) return;
    dlg.busy = true;
    dlg.error = '';
    const prevDraft = clone(settings.state.draft);
    const prevPersisted = [...settings.state.persisted];
    try {
      const nextDraft = clone(draft());
      const nextPersisted = [...settings.state.persisted];
      if (dlg.mode === 'create') {
        nextDraft.push(clone(dlg.task));
        nextPersisted.push(false);
      } else {
        nextDraft[dlg.index] = clone(dlg.task);
      }
      validateTasks(nextDraft);
      settings.state.draft = nextDraft;
      settings.state.persisted = nextPersisted;
      if (persistNow) await settings.save();
      else view.notify('已将任务暂存至草稿，点击“保存任务配置”后生效。');
      state.modal = null;
    } catch (error) {
      settings.state.draft = prevDraft;
      settings.state.persisted = prevPersisted;
      dlg.error = error.message || '保存任务失败';
    } finally {
      if (state.modal === dlg) dlg.busy = false;
    }
  }

  async function save() {
    validateTasks();
    await settings.save();
  }

  function configToolbar() {
    return row([
      view.button('保存任务配置', save, { primary: true, disabled: !settings.state.revision || !settings.dirty() }),
      view.button('重新读取', load),
      view.button('导出草稿', () => downloadJSON('tasks-draft.json', draft()), { disabled: settings.state.draft === null }),
      settings.dirty() ? badge('有未保存的修改', 'warning') : badge('已与文件同步'),
      help('配置保存后需重启 Core 才生效；运行快照不会提前使用未重启的草稿。')
    ]);
  }

  async function runActive() {
    const item = activeItem();
    if (!item || !item.config.enabled) throw new Error('只能手动执行已启用的运行中任务');
    if (state.snapshot?.paused) throw new Error(state.snapshot.reason || '调度器已暂停');
    if (item.running) throw new Error('任务已在排队或执行中');
    if (state.pendingRunID) throw new Error('最近一次手动请求尚未确认，请先查询原请求 ID');
    const latest = await api.runs(item.config.id, 1, 0);
    if (latest.items?.[0]?.status === 'unknown' && state.acknowledgedUnknownRunID !== latest.items[0].id) {
      if (!confirm('该任务最近一次执行结果未知。请先在目标端核实；只有确认没有产生副作用后，才能继续执行。你已核实吗？')) return;
      state.acknowledgedUnknownRunID = latest.items[0].id;
    }
    if (!confirm(`立即执行“${item.config.name}”？
此操作不会修改下一次定时时点，且不会自动重试。`)) return;
    const id = requestID();
    state.pendingRunID = id;
    state.selectedRun = null;
    try {
      const run = await api.run(item.config.id, id, state.snapshot.revision);
      state.selectedRun = run;
      if (finalStatuses.has(run.status)) state.pendingRunID = '';
      state.snapshot = await api.snapshot();
      state.offset = 0;
      await loadRuns();
      view.notify('手动任务已受理；请以执行记录中的最终状态为准。');
    } catch (error) {
      if (definitiveRunErrors.has(error.code)) state.pendingRunID = '';
      throw error;
    }
  }

  async function queryPending() {
    if (!state.pendingRunID) throw new Error('没有可查询的请求 ID');
    try {
      const run = await api.getRun(state.pendingRunID);
      state.selectedRun = run;
      if (finalStatuses.has(run.status)) state.pendingRunID = '';
      state.snapshot = await api.snapshot();
      await loadRuns();
      view.notify('已查询最近一次手动请求。');
    } catch (error) {
      if (error.code === 'NOT_FOUND') {
        view.task.error = true;
        view.task.code = 'NOT_FOUND';
        view.task.message = '暂未找到记录。并发受理可能尚未完成，请稍后使用同一 ID 继续查询，不要生成新 ID 重发。';
        return;
      }
      throw error;
    }
  }

  function acknowledgeUnknown() {
    if (!state.pendingRunID || state.selectedRun?.id !== state.pendingRunID || state.selectedRun.status !== 'unknown') return;
    if (!confirm('请确认你已经在目标端核实这次执行结果，并确认继续操作不会造成重复副作用。解除限制后可以再次手动执行。')) return;
    state.acknowledgedUnknownRunID = state.selectedRun.id;
    state.pendingRunID = '';
    view.notify('已解除本次未知结果的执行限制。');
  }

  function filterOptions() {
    const values = new Map();
    for (const item of state.snapshot?.items || []) values.set(item.config.id, item.config.name);
    for (const run of state.history) if (!values.has(run.task_id)) values.set(run.task_id, run.task_name);
    if (state.filterTaskID !== 'all' && !values.has(state.filterTaskID)) values.set(state.filterTaskID, state.filterTaskID);
    return [
      { value: 'all', label: '全部任务' },
      ...Array.from(values, ([id, name]) => ({ value: id, label: `${name} (${id})` }))
    ];
  }

  function renderTaskModal() {
    const dlg = state.modal;
    if (!dlg) return null;
    const task = dlg.task;
    const schedule = task.schedule;
    const action = task.action;
    const targetRoute = action.kind === 'bot.message' ? routes().find(item => item.id === action.route_id) : null;
    const targetConnection = targetRoute ? (config().connections || []).find(item => item.id === targetRoute.connection_id) : null;
    const targetOptions = action.kind === 'bot.message'
      ? routes().map(item => ({ id: item.id, label: item.id + ' · ' + (item.connection_id || '') }))
      : nodes().filter(item => (item.actions || []).includes(action.kind)).map(item => ({ id: item.id, label: item.id + ' · ' + (item.server_id || item.id) }));
    return modal({
      title: dlg.mode === 'create' ? '新建定时任务' : '编辑定时任务',
      subtitle: dlg.persisted ? '保存后需重启 Core 生效。' : '填写调度规则与执行动作。',
      size: 'lg',
      busy: dlg.busy,
      error: dlg.error,
      onClose: () => { if (!dlg.busy) state.modal = null; },
      body: [
        grid([
          field('任务 ID *', task.id, value => task.id = value, { readonly: dlg.persisted, placeholder: 'daily-notice' }),
          field('显示名称 *', task.name, value => task.name = value, { placeholder: '每晚提醒' })
        ]),
        check('启用任务', task.enabled, value => task.enabled = value),
        select('调度类型', schedule.kind, [
          { id: 'interval', label: '固定间隔' },
          { id: 'daily', label: '每日时间' }
        ], value => setScheduleKind(task, value)),
        schedule.kind === 'interval'
          ? field('执行间隔（秒）', schedule.every_seconds, value => schedule.every_seconds = value, { type: 'number', min: 60, max: 604800, step: 1 })
          : grid([
            field('执行时间', schedule.at, value => schedule.at = value, { type: 'time', placeholder: '20:00' }),
            field('IANA 时区', schedule.timezone, value => schedule.timezone = value, { placeholder: 'Asia/Shanghai' })
          ]),
        select('执行动作', action.kind, actionOptions, value => setActionKind(task, value)),
        select(action.kind === 'bot.message' ? '目标机器人路由' : '目标游戏节点', action.kind === 'bot.message' ? action.route_id : action.node_id, targetOptions, value => {
          if (action.kind === 'bot.message') action.route_id = value;
          else action.node_id = value;
        }),
        targetOptions.length ? null : help(action.kind === 'bot.message' ? '当前没有可选路由，请先创建机器人连接和消息路由。' : '当前没有允许该动作的节点，请先在服务器管理中配置节点动作权限。'),
        targetConnection?.type === 'qq.official' ? help('QQ 官方定时消息属于主动发送，受平台权限与配额限制。') : null,
        area('动作正文', action.text, value => action.text = value, 4),
        help(`正文 ${encoder.encode(action.text || '').length}/2000 UTF-8 字节。不能包含换行；command.execute 不能以 / 开头。`)
      ],
      footer: [
        h('button', { type: 'button', disabled: dlg.busy, onClick: () => state.modal = null }, '取消'),
        h('button', { type: 'button', disabled: dlg.busy, onClick: () => commitTaskModal(false) }, '暂存草稿'),
        h('button', { type: 'button', class: 'primary', disabled: dlg.busy, onClick: () => commitTaskModal(true) }, dlg.mode === 'create' ? '创建任务' : '保存修改')
      ]
    });
  }

  function runtimePanel() {
    if (!state.snapshot) return section('运行快照', [empty('尚未读取', '刷新页面状态以获取当前 Core 调度器信息。')]);
    const item = activeItem();
    return section('运行快照', [
      state.snapshot.paused ? badge('调度器已暂停', 'danger') : badge('调度器运行中', 'success'),
      state.snapshot.reason ? help(state.snapshot.reason) : help('运行快照来自 Core 启动时加载的配置，不会反映尚未重启的草稿。'),
      state.snapshot.items.length ? table(['任务', '状态', '下次时点', '动作'], state.snapshot.items.map(entry => [
        entry.config.name,
        row([badge(entry.config.enabled ? '启用' : '禁用', entry.config.enabled ? 'success' : ''), entry.running ? badge('排队或执行中', 'warning') : null]),
        nextAtLabel(entry.next_at),
        actionLabel(entry.config.action)
      ])) : empty('暂无运行任务', '当前运行配置中没有定时任务；保存任务草稿并重启 Core 后会显示在这里。'),
      select('选择立即执行的运行任务', state.activeTaskID, state.snapshot.items.map(entry => ({ id: entry.config.id, label: entry.config.name + ' (' + entry.config.id + ')' })), value => state.activeTaskID = value),
      row([
        view.button('立即执行一次', runActive, { primary: true, disabled: !item || !item.config.enabled || item.running || state.snapshot.paused || !!state.pendingRunID }),
        item?.running ? badge('排队或执行中', 'warning') : null
      ]),
      state.pendingRunID ? section('最近一次手动请求', [
        pre(state.pendingRunID),
        view.button('查询这次请求', queryPending),
        state.selectedRun?.id === state.pendingRunID && state.selectedRun.status === 'unknown'
          ? view.button('已核实目标状态，解除执行限制', acknowledgeUnknown, { danger: true })
          : null
      ]) : null,
      help('手动执行不会移动下一次定时时点。网络错误时先使用原 request ID 查询，不要直接换一个 ID 重发。')
    ]);
  }

  function historyPanel() {
    return section('执行记录', [
      select('记录筛选', state.filterTaskID, filterOptions(), value => view.run(async () => {
        state.filterTaskID = value;
        state.offset = 0;
        await loadRuns();
      })),
      state.history.length ? table(['创建时间', '任务', '触发方式', '动作', '目标', '状态', '结果'], state.history.map(run => [
        date(run.created_at),
        `${run.task_name} (${run.task_id})`,
        run.trigger === 'manual' ? '手动' : '定时',
        run.action_kind,
        run.target_id,
        badge(statusLabel(run.status), statusTone(run.status)),
        row([run.message || run.error_code || '—', view.button('详情', () => state.selectedRun = run)])
      ])) : empty('暂无执行记录', '任务执行后，受限的结果摘要会显示在这里。'),
      view.pager(state.offset, state.history.length, async offset => {
        state.offset = offset;
        await loadRuns();
      }),
      state.selectedRun ? section('记录详情', [pre(state.selectedRun)]) : null,
      help('记录不保存消息正文或远端错误原文；unknown 表示结果无法确认，需先核实目标状态。')
    ]);
  }

  return {
    view,
    load,
    dirty: () => settings.dirty() || !!state.pendingRunID,
    render: () => [
      section('任务配置', [
        help('点击“新建任务”在弹窗中填写配置。一个任务只执行一个目标的一个动作，不调用 Shell。'),
        settings.dirty() ? h('div', { class: 'collection-toolbar' }, configToolbar()) : null,
        h('div', { class: 'panel-toolbar' }, [
          draft().length ? field('搜索任务', state.search, value => state.search = value, { type: 'search', placeholder: '按名称或动作搜索' }) : row([
            badge(`${draft().length} 个任务`),
            badge(`${draft().filter(task => task.enabled).length} 个启用`, 'success')
          ]),
          row([
            badge(`${draft().length} 个任务`),
            badge(`${draft().filter(task => task.enabled).length} 个启用`, 'success'),
            view.button([icon('add'), '新建任务'], openCreateTask, { primary: true, disabled: draft().length >= 128 })
          ])
        ]),
        draft().length ? table(['名称', '启用', '调度', '动作', '操作'], draft().map((task, index) => ({ task, index })).filter(({ task }) => {
          const query = state.search.trim().toLocaleLowerCase();
          return !query || [task.id, task.name, actionLabel(task.action)].join(' ').toLocaleLowerCase().includes(query);
        }).map(({ task, index }) => [
          task.name,
          badge(task.enabled ? '启用' : '禁用', task.enabled ? 'success' : ''),
          scheduleLabel(task.schedule),
          actionLabel(task.action),
          row([
            view.button('编辑', () => openEditTask(index)),
            view.button('删除', () => removeTask(index), { danger: true })
          ])
        ]), '没有符合搜索条件的任务') : empty('还没有任务', '点击右上角“新建任务”创建固定间隔或每日定时任务。', view.button([icon('add'), '新建任务'], openCreateTask, { primary: true }))
      ]),
      runtimePanel(),
      historyPanel(),
      renderTaskModal()
    ]
  };
});
