import { h, reactive } from '../../shared/vue.js';
import { date, downloadJSON } from '../../shared/format.js';
import { help, row, grid, section, field, select, check, table, badge, empty } from '../../components/ui.js';
import { definePage, usePage } from '../../composables/page.js';
import { featureAPI } from './api.js';

export default definePage(context => {
  const view = usePage(context);
  const { button, upload, pager, notify } = view;
  const api = featureAPI(view.signal);
  const s = reactive({
    get network() {
      return context.state.network;
    },
    get networks() {
      return context.state.networks;
    },
    sources:[],
    report:null,
    reportPage:0,
    reportFilter:'all',
    reportFingerprint:'',
    excluded:new Set(),
    reportID:'',
    includeStats:false,
    includeInventories:false,
    targetServerID:'',
    nodes:[]
  });
  const networkPicker = () => view.networkPicker();
  async function loadSources() {
    const previous = new Map(s.sources.map(item => [item.id,item]));
    const [result, conns] = await Promise.all([api.sources(), api.connections().catch(() => ({ nodes: [] }))]);
    s.nodes = conns?.nodes || [];
    if (!s.targetServerID && s.nodes.length) s.targetServerID = s.nodes[0].server_id || '';
    s.sources = result.items.map(item => ({
      ...item,
      label:previous.get(item.id)?.label || item.id,
      network_id:previous.get(item.id)?.network_id || s.network,
      selected:previous.get(item.id)?.selected || false
    }));
  }
  function importRequest() {
    return {
      sources:s.sources.filter(item=>item.selected).map(item=>({
        id:item.id,
        network_id:item.network_id,
        identity_mode:s.networks.find(n=>n.id===item.network_id)?.identity_mode||''
      })),
      exclude:Array.from(s.excluded).sort(),
      include_stats:!!s.includeStats,
      include_inventories:!!s.includeInventories,
      ...(s.includeInventories && s.targetServerID.trim() ? { target_server_id: s.targetServerID.trim() } : {})
    };
  }
  function importsPanel() {
    const report=s.report;
    const rows=(report?.rows||[]).filter(item=>s.reportFilter==='all'||item.status===s.reportFilter);
    const current=report&&s.reportFingerprint===JSON.stringify(importRequest());
    const expired=report&&!report.committed_at&&new Date(report.expires_at).getTime()<=Date.now();
    const selected=s.sources.filter(item=>item.selected);
    const validSources=selected.length>0&&selected.length<=8&&selected.every(item=>s.networks.some(network=>network.id===item.network_id));
    const statuses={all:'全部记录',add:'准备新增',duplicate:'重复记录',conflict:'冲突记录',excluded:'已排除'};
    return [
      section(
        '导入源文件',
        [
          help('支持旧 ShitBot schema 7 或 EasyBot SQLite 的一致性副本。单次可选择 1 至 8 个源文件；导入前必须预览，无账号白名单会保留。'),
          networkPicker(),
          upload(
            '上传 SQLite 副本',
            '.sqlite,.db',
            true,
            async files=>{
              if(files.length + s.sources.filter(item=>item.selected).length > 8)throw new Error('一次最多选择 8 个导入源，请先取消不需要的源文件。');
              for(const file of files)if(file.size>64*1024*1024)throw new Error(file.name+' 超过 64 MiB');
              for(const file of files){
                const item=await api.upload(file);
                const existing=s.sources.find(source=>source.id===item.id);
                if(existing){existing.label=file.name;existing.selected=true;}
                else s.sources.push({...item,label:file.name,network_id:s.network,selected:true});
              }
              notify('源文件已上传，请选择目标网络并生成预览。');
            }
          ),
          !s.sources.length?empty('还没有导入源','上传一个或多个 SQLite 一致性副本，再为每个源选择目标游戏网络。'):null,
          table(
            ['选择','源文件','大小','目标网络','操作'],
            s.sources.map(item=>[
              check('纳入',item.selected,value=>item.selected=value),
              item.label,
              Math.ceil(item.size/1024)+' KiB',
              select('目标',item.network_id,s.networks,value=>item.network_id=value),
              button(
                '删除副本',
                async()=>{
                  if(!confirm('删除这个导入暂存副本？原始文件不受影响。'))return;
                  await api.remove(item.id);
                  s.sources=s.sources.filter(source=>source.id!==item.id);
                  for(const id of s.excluded)if(id.startsWith(item.id+':'))s.excluded.delete(id);
                },
                {danger:true}
              )
            ])
          ),
          grid([
            check('同时迁移玩家累计在线时长 (player_stats)', s.includeStats, value => s.includeStats = value),
            check('同时迁移历史背包快照 (inventory_snapshots)', s.includeInventories, value => s.includeInventories = value)
          ]),
          s.includeInventories ? field('目标服务器标识 (server_id)', s.targetServerID, value => s.targetServerID = value, {
            placeholder: 'survival',
            hint: '当旧库背包记录未包含 server_id 时统一写入此子服；不覆盖 Core 已有记录。'
          }) : null,
          row([
            button(
              '生成 / 更新预览',
              async()=>{
                if(!validSources)throw new Error('请选择 1–8 个源文件，并为每个文件选择有效目标网络');
                const request=importRequest();
                s.report=await api.preview(request);
                s.reportFingerprint=JSON.stringify(request);
                s.reportPage=0;
                s.reportID=s.report.id;
              },
              {primary:true,disabled:!validSources}
            ),
            button('清空排除选择',()=>{
              s.excluded.clear();
            },{disabled:!s.excluded.size})
          ]),
          selected.length&&!validSources?help('每个选中的源文件都需要目标网络。新增网络需重启 Core 后才可用于数据导入。'):null
        ]
      ),
      section(
        '导入报告',
        [
          grid([field('任务 ID',s.reportID,value=>s.reportID=value)]),
          row([
            button('读取报告',async()=>{
              if(!s.reportID.trim())throw new Error('请填写任务 ID');
              s.report=await api.report(s.reportID);
              s.reportFingerprint='';
              s.reportPage=0;
            },{disabled:!s.reportID.trim()}),
            button('下载报告',()=>downloadJSON('import-'+report.id+'.json',report),{disabled:!report})
          ]),
          report?h(
            'div',
            [
              help('任务 '+report.id+' · 新增 '+report.added+' · 重复 '+report.duplicates+' · 冲突 '+report.conflicts+' · 排除 '+report.excluded
                + (report.stats_count ? ' · 玩家时长 '+report.stats_count : '')
                + (report.inventories_count ? ' · 背包快照 '+report.inventories_count : '')),
              help(report.committed_at?'已提交：'+date(report.committed_at)+' · 备份：'+report.backup:'预览有效期：'+date(report.expires_at)),
              ...(report.warnings||[]).map(warn=>h('p',{class:'notice'},warn)),
              ...(report.errors||[]).map(error=>h('p',{class:'notice error'},error)),
              !current&&!report.committed_at?help('源文件、范围或排除项已变化，请重新生成预览后提交。'):null,
              expired?help('此预览已过期，请重新生成预览后提交。'):null,
              row([
                button('排除本报告中的冲突项',()=>{
                  for(const item of report.rows||[])if(item.status==='conflict')s.excluded.add(item.id);
                  notify('冲突项已选为排除，请重新生成预览检查结果。');
                },{disabled:!!report.committed_at||!report.conflicts})
              ]),
              select('记录状态',s.reportFilter,Object.entries(statuses).map(([value,label])=>({value,label})),value=>{
                s.reportFilter=value;
                s.reportPage=0;
              }),
              table(
                ['排除','玩家','状态','说明','来源'],
                rows.slice(s.reportPage,s.reportPage+100).map(item=>[
                  check('排除',s.excluded.has(item.id),value=>{
                    if(value)s.excluded.add(item.id);else s.excluded.delete(item.id);
                  },!!report.committed_at),
                  item.record.player.name,
                  badge(statuses[item.status]||item.status,item.status==='conflict'?'danger':item.status==='add'?'success':''),
                  item.reason||'—',
                  item.sources.join(', ')
                ])
              ),
              pager(s.reportPage,Math.min(100,rows.length-s.reportPage),offset=>{
                s.reportPage=offset;
              }),
              row([
                button(
                  '提交此预览',
                  async()=>{
                    if(new Date(report.expires_at).getTime()<=Date.now())throw new Error('预览已过期，请重新生成');
                    if(!confirm('确认按当前预览新增 '+report.added+' 条记录？Core 会先备份目标数据库。'))return;
                    s.report=await api.commit(report.id);
                    notify('导入已提交，报告包含备份位置。');
                  },
                  {primary:true,disabled:!current||!report.ready||!!report.committed_at||expired}
                ),
                button(
                  '撤销此导入',
                  async()=>{
                    if(!confirm('撤销此任务新增且尚未被后续业务修改的记录？发生冲突时整批取消。'))return;
                    s.report=await api.restore(report.id);
                    notify('导入已撤销。');
                  },
                  {danger:true,disabled:!report.committed_at||!!report.restored_at}
                )
              ]),
              report.restored_at?help('已撤销：'+date(report.restored_at)):null
            ]
          ):help('预览、提交和撤销共享同一个任务 ID。保留该 ID 可在重启后查询已提交报告。')
        ]
      )
    ];
  }
  return {
    view,
    load: loadSources,
    render: importsPanel,
    dirty: () => s.sources.some(item => item.selected) && (!s.report?.committed_at || s.reportFingerprint !== JSON.stringify(importRequest()))
  };
});
