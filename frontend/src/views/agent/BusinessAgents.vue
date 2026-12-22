<template>
  <section class="business">
    <button class="group" :aria-expanded="!closed" @click="closed=!closed">
      <t-icon name="app" /> {{ b('group') }} · {{ matches.length }} <t-icon :name="closed?'chevron-right':'chevron-down'" />
    </button>
    <div v-show="!closed" class="cards">
      <article v-for="key in matches" :key="key" :class="key">
        <header>
          <span class="symbol"><t-icon :name="key==='routing'?'fork':'file-search'" size="19px" /></span>
          <strong>{{ b(key) }}</strong>
          <span class="state" :class="{active:key==='routing'?routing && routing.config.mode!=='manual':agent?.config.enabled}">
            {{ key==='routing' ? routing?r(routing.config.mode):status : agent?b(agent.config.enabled?'on':'paused'):status }}
          </span>
        </header>
        <p>{{ b(key+'Desc') }}</p>
        <footer>
          <button v-for="(icon,tabKey) in icons" :key="tabKey" @click="open(key,tabKey)">
            <t-icon :name="icon" /> {{ b(tabKey) }}
          </button>
        </footer>
      </article>
    </div>
    <RoutingAgentPanel ref="routePanel" embedded @refresh="load" />
    <t-dialog v-model:visible="visible" :header="b('media')" width="min(740px,96vw)" :footer="false" :close-on-overlay-click="false">
      <div class="panel">
        <nav>
          <button v-for="(_,k) in icons" :key="k" :aria-pressed="tab===k" :disabled="busy" @click="tab=k">{{ b(k) }}</button>
          <t-button v-if="tab==='history'" variant="text" :loading="loading" @click="load">{{ t('common.refresh') }}</t-button>
        </nav>
        <t-alert v-if="error" theme="warning" :message="error" />
        <t-loading v-if="loading" />
        <template v-else-if="draft && agent && routing">
          <template v-if="tab==='settings'">
            <div class="switch"><strong>{{ b('auto') }}</strong><t-switch v-model="draft.enabled" /></div>
            <small>{{ b('pauseHint') }}</small>
            <label>{{ r('modelLabel') }}
              <t-select v-model="draft.model_id" :options="models" filterable />
            </label>
            <label>{{ b('prompt') }}
              <t-textarea v-model="draft.prompt" :placeholder="b('promptHint')" :maxlength="4000" :autosize="{minRows:3,maxRows:6}" />
            </label>
            <div v-if="webSupported" class="sources">
              <WebSearchSettings v-if="visible" embedded :expanded="manage" @providers-loaded="updateProviders">
                <template #actions="{add,ready}">
                  <div class="source-tools">
                    <strong>{{ b('source') }}</strong>
                    <t-button theme="primary" variant="text" size="small" :disabled="!ready || busy" @click="add">
                      <template #icon><t-icon name="add" /></template>{{ b('addSource') }}
                    </t-button>
                    <t-button theme="default" variant="outline" size="small" :aria-expanded="manage" @click="manage=!manage">
                      {{ b(manage?'collapse':'manageSources') }}
                    </t-button>
                  </div>
                </template>
              </WebSearchSettings>
              <t-select v-model="draft.provider_id" @change="webResult=''" :aria-label="b('source')" :options="providers" :disabled="!agent.providers?.length && !draft.provider_id" />
              <small>{{ agent.providers?.length ? b('webHint') : b('noProvider') }}</small>
            </div>
            <div v-if="draft.provider_id" class="preview">
              <small>{{ b('previewHint') }}</small>
              <div class="preview-row">
                <t-select v-model="selected" filterable :options="documents" :placeholder="r('pick')" :disabled="busy" @change="webResult=''" />
                <t-button variant="outline" :disabled="!selected" :loading="busy" @click="previewWeb">{{ b('preview') }}</t-button>
              </div>
              <pre v-if="webResult">{{ webResult }}</pre>
            </div>
            <div class="switch"><small>{{ b('scope') }}</small>
              <t-button :loading="busy" :disabled="!dirty" @click="save">{{ t('common.save') }}</t-button>
            </div>
          </template>
          <template v-else-if="tab==='test'">
            <t-alert :theme="dirty?'warning':'info'" :message="dirty?r('saveFirst'):b('testHint')" />
            <t-select v-model="selected" :options="documents" filterable :placeholder="r('pick')" :disabled="busy" @change="result=''" />
            <t-button :disabled="dirty || !selected" :loading="busy" @click="test">{{ r('runTest') }}</t-button>
            <pre v-if="result">{{ result }}</pre>
          </template>
          <template v-else>
            <small>{{ b('historyHint') }}</small>
            <t-empty v-if="!agent.runs?.length" />
            <div v-for="{run,file_name,version} in agent.runs" :key="run.id" class="entry">
              <strong>{{ file_name }} · V{{ version }}</strong>
              <div>{{ b(run.kind) }} · {{ reason(run.problem) }} · Web Search {{ b(run.search_state) }}</div>
              <small>{{ new Date(1000*run.started).toLocaleString() }} · {{ (run.elapsed_ms/1000).toFixed(1) }}s · {{ models.find(m=>m.value===run.model_id)?.label || run.model_id }}</small>
            </div>
          </template>
        </template>
      </div>
    </t-dialog>
  </section>
</template>

<script setup lang="ts">
import { ref,computed,onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { get,put,post } from '@/utils/request'
import { getRoutingAgent,type RoutingAgent } from '@/api/document-library'
import WebSearchSettings from '../settings/WebSearchSettings.vue'
import { useDeploymentCapabilitiesStore } from '@/stores/deploymentCapabilities'
import RoutingAgentPanel from '../knowledge/components/RoutingAgentPanel.vue'

defineProps<{matches:string[]}>()
type Config={enabled:boolean;model_id:string;prompt:string;provider_id:string}
type Run={id:string;started:number;elapsed_ms:number;model_id:string;kind:string;problem:string;search_state:string}
type Agent={config:Config;providers:{id:string;name:string}[];runs:{file_name:string;version:number;run:Run}[]}
type Doc={file_name:string;version:number;knowledge_id:string;version_id:string}
const {t,te}=useI18n()
const b=(k:string)=>t('documentLibrary.business.'+k)
const r=(k:string)=>t('documentLibrary.routing.'+k)
const reason=(code:string)=>t('documentLibrary.mediaExport.'+(!code?'ready':te('documentLibrary.mediaExport.'+code)?code:'model'))
const icons={settings:'setting',test:'play-circle',history:'history'}
type Tab=keyof typeof icons
const routePanel=ref<InstanceType<typeof RoutingAgentPanel>>()
const routing=ref<RoutingAgent>(),agent=ref<Agent>(),draft=ref<Config>()
const capabilities=useDeploymentCapabilitiesStore()
const webSupported=computed(()=>capabilities.isSupported('settings.websearch'))
const manage=ref(false)
const closed=ref(false),visible=ref(false),busy=ref(false),loading=ref(false)
const tab=ref<Tab>('settings'),error=ref(''),selected=ref(''),result=ref(''),kb=ref('')
const webResult=ref('')
const rows=ref<Doc[]>([])
const status=computed(()=>loading.value?'…':b('unavailable'))
const endpoint=computed(()=>'/api/v1/document-library/media-agent/'+encodeURIComponent(kb.value))
const dirty=computed(()=>JSON.stringify(draft.value)!==JSON.stringify(agent.value?.config))
const models=computed(()=>[{label:b('inherit'),value:''},...(routing.value?.models||[]).map(m=>({label:m.name,value:m.id}))])
const providers=computed(()=>[{label:b('off'),value:''},...(agent.value?.providers||[]).map(p=>({label:p.name,value:p.id}))])
const documents=computed(()=>rows.value.map(d=>({label:d.file_name+' · V'+d.version,value:d.version_id})))
function updateProviders(list:{id?:string;name:string}[]){
  if(!agent.value || !draft.value)return
  agent.value.providers=list.flatMap(p=>p.id?[{id:p.id,name:p.name}]:[])
  if(draft.value.provider_id && !list.some(p=>p.id===draft.value?.provider_id)){
    draft.value.provider_id=''
    MessagePlugin.warning(b('removed'))
  }
}
async function load(){
  if(loading.value || busy.value)return
  loading.value=true
  error.value=''
  try{
    routing.value=(await getRoutingAgent()).data
    kb.value=(await get<{data:string}>('/api/v1/document-library/media')).data
    if(!kb.value)throw Error(b('unavailableHint'))
    const {data}=await get<{data:Agent}>(endpoint.value)
    if(!data?.config)throw Error(b('unavailableHint'))
    const keep=visible.value && dirty.value
    agent.value=data
    if(!keep)draft.value={...data.config}
    if(visible.value)rows.value=(await get<{data:Doc[]}>('/api/v1/document-library/media/'+encodeURIComponent(kb.value))).data
  }catch(e:any){agent.value=undefined;draft.value=undefined;error.value=e?.message||b('unavailableHint')}
  finally{loading.value=false}
}
onMounted(load)
async function open(key:string,k:Tab){
  if(key==='routing'){routePanel.value?.open(k);return}
  if(busy.value || loading.value)return
  manage.value=false
  tab.value=k
  webResult.value=selected.value=result.value=''
  draft.value=agent.value?{...agent.value.config}:undefined
  visible.value=true
  await load()
}
async function save(){
  if(!draft.value||!agent.value||busy.value)return
  busy.value=true
  error.value=''
  try{
    const {data}=await put<{data:Config}>(endpoint.value,draft.value)
    agent.value.config=data
    draft.value={...data}
    MessagePlugin.success(r('done'))
  }catch(e:any){error.value=e?.message||b('unavailableHint')}
  finally{busy.value=false}
}
async function previewWeb(){
  const doc=rows.value.find(d=>d.version_id===selected.value)
  if(!doc||busy.value||!draft.value?.provider_id)return
  busy.value=true
  error.value=webResult.value=''
  try{
    const {data}=await post<{data:{state:string;web_search?:{added:number}}}>(endpoint.value+'/'+doc.knowledge_id+'/'+doc.version_id+'/web-preview',{provider_id:draft.value.provider_id},{timeout:250000})
    webResult.value=b(data.state)+' · '+(data.web_search?.added||0)+'\n'+JSON.stringify(data,null,2)
  }catch(e:any){error.value=e?.message||b('error')}
  finally{busy.value=false}
}
async function test(){
  const doc=rows.value.find(d=>d.version_id===selected.value)
  if(!doc||busy.value||dirty.value)return
  busy.value=true
  error.value=result.value=''
  try{
    const {data}=await post<{data:{problem:string;preview:unknown}}>(endpoint.value+'/'+doc.knowledge_id+'/'+doc.version_id+'/test',{},{timeout:250000})
    result.value=reason(data.problem)+'\n'+JSON.stringify(data.preview,null,2)
  }catch(e:any){error.value=e?.message||b('unavailableHint')}
  finally{busy.value=false}
}
</script>

<style scoped>
.business{margin-bottom:20px;color:var(--td-text-color-primary)}
button{font:inherit;color:inherit;border:0;background:transparent;cursor:pointer;display:inline-flex;align-items:center;gap:6px;padding:0}
button:hover{color:var(--td-brand-color)}
.group{color:var(--td-text-color-secondary);font-size:13px;margin:4px 0 12px}
.cards{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,310px),1fr));gap:14px;max-width:850px}
article{border:1px solid var(--td-component-stroke);border-radius:12px;padding:16px 18px 12px;background:var(--td-bg-color-container)}
header,footer,.switch,nav{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
.symbol{display:grid;place-items:center;border-radius:9px;width:34px;height:34px;color:#04845e;background:#e4f7ef}
.media .symbol{color:#4266bd;background:#eaf0ff}
.state{margin-left:auto;font-size:12px;color:var(--td-text-color-secondary)}
.active{color:var(--td-brand-color)}
.state:before{content:'';display:inline-block;width:6px;height:6px;border-radius:50%;background:currentColor;margin-right:5px;vertical-align:middle}
p,small{color:var(--td-text-color-secondary);line-height:1.65}
p{font-size:13px;margin:12px 0 16px}
footer,.entry{border-top:1px solid var(--td-component-stroke);padding-top:11px;color:var(--td-text-color-secondary);font-size:13px}
footer{gap:24px}
.panel,label,.entry{display:flex;flex-direction:column;gap:8px}
.panel{overflow:auto;max-height:70vh;gap:14px;padding:2px 8px 8px 0}
.switch{justify-content:space-between}
.sources{display:grid;gap:10px;min-width:0;padding:14px;border-radius:10px;background:var(--td-bg-color-secondarycontainer)}
.preview{display:grid;gap:8px;min-width:0}
.preview-row{display:flex;gap:10px;align-items:center}
.preview-row :deep(.t-select__wrap){min-width:0;flex:1}
.preview pre{max-height:230px;overflow:auto;font-size:12px}
.source-tools{display:flex;gap:8px;align-items:center;flex-wrap:wrap}
.source-tools strong{margin-right:auto}
.sources :deep(.provider-grid){margin-top:12px}
.switch :deep(.t-button){padding-inline:16px}
nav button{padding:6px 14px;border-radius:6px}
nav button[aria-pressed=true]{background:var(--td-brand-color-light);color:var(--td-brand-color-active)}
pre{white-space:pre-wrap;overflow-wrap:anywhere;background:var(--td-bg-color-secondarycontainer);padding:14px}
</style>
