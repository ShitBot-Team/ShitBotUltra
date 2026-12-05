import { h, reactive } from '../shared/vue.js';
import { field, help } from '../components/ui.js';
import { icon } from '../components/icon.js';
import { useTheme } from '../components/theme.js';

export default {
  props: ['context'],
  setup(props) {
    const theme = useTheme();
    const form = reactive({ credential: '', busy: false, error: '' });
    async function login(event) {
      event.preventDefault();
      if (form.busy || !form.credential.trim()) return;
      form.busy = true;
      form.error = '';
      try {
        await props.context.login(form.credential);
      } catch (error) {
        form.error = error.name === 'AbortError' ? '连接超时，请检查 Core 地址。' : error.message;
      } finally {
        form.credential = '';
        form.busy = false;
      }
    }
    const feature = (kind, text) => h('div', { class: 'login-feature' }, [icon(kind), h('span', text)]);
    return () => h('main', { class: 'login-layout' }, [
      h('button', {
        class: 'icon-button login-theme',
        type: 'button',
        'aria-label': theme.state.value === 'dark' ? '切换浅色主题' : '切换深色主题',
        title: theme.state.value === 'dark' ? '切换浅色主题' : '切换深色主题',
        onClick: theme.toggle
      }, icon(theme.state.value === 'dark' ? 'sun' : 'moon')),
      h('div', { class: 'login-story' }, [
        h('div', { class: 'brand' }, [h('span', { class: 'brand-mark', 'aria-hidden': 'true' }, [h('img', { src: '/logo.png', alt: '', width: 28, height: 28 })]), h('span', 'ShitBotUltra')]),
        h('span', { class: 'eyebrow' }, 'YOUR SERVER WORKSPACE'),
        h('h1', ['连接每个世界，', h('br'), h('em', '管理每一份可能。')]),
        help('把 Minecraft、机器人与玩家放在一起，让日常管理更有条理。'),
        h('div', { class: 'login-features' }, [
          feature('server', '统一管理游戏节点与群服消息'),
          feature('plug', '连接 OneBot 与 QQ 官方机器人'),
          feature('shield', '管理玩家绑定、白名单与本地扩展')
        ])
      ]),
      h('form', { class: 'login-card', onSubmit: login, 'aria-busy': form.busy }, [
        h('div', { class: 'login-card-icon', 'aria-hidden': 'true' }, icon('terminal')),
        h('h2', '欢迎回到控制台'),
        help('使用管理凭据连接当前 Core 实例。'),
        h('fieldset', { class: 'page-fields', disabled: form.busy }, [
          field('管理 Token', form.credential, value => form.credential = value, {
            type: 'password',
            placeholder: '默认 Token：admin123（或粘贴已修改的 Token）',
            autocomplete: 'off',
            required: true,
            autofocus: true,
            id: 'login-token'
          }),
          h('button', { type: 'submit', class: 'primary', disabled: !form.credential.trim() || form.busy }, [
            form.busy ? '正在连接…' : '进入控制台',
            !form.busy ? icon('arrow') : null
          ])
        ]),
        form.error ? h('p', { class: 'notice error', role: 'alert' }, form.error) : null,
        h('div', { class: 'login-note' }, [
          h('p', { class: 'muted' }, ['首次启动默认管理 Token 为 ', h('code', 'admin123'), '，可在 ', h('code', 'secrets/admin.token'), ' 查看。']),
          help('首次进入 WebUI 或开放公网监听时将要求修改默认 Token；凭据仅保留在页面内存中。')
        ]),
        h('footer', 'ShitBot-Team and contributors · AGPL-3.0-only')
      ])
    ]);
  }
};
