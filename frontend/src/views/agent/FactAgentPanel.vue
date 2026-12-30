<template>
  <t-dialog v-model:visible="visible" header="知识核查 Agent" width="min(680px,96vw)" :footer="false" :close-on-overlay-click="false">
    <div class="fact-panel">
      <nav>
        <button v-for="(label,key) in tabs" :key="key" :aria-pressed="tab===key" :disabled="busy" @click="change(key)">{{ label }}{{ key==='pending' && data ? ' · '+data.pending : '' }}</button>
      </nav>
      <div class="row">
        <t-select v-model="kb" :options="bases" :disabled="busy || dirty" @change="reload(0)" />
        <t-button variant="outline" :loading="busy" :disabled="dirty" @click="reload(offset)">刷新</t-button>
      </div>
      <t-alert v-if="error" theme="warning" :message="error" />
      <t-loading v-if="busy" />
      <template v-else-if="data && draft">
        <template v-if="tab==='settings'">
          <small>每个库独立配置。后台只登记结果，修改 Wiki 仍需人工确认。</small>
          <div class="row"><strong>新增与更新检测</strong><t-switch v-model="draft.auto_check" /></div>
          <small>开启后，文档生成或更新已发布的 Wiki 页面时自动核查。仅有原件但未生成 Wiki 的文档不参与。</small>
          <div class="row"><strong>每日全库巡检</strong><t-switch v-model="draft.daily" /></div>
          <label v-if="draft.daily">开始时间（北京时间）
            <t-select v-model="draft.hour" :options="hours" />
          </label>
          <small>从下一个设定时间起逐页核查，优先处理未覆盖页面。待人工处理的同版页面不重复检查。开启会产生模型用量，关闭后在途任务会继续。</small>
          <label>核查模型
            <t-select v-model="draft.model_id" :options="models" filterable />
          </label>
          <label>补充核查指令
            <t-textarea v-model="draft.prompt" :maxlength="4000" :autosize="{minRows:3,maxRows:6}" placeholder="例如重点核对地区、币种、计费单位和有效期。系统保留原文证据要求。" />
          </label>
          <div class="row">
            <small>{{ dirty?'切换知识库前，请保存或撤销更改。':'同一配置也用于 Wiki 页面的手动核查。' }}</small>
            <t-button v-if="dirty" variant="text" @click="draft={...data.config}">撤销</t-button>
            <t-button :disabled="!dirty" @click="save">保存</t-button>
          </div>
        </template>
        <template v-else-if="tab==='test'">
          <p>选择已发布页面，在 Wiki 中点击「检测本页冲突」或「重新核查」。这会使用已保存的模型并留下记录，不自动修改正文。</p>
          <div class="row">
            <t-input v-model="keyword" clearable placeholder="搜索 Wiki 标题" @enter="reload(0)" />
            <t-button @click="reload(0)">搜索</t-button>
          </div>
          <router-link v-for="p in pages" :key="p.id" :to="target(p.slug)">{{ p.title }} · V{{ p.version }} ↗</router-link>
          <t-empty v-if="!pages.length" description="未找到已发布页面" />
        </template>
        <template v-else>
          <template v-if="tab==='history' && data.failures?.length && !offset">
            <strong>近期未完成的核查（最多 20 项）</strong>
            <router-link v-for="f in data.failures" :key="f.Slug" :to="target(f.Slug)">{{ f.Title }} · {{ f.Problem }} ↗</router-link>
          </template>
          <small>仅同一条件下不能同时成立的事实进入待处理冲突。证据不足与待复检只在记录中展示。</small>
          <router-link class="entry" v-for="item in data.runs" :key="item.Slug+item.CreatedAt" :to="target(item.Slug)">
            <span>{{ item.Title }} ↗</span>
            <small>V{{ item.Version }} · {{ actors[item.Actor] || '人工操作' }} · {{ new Date(item.CreatedAt).toLocaleString() }}</small>
            <t-tag :theme="item.RuleVersion===2 && item.State==='clear'?'success':'warning'">{{ item.RuleVersion===2 ? states[item.State] : '旧规则 · 待重新核查' }}</t-tag>
          </router-link>
          <t-empty v-if="!data.runs?.length" :description="tab==='pending'?'当前库暂无待处理冲突':'当前库暂无核查记录'" />
        </template>
        <div v-if="tab!=='settings' && (offset || more)" class="row">
          <t-button variant="outline" :disabled="!offset" @click="reload(offset-30)">上一页</t-button>
          <span>{{ offset/30+1 }}</span>
          <t-button variant="outline" :disabled="!more" @click="reload(offset+30)">下一页</t-button>
        </div>
      </template>
    </div>
  </t-dialog>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { computed, ref, watch } from 'vue'
import { agentModelOptions } from '../knowledge/documentRouting'
import { MessagePlugin } from 'tdesign-vue-next'
import { get, put } from '@/utils/request'
import { listWikiPages, type WikiPage } from '@/api/wiki'
import type { RoutingAgent } from '@/api/document-library'

const { t } = useI18n()
const props=defineProps<{routing:RoutingAgent}>()
const tabs={settings:'配置',test:'调试',history:'执行记录',pending:'待处理冲突'}
type Tab=keyof typeof tabs
type Config={model_id:string;prompt:string;hour:number;auto_check:boolean;daily:boolean}
type Row={Slug:string;Title:string;Version:number;RuleVersion:number;State:string;Actor:string;CreatedAt:string}
type Info={config:Config;pending:number;more:boolean;runs:Row[];failures:{Slug:string;Title:string;Problem:string}[]}
const states:Record<string,string>={clear:'通过',wiki:'待确认修正',source:'待核对原件',uncertain:'证据不足',applied:'待复检'}
const actors:Record<string,string>={daily:'定时巡检',incremental:'新增与更新'}
const bases=computed(()=>[props.routing.config.advisor_id,props.routing.config.media_id].filter(Boolean).map(id=>({value:id,label:props.routing.bases.find(b=>b.id===id)?.name||id})))
const models=computed(()=>agentModelOptions(props.routing, t('documentLibrary.routing.fallback')))
const hours=Array.from({length:24},(_,i)=>({value:i,label:String(i).padStart(2,'0')+':00'}))
const url=(id:string)=>'/api/v1/knowledgebase/'+encodeURIComponent(id)+'/wiki/fact-agent'
const visible=ref(false),busy=ref(false),error=ref(''),tab=ref<Tab>('settings')
const kb=ref(''),offset=ref(0),keyword=ref(''),pages=ref<WikiPage[]>([]),more=ref(false)
const data=ref<Info>(),draft=ref<Config>()
const cache=ref<Record<string,Info>>({})
const dirty=computed(()=>!!draft.value && JSON.stringify(draft.value)!==JSON.stringify(data.value?.config))
const ready=computed(()=>Object.keys(cache.value).length>0)
const enabled=computed(()=>Object.values(cache.value).some(x=>x.config.auto_check||x.config.daily))
const pending=computed(()=>Object.values(cache.value).reduce((n,x)=>n+x.pending,0))
const target=(id:string)=>({name:'knowledgeBaseDetail',params:{kbId:kb.value},query:{tab:'wiki',slug:id,review:'1'}})
watch(()=>bases.value.map(x=>x.value).join(','),async(_,__,cancel)=>{
  let active=true
  cancel(()=>{active=false})
  cache.value={}
  await Promise.all(bases.value.map(async b=>{
    try{const res=await get<{data:Info}>(url(b.value));if(active && kb.value!==b.value)cache.value[b.value]=res.data}catch{/* opening the panel shows details */}
  }))
},{immediate:true})
async function reload(start:number){
  if(!kb.value || busy.value)return
  busy.value=true
  offset.value=start
  error.value=''
  data.value=undefined
  draft.value=undefined
  try{
    const info=(await get<{data:Info}>(url(kb.value)+'?pending='+(tab.value==='pending'?1:0)+'&offset='+start)).data
    cache.value[kb.value]=data.value=info
    draft.value={...info.config}
    more.value=info.more
    if(tab.value==='test'){
      const res=await listWikiPages(kb.value,{status:'published',page:1+start/30,page_size:30,query:keyword.value})
      const body=res.data||res
      pages.value=body.pages||[]
      more.value=start+30<body.total
    }
  }catch(e:any){error.value=e?.message||'读取失败，请检查知识库和访问权限'}
  finally{busy.value=false}
}
function open(key:Tab){
  if(busy.value)return
  visible.value=true
  tab.value=key
  keyword.value=''
  kb.value=(key==='pending'?bases.value.find(b=>cache.value[b.value]?.pending)?.value:'')||bases.value[0]?.value||''
  if(!kb.value){error.value='请先配置文档分流目标库';return}
  void reload(0)
}
function change(key:Tab){
  if(dirty.value){MessagePlugin.warning('请先保存或撤销更改');return}
  tab.value=key
  void reload(0)
}
async function save(){
  if(!draft.value || !data.value || busy.value)return
  busy.value=true
  error.value=''
  try{
    const res=await put<{data:Config}>(url(kb.value),draft.value)
    data.value.config=res.data
    draft.value={...res.data}
    MessagePlugin.success('当前知识库核查配置已保存')
  }catch(e:any){error.value=e?.message||'保存失败'}
  finally{busy.value=false}
}
const modelIds=computed(()=>Object.values(cache.value).map(x=>x.config.model_id))
defineExpose({open,ready,enabled,pending,modelIds})
</script>
<style scoped>
.fact-panel{display:flex;flex-direction:column;gap:14px;overflow:auto;max-height:70vh;padding:2px 8px 10px 0}
nav,.row{display:flex;align-items:center;gap:12px;justify-content:space-between}
nav{justify-content:flex-start;flex-wrap:wrap}
nav button{border:0;padding:6px 10px;border-radius:6px;background:transparent;cursor:pointer;color:inherit}
nav button[aria-pressed=true]{color:var(--td-brand-color);background:var(--td-brand-color-light)}
label{display:grid;gap:6px}
small,p{color:var(--td-text-color-secondary);line-height:1.6;margin:0}
a{color:var(--td-brand-color);overflow-wrap:anywhere}
.entry{display:grid;grid-template-columns:1fr auto;column-gap:10px;border-top:1px solid var(--td-component-stroke);padding-top:10px}
.entry small{grid-column:1}
.entry :deep(.t-tag){grid-column:2;grid-row:1/3;align-self:center}
</style>
