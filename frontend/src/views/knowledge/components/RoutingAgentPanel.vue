<template>
  <t-button v-if="!embedded" size="small" variant="text" theme="default" :title="r('agent')" @click="open">
    <template #icon><t-icon name="setting" /></template>{{ mode ? r(mode) : r('agent') }}
  </t-button>
  <t-dialog v-model:visible="visible" :header="r('agent')" :footer="false" width="min(780px, 96vw)" @close="stop">
    <div class="routing-panel">
      <t-loading v-if="!agent && busy" />
      <t-alert v-if="error" theme="error" :message="error" />
      <template v-if="agent && draft">
        <div class="bar">
          <div class="tabs">
            <button v-for="k in ['settings','test','history']" :key="k" type="button" :aria-pressed="tab===k" :disabled="busy" @click="tab=k">{{ r(k) }}</button>
          </div>
          <t-button v-if="tab !== 'settings'" variant="text" :loading="busy" @click="reload">{{ t('common.refresh') }}</t-button>
        </div>
        <div v-if="tab === 'settings'" class="form">
          <div class="pair">
            <label>{{ r('mode') }}
              <t-select v-model="draft.mode" :options="modes" />
            </label>
            <label>{{ r('modelLabel') }}
              <t-select v-model="draft.model_id" :options="models" filterable />
            </label>
          </div>
          <small>{{ r(draft.mode+'Hint') }}</small>
          <label v-if="draft.mode === 'auto'" class="threshold">
            {{ r('threshold') }}
            <t-input-number v-model="draft.threshold" :min="70" :max="100" :decimal-places="0" />
          </label>
          <label>{{ r('prompt') }}<t-textarea v-model="draft.prompt" :maxlength="4000" :autosize="{minRows:2,maxRows:6}" /></label>
          <div class="pair">
            <section v-for="slot in slots" :key="slot.name">
              <strong>{{ slot.name }}</strong>
              <t-select v-model="draft[slot.id]" :options="bases" filterable :placeholder="r('target')" :aria-label="slot.name" />
              <t-textarea v-model="draft[slot.rule]" :maxlength="2000" :autosize="{minRows:4,maxRows:7}" :placeholder="r('rules')" />
            </section>
          </div>
          <small>{{ r('scope') }}</small>
          <div class="bar">
            <small>{{ r('skip') }}</small>
            <t-button :disabled="!valid || !dirty" :loading="busy" @click="save">{{ t('common.save') }}</t-button>
          </div>
        </div>
        <div v-if="tab === 'test'" class="form">
          <t-alert :theme="dirty ? 'warning':'info'" :message="r(dirty ? 'saveFirst':'testHint')" />
          <div class="bar">
            <t-select v-model="selected" filterable :options="documents" :placeholder="r('pick')" />
            <t-button :disabled="dirty || !sample || !canClassify(sample)" :loading="busy" @click="test">{{ r('runTest') }}</t-button>
          </div>
          <section v-if="sample?.routing" class="result">
            <strong>{{ sample.title }} · V{{ sample.current_version }}</strong>
            <span>{{ r(sample.routing.state) }}</span>
            <p v-if="sample.routing.state === 'failed'">{{ r(sample.routing.error || 'unknown') }}</p>
            <template v-else-if="sample.routing.state !== 'running'">
              <small>{{ r('cached') }}</small>
              <div>Advisor {{ sample.routing.advisor }}% · {{ r('media') }} {{ sample.routing.media }}%</div>
              <p>{{ sample.routing.reason }}</p>
              <small v-for="quote in [sample.routing.advisor_evidence,sample.routing.media_evidence].filter(Boolean)" :key="quote">{{ quote }}</small>
            </template>
          </section>
        </div>
        <template v-if="tab === 'history'">
          <div v-if="agent.progress" class="bar progress" role="status">
            <span>{{ r('waitingSlot') }} {{ agent.progress.queued }}</span>
            <span>{{ r('running') }} {{ agent.progress.running }}</span>
            <span>{{ r('ready') }} {{ agent.progress.ready }}</span>
            <span>{{ r('failed') }} {{ agent.progress.failed }}</span>
          </div>
          <div v-if="!agent.runs?.length">{{ t('common.noData') }}</div>
          <section v-for="item in agent.runs" :key="item.id" class="run">
            <div class="bar">
              <strong>{{ item.title }} · V{{ item.version }}</strong>
              <t-tag :theme="item.outcome.error || item.outcome.state === 'failed' ? 'danger' : 'default'">{{ r(item.outcome.queued ? 'waitingSlot' : item.outcome.state) }}</t-tag>
            </div>
            <small>{{ r(item.kind) }} · {{ item.model || '—' }} · {{ item.started ? new Date(item.started*1000).toLocaleString() : '—' }}</small>
            <p v-if="item.outcome.error || item.outcome.state === 'failed'">{{ r(item.outcome.error || 'unknown') }}</p>
            <p v-if="item.outcome.reason">Advisor {{ item.outcome.advisor }}% · {{ r('media') }} {{ item.outcome.media }}% · {{ item.outcome.reason }}</p>
          </section>
          <div class="bar">
            <t-button :disabled="!offset || busy" @click="history(offset-30)">←</t-button>
            <t-button :disabled="!agent.more || busy" @click="history(offset+30)">→</t-button>
          </div>
        </template>
      </template>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, ref, onBeforeUnmount, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { getRoutingAgent, classifyDocument, listDocumentLibrary, updateRouting,
  type RoutingAgent, type RoutingSettings, type LibraryDocument } from '@/api/document-library'
import { agentModelOptions, canClassify } from '../documentRouting'

defineProps<{mode?: string;embedded?:boolean}>()
defineExpose({open})
const emit = defineEmits<{refresh:[]}>()
const {t} = useI18n()
const r = (k:string) => t('documentLibrary.routing.'+k)
const visible=ref(false)
const busy=ref(false)
const tab=ref('settings')
const agent=ref<RoutingAgent>()
const draft=ref<RoutingSettings>()
const docs=ref<LibraryDocument[]>([])
const selected=ref('')
const sample=computed(()=>docs.value.find(d=>d.id===selected.value))
const documents=computed(()=>docs.value.map(d=>({value:d.id,label:d.title+' · V'+d.current_version})))
const modes=computed(()=>['manual','recommend','auto'].map(value=>({value,label:r(value)})))
const bases=computed(()=>agent.value?.bases?.map(k=>({label:k.name,value:k.id})) || [])
const models=computed(()=>agentModelOptions(agent.value, r('fallback')))
const slots=computed(()=>[
  {name:'Advisor',id:'advisor_id',rule:'advisor_rule'},
  {name:r('media'),id:'media_id',rule:'media_rule'},
] as const)
const error=ref('')
const offset=ref(0)
const dirty=computed(()=>JSON.stringify(draft.value)!==JSON.stringify(agent.value?.config))
const valid=computed(()=>{
  const d=draft.value
  return d && d.advisor_id && d.media_id && d.advisor_id!==d.media_id && d.prompt?.trim() &&
    d.advisor_rule?.trim() && d.media_rule?.trim() && d.threshold && d.threshold>=70 && d.threshold<=100
})
let timer: ReturnType<typeof setTimeout> | undefined
let generation=0
function stop(){generation++;clearTimeout(timer);busy.value=false}
onBeforeUnmount(stop)
async function request(fn: (token:number)=>Promise<void>){
  if(busy.value) return
  const token=++generation
  busy.value=true
  error.value=''
  try { await fn(token) } catch(e:any) {
    if(token===generation) error.value=e?.message || r('upgrade')
  } finally {
    if(token===generation) busy.value=false
  }
}
function open(initial:unknown="settings"){
  stop()
  tab.value='settings'
  visible.value=true
  agent.value=undefined
  selected.value=''
  docs.value=[]
  void history(0,true).then(()=>{if(visible.value && (initial==="test"||initial==="history"))tab.value=initial})
}
function history(next:number,init=false){
  return request(async token=>{
    const {data}=await getRoutingAgent(next)
    if(token!==generation) return
    if(!data?.config) throw new Error(r('upgrade'))
    agent.value=data
    offset.value=next
    clearTimeout(timer)
    if(tab.value==='history' && (data.progress?.queued || data.progress?.running)){
      timer=setTimeout(()=>{if(visible.value && tab.value==='history')void history(next)},5000)
    }
    if(init) draft.value={...data.config}
  })
}
function save(){
  if(!draft.value || !valid.value) return
  const config={...draft.value}
  void request(async token=>{
    await updateRouting(config)
    if(token!==generation || !agent.value) return
    agent.value.config=config
    emit('refresh')
    MessagePlugin.success(r('done'))
  })
}
async function loadDocs(token:number){
  const all:LibraryDocument[]=[]
  while(token===generation){
    const page=await listDocumentLibrary('',false,all.length)
    if(token!==generation)return
    all.push(...page.data)
    if(!page.has_more || !page.data.length)break
  }
  docs.value=all.filter(d=>d.current_version===d.effective_version && d.parse_status==='ready')
  if(sample.value?.routing?.state==='running') timer=setTimeout(()=>reload(),2500)
  else if(selected.value)emit('refresh')
}
function reload(){
  clearTimeout(timer)
  if(tab.value==='test')void request(loadDocs)
  if(tab.value==='history')void history(0)
}
watch(tab,()=>reload())
watch(selected,()=>{clearTimeout(timer);if(sample.value?.routing?.state==='running')reload()})
function test(){
  const doc=sample.value
  if(!doc || !canClassify(doc) || dirty.value)return
  void request(async token=>{
    await classifyDocument(doc,undefined,true)
    if(token!==generation)return
    emit('refresh')
    await loadDocs(token)
  })
}
</script>

<style scoped>
.routing-panel {max-height:73vh;overflow:auto;padding:0 6px 4px 0;overflow-wrap:anywhere}
.form,.result,.pair section,.pair > label,.form > label {display:flex;flex-direction:column;gap:9px}
.form {gap:15px}
.tabs {display:flex;flex-wrap:wrap;gap:2px;background:var(--td-bg-color-secondarycontainer);padding:3px;border-radius:8px}
.tabs button {border:none;cursor:pointer;font:inherit;font-size:13px;padding:6px 10px;border-radius:6px;background:transparent;color:var(--td-text-color-secondary)}
.tabs button[aria-pressed=true] {color:var(--td-brand-color-active);background:var(--td-bg-color-container);box-shadow:0 1px 4px #0001;font-weight:600}
.pair {display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:14px}
.pair section,.result {background:var(--td-bg-color-secondarycontainer);padding:14px;border-radius:10px}
.progress {flex-wrap:wrap;padding:12px;background:var(--td-bg-color-secondarycontainer);border-radius:8px}
.threshold,.bar {display:flex;flex-direction:row;gap:12px;align-items:center;justify-content:space-between}
.bar {margin:10px 0;flex-wrap:wrap}
.bar :deep(.t-select__wrap) {flex:1;min-width:170px}
.run {padding:10px 0;border-bottom:1px solid var(--td-component-stroke)}
.run .bar {margin:0 0 4px}
small {font-size:12px;color:var(--td-text-color-secondary);line-height:1.65}
p {margin:4px 0}
@media(max-width:580px){.pair{grid-template-columns:1fr}}
</style>
