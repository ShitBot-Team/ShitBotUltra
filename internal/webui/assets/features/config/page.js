import { reactive, h } from '../../shared/vue.js';
import { definePage, usePage } from '../../composables/page.js';
import { section, help, area, row, grid, field, pre } from '../../components/ui.js';
import { configurationAPI } from './api.js';
import { coreAPI } from '../../api/core.js';

export default definePage(context => {
  const view = usePage(context);
  const api = configurationAPI(view.signal);
  const core = coreAPI(view.signal);
  const s = reactive({ text: '', original: '', revision: '', secretName: '', secretValue: '', secret: null, revealSecret: false });
  const configDirty = () => s.text !== s.original;
  const dirty = () => configDirty() || !!s.secretValue;
  const validSecretName = () => /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/.test(s.secretName) && !s.secretName.endsWith('.') && !/^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])$/i.test(s.secretName.split('.')[0]);
  function exportDraft() {
    const url = URL.createObjectURL(new Blob([s.text], { type: 'application/yaml;charset=utf-8' }));
    const link = document.createElement('a');
    link.href = url;
    link.download = 'config.yaml';
    link.click();
    setTimeout(() => URL.revokeObjectURL(url), 5000);
  }
  async function load() {
    if (configDirty() && !confirm('重新读取将丢弃当前配置草稿。继续？')) return;
    const doc = await api.document();
    s.text = s.original = doc.text;
    s.revision = doc.revision;
  }
  return {
    view,
    load,
    dirty,
    render: () => [
      section(
        '配置原文',
        [
          help('与各功能表单共用 config.yaml。保存前校验并备份，文件版本冲突时保留当前草稿；可先导出草稿，再重新读取最新配置合并。'),
          area('config.yaml', s.text, v => s.text = v, 22),
          row([
            view.button('检查配置', async () => {
              await api.validate(s.text);
              view.notify('配置规则校验通过，尚未保存。');
            }),
            view.button(
              '保存配置',
              async () => {
                const result = await api.save(s.text,s.revision);
                s.text = s.original = result.document.text;
                s.revision = result.document.revision;
                context.state.restartRequired = result.restart_required;
                view.notify('配置已保存并备份。');
              },
              { primary: true, disabled: !s.revision || !configDirty() }
            ),
            view.button('重新读取', load),
            view.button('导出草稿 YAML', exportDraft, { disabled: !s.text })
          ])
        ]
      ),
      section(
        '创建连接凭据',
        [
          help('配置只保存 file: 或 env: 引用。先创建凭据，再把引用填写到服务器或机器人适配器表单；已存在的文件不会被覆盖。QQ 官方请粘贴应用的 AppSecret，留空生成的随机值用于自行管理的节点与 OneBot。'),
          grid([
            field('凭据文件名', s.secretName, v => s.secretName = v, { placeholder: 'qq-official.secret', hint: '1–64 位字母、数字、点、下划线或短横线，以字母或数字开头；不使用 Windows 设备名或以点结尾。' }),
            field('凭据内容（留空生成）', s.secretValue, v => s.secretValue = v, { type: 'password', hint: '手动填写时须为 32–4096 字符，不能包含换行。' })
          ]),
          view.button('创建凭据', async () => {
            if (!validSecretName()) throw new Error('请填写有效的凭据文件名');
            const value = s.secretValue.trim();
            if (value && (value.length < 32 || value.length > 4096 || /[\r\n\0]/.test(value))) throw new Error('凭据内容须为 32–4096 字符，不能包含换行');
            s.secret = await api.secret(s.secretName,s.secretValue);
            s.secretValue = '';
            s.revealSecret = false;
            view.notify('凭据已创建，请把下面的引用填入连接配置。');
          }, { primary: true, disabled: !validSecretName() }),
          s.secret ? h('div', [
            field('配置引用', s.secret.reference, () => {}, { readonly: true }),
            s.revealSecret ? pre(s.secret.value) : help('凭据内容已隐藏；退出页面后将从页面内存清除。'),
            row([
              view.button(s.revealSecret ? '隐藏内容' : '显示内容', () => s.revealSecret = !s.revealSecret),
              view.button('清除显示记录', () => { s.secret = null; s.revealSecret = false; })
            ])
          ]) : null
        ]
      ),
      section(
        '页面服务',
        [
          help('本次会话的页面开关不改变管理 API；下次启动的默认值由配置中的 webui 控制。'),
          view.button(
            context.state.webui.enabled ? '关闭页面服务' : '开启页面服务',
            async () => {
              const enabled = !context.state.webui.enabled;
              if (!enabled && !confirm('关闭后刷新页面将无法打开控制台，需要通过管理 API 或重启宿主恢复。继续？')) return;
              context.state.webui = await core.setWebUI(enabled);
              view.notify('本次会话的页面开关已更新。');
            }
          )
        ]
      ),
      section(
        '修改管理员 Token',
        [
          help('更换用于登录 WebUI 与 Desktop 的管理 Token（不能为 admin123，至少 8 个字符）。'),
          grid([
            field('新管理 Token', s.adminNewToken || '', v => s.adminNewToken = v, { type: s.revealAdminToken ? 'text' : 'password', placeholder: '输入新 Token 或留空点击右侧随机生成' }),
            row([
              view.button('随机生成', () => {
                const bytes = new Uint8Array(24);
                crypto.getRandomValues(bytes);
                s.adminNewToken = Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('');
                s.revealAdminToken = true;
              }),
              view.button('更新管理 Token', async () => {
                const next = (s.adminNewToken || '').trim();
                const applied = await context.changeAdminToken(next, !next);
                s.adminNewToken = '';
                s.latestAdminToken = applied;
                view.notify('管理 Token 已更新并保存。');
              }, { primary: true })
            ])
          ]),
          s.latestAdminToken ? pre('新管理 Token（请妥善保存）：' + s.latestAdminToken) : null
        ]
      )
    ]
  };
});
