import { h, reactive } from '../../shared/vue.js';
import { json, safeLink, date } from '../../shared/format.js';
import { help, row, grid, section, pre, field, area, select, badge, empty, banner } from '../../components/ui.js';
import { definePage, usePage } from '../../composables/page.js';
import { featureAPI } from './api.js';

export default definePage(context => {
  const view = usePage(context);
  const { button, upload, notify } = view;
  const perform = view.run;
  const api = featureAPI(view.signal);
  const network = view.network;
  const s = reactive({
    get network() {
      return context.state.network;
    },
    get rendering() {
      return context.state.rendering;
    },
    templates:[],
    template:null,
    templateRevision:'',
    templateFiles:[],
    templateFile:'',
    templateText:'',
    templateDirty:false,
    renderData:json(context.state.previewData ?? {}),
    provider:'core.online',
    providerPlayer:'',
    providerServer:'',
    defaultCSS:'',
    defaultTheme:'{}',
    defaultLocale:'zh-CN',
    imageURL:'',
    imageResult:null,
    defaultsOriginal:'',
  });
  context.state.previewData = null;
  const networkPicker = () => view.networkPicker(() => {
    s.providerServer = '';
    s.renderData = '{}';
    clearPreview();
  });
  async function loadTemplates() {
    s.templates = (await api.list()).items;
  }
  const defaultsDraft = () => json([s.defaultCSS,s.defaultTheme,s.defaultLocale]);
  const dirty = () => s.templateDirty || (!!s.template && defaultsDraft() !== s.defaultsOriginal);
  function clearPreview() {
    if (s.imageURL) URL.revokeObjectURL(s.imageURL);
    s.imageURL = '';
    s.imageResult = null;
  }
  function parseJSON(text, label) {
    try { return JSON.parse(text); } catch { throw new Error(label + '必须是有效的 JSON'); }
  }
  async function image(result) {
    const blob = await api.image(result.resource_id);
    clearPreview();
    s.imageURL = URL.createObjectURL(blob);
    s.imageResult = result;
  }
  async function chooseTemplate(id) {
    if(dirty()&&!confirm('切换模板会丢弃未保存的文件与样式草稿。继续？'))return;
    s.template=await api.get(id);
    clearPreview();
    s.templateRevision=s.template.draft||s.template.published||s.template.versions[0]?.revision||'';
    s.defaultCSS=s.template.defaults?.css||'';
    s.defaultTheme=json(s.template.defaults?.theme??{});
    s.defaultLocale=s.template.defaults?.locale||'zh-CN';
    s.templateFile='';
    s.templateText='';
    s.templateDirty=false;
    s.defaultsOriginal=defaultsDraft();
    await templateFiles();
  }
  async function templateFiles() {
    if(!s.template)return;
    s.templateFiles=(await api.files(s.template.id,s.templateRevision)).items;
  }
  async function readTemplateFile(name) {
    if(!name)return;
    if(s.templateDirty&&!confirm('读取文件会丢弃未保存的文件草稿。继续？'))return;
    const data=await api.file(s.template.id,s.templateRevision,name);
    s.templateFile=name;
    s.templateText=data.text;
    s.templateDirty=false;
  }
  function templatesPanel() {
    const template=s.template;
    const version=template?.versions.find(item=>item.revision===s.templateRevision);
    const activeManifest=item=>item.versions?.find(v=>v.revision===item.published)?.manifest||item.versions?.[0]?.manifest;
    return [
      !s.rendering.enabled?banner(
        'warning',
        '图片渲染器未配置或未启用',
        '当前无法生成模板预览图片，机器人指令会自动回退为文字回复；你仍然可以在这里管理与编辑模板。',
        button('前往安装 / 配置 ChromeHeadlessShell',()=>context.navigate('rendering'),{primary:true})
      ):null,
      section(
        '模板目录',
        [
          help('ZIP 根目录需要 template.json 与 HTML 入口。导入后先预览，再选择发布；旧版本可以重新发布以回滚。'),
          upload('导入模板 ZIP','.zip',false,async files=>{
            if(files[0].size>64*1024*1024)throw new Error('模板包不能超过 64 MiB');
            if(dirty()&&!confirm('导入后将重新读取模板。继续并放弃未保存的文件与样式草稿？'))return;
            const value=await api.import(files[0]);
            await loadTemplates();
            s.templateDirty=false;
            s.template=null;
            await chooseTemplate(value.id);
          }),
          !s.templates.length?empty('尚未安装模板','导入本地 HTML/CSS 模板包后即可编辑与发布。'):null,
          s.templates.length?h('div',{class:'entity-grid'},s.templates.map(item=>{
            const manifest=activeManifest(item);
            const selected=s.template?.id===item.id;
            return h('article',{class:['entity-card',selected&&'selected'],key:item.id},[
              row([
                h('h3',manifest?.name||item.id),
                manifest?.version?badge('v'+manifest.version,'accent'):null
              ]),
              help(manifest?`${item.id} · 作者：${manifest.author}`:item.id),
              row([
                badge(item.published?'已发布 · '+item.published.slice(0,12):'未发布',item.published?'success':''),
                badge((item.versions?.length||0)+' 个版本')
              ]),
              row([
                button(selected?'当前编辑中':'管理与预览',()=>chooseTemplate(item.id),{primary:!selected})
              ])
            ]);
          })):null
        ]
      ),
      template?section(
        '模板版本 · '+template.id,
        [
          select(
            '内容版本',
            s.templateRevision,
            template.versions.map(v=>({
              value:v.revision,
              label:v.manifest.version+' · '+v.revision.slice(0,12)+(v.builtin?' · 内置':'')
            })),
            value=>perform(async()=>{
              if(!value)return;
              if(s.templateDirty&&!confirm('切换版本会丢弃未保存的草稿。继续？'))return;
              s.templateRevision=value;
              clearPreview();
              s.templateFile='';
              s.templateText='';
              s.templateDirty=false;
              await templateFiles();
            })
          ),
          version?help(version.manifest.name+' · 作者：'+version.manifest.author+' · 许可：'+version.manifest.license):null,
          version&&safeLink(version.manifest.project_url)?h('p',[
            h('a',{href:safeLink(version.manifest.project_url),target:'_blank',rel:'noopener noreferrer'},'模板项目来源')
          ]):null,
          version?.manifest.attributions?.length?pre(version.manifest.attributions):null,
          row([
            button(
              '发布所选版本',
              async()=>{
                if(!confirm('将此内容版本设为 '+template.id+' 的发布版本？'))return;
                s.template=await api.publish(template.id,template.revision,s.templateRevision);
                await loadTemplates();
                notify('模板发布版本已更新。');
              },
              {primary:true,disabled:!s.templateRevision||s.templateDirty}
            ),
            button(
              '恢复内置版本',
              async()=>{
                if(!confirm('将发布版本恢复到最近的内置模板？'))return;
                s.template=await api.restore(template.id,template.revision);
                await loadTemplates();
                notify('已恢复内置发布版本，历史草稿仍保留。');
              },
              {disabled:!template.versions.some(v=>v.builtin)}
            )
          ]),
          s.templateDirty?help('有未保存的文件内容。先保存为新草稿，再发布或生成预览。'):null
        ]
      ):null,
      template?section(
        '文件草稿',
        [
          select('读取包内文件',s.templateFile,s.templateFiles.map(id=>({id})),value=>perform(()=>readTemplateFile(value))),
          field('文件路径（也可填写新文件路径）',s.templateFile,value=>{
            s.templateFile=value;
            s.templateDirty=true;
            clearPreview();
          }),
          area('文件内容',s.templateText,value=>{
            s.templateText=value;
            s.templateDirty=true;
            clearPreview();
          },16),
          row([
            button(
              '保存为新草稿',
              async()=>{
                if(!s.templateFile)throw new Error('请指定文件路径');
                s.template=await api.draft(template.id,template.revision,s.templateRevision,{[s.templateFile]:s.templateText});
                s.templateRevision=s.template.draft;
                s.templateDirty=false;
                await templateFiles();
                await loadTemplates();
                notify('草稿已保存，尚未改变发布版本。');
              },
              {primary:true,disabled:!s.templateDirty||!s.templateFile}
            ),
            button(
              '删除草稿文件',
              async()=>{
                if(!s.templateFile||!confirm('在新草稿中删除 '+s.templateFile+'？'))return;
                s.template=await api.draft(template.id,template.revision,s.templateRevision,{[s.templateFile]:null});
                s.templateRevision=s.template.draft;
                s.templateFile='';
                s.templateText='';
                s.templateDirty=false;
                await templateFiles();
                await loadTemplates();
              },
              {danger:true}
            )
          ])
        ]
      ):null,
      template?section(
        '默认样式',
        [
          grid([
            area('主题 JSON',s.defaultTheme,v=>{s.defaultTheme=v;clearPreview();},6),
            area('自定义 CSS',s.defaultCSS,v=>{s.defaultCSS=v;clearPreview();},6),
            field('语言',s.defaultLocale,v=>{s.defaultLocale=v;clearPreview();})
          ]),
          button(
            '保存默认样式',
            async()=>{
              s.template=await api.defaults(template.id,template.revision,{theme:parseJSON(s.defaultTheme,'主题'),css:s.defaultCSS,locale:s.defaultLocale});
              s.defaultsOriginal=defaultsDraft();
              notify('样式已保存，后续渲染将使用这些默认值。');
            },
            {disabled:defaultsDraft()===s.defaultsOriginal}
          )
        ]
      ):null,
      template?section(
        '渲染预览',
        [
          help(s.rendering.enabled?'预览使用所选内容版本与当前样式草稿，可以先预览再保存默认样式。文件编辑须先保存为新草稿。':'尚未配置 Chromium。配置浏览器路径和精确版本并重启后才能预览。'),
          grid([
            networkPicker(),
            select('内置数据来源',s.provider,['core.online','core.profile','core.inventory','core.performance'].map(id=>({id})),v=>s.provider=v),
            field('玩家名（资料 / 背包）',s.providerPlayer,v=>s.providerPlayer=v),
            select('服务器（背包）',s.providerServer,[...new Set((network()?.nodes||[]).map(node=>node.server_id))].map(id=>({id})),v=>s.providerServer=v)
          ]),
          button('读取数据快照',async()=>{
            if(!s.network)throw new Error('请选择游戏网络');
            if(['core.profile','core.inventory'].includes(s.provider)&&!s.providerPlayer)throw new Error('请填写玩家名');
            if(s.provider==='core.inventory'&&!s.providerServer)throw new Error('请选择背包所在服务器');
            clearPreview();
            s.renderData=json(await api.provider(s.provider,{network_id:s.network,player_name:s.providerPlayer,server_id:s.providerServer}));
          }),
          area('渲染数据 JSON',s.renderData,v=>{s.renderData=v;clearPreview();},12),
          button(
            '生成预览图片',
            async()=>{
              if(s.templateDirty)throw new Error('请先保存文件草稿，再生成预览');
              clearPreview();
              const result=await api.render({template_id:template.id,revision:s.templateRevision,data:parseJSON(s.renderData,'渲染数据'),ignore_defaults:true,theme:parseJSON(s.defaultTheme,'主题'),css:s.defaultCSS,locale:s.defaultLocale});
              await image(result);
              notify('图片已生成；临时资源有效期 10 分钟。');
            },
            {primary:true,disabled:!s.rendering.enabled||s.templateDirty||!s.templateRevision}
          )
        ]
      ):null
    ];
  }
  return {
    view,
    load: loadTemplates,
    dirty,
    dispose() {
      clearPreview();
    },
    render: () => [
      ...templatesPanel(),
      s.imageURL ? section('图片预览', [
        h('img', {class:'preview',src:s.imageURL,alt:'模板渲染结果'}),
        s.imageResult?help(s.imageResult.width+' × '+s.imageResult.height+' · '+Math.ceil(s.imageResult.size/1024)+' KiB · 生成于 '+date(s.imageResult.created_at)):null,
        row([
          h('a',{href:s.imageURL,download:'template-preview.'+(s.imageResult?.mime==='image/jpeg'?'jpg':'png')},'下载预览图片'),
          button('关闭预览',clearPreview)
        ])
      ]) : null
    ]
  };
});
