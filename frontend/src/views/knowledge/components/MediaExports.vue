<template>
  <t-button v-if="enabled" theme="default" variant="outline" @click="open">
    <template #icon><t-icon name="file-code" /></template>{{ m('title') }}
  </t-button>
  <t-dialog v-if="visible" visible :header="m('title')" width="min(1100px,94vw)" :footer="false" @close="close">
    <div class="tools">
      <t-input v-model="query" clearable :placeholder="m('search')" style="max-width:340px" />
      <t-select v-model="filter" style="max-width:160px" :options="statuses.map(value=>({value,label:m(value)}))"/>
      <span>{{ m('exportable') }} {{ available }} / {{ rows.length }}</span>
      <t-button :disabled="!!busy || !exportRows.length" @click="batch">
        {{ progress || (m('batch')+' · '+exportRows.length) }}
      </t-button>
      <t-button variant="outline" :loading="loading" @click="load">{{ t('common.refresh') }}</t-button>
    </div>
    <div v-if="rows.some(r=>r.web_state)" class="web-filters">
      <strong>{{ b('web') }}</strong>
      <button v-for="k in webFilters" :key="k" type="button" :aria-pressed="webFilter===k" @click="webFilter=k">
        {{ k==='all'?m(k):b(k) }} · {{ rows.filter(r=>k==='all'||webGroup(r)===k).length }}
      </button>
    </div>
    <p class="hint">{{ m('hint') }}</p>
    <t-alert v-if="failed" theme="error" :message="m('error')" />
    <div v-else class="split">
      <div class="items">
        <div v-for="row in filtered" :key="row.version_id" class="item" :class="{chosen:selected===row.version_id}">
          <div><strong>{{ row.file_name }}</strong>
            <div class="state" :class="row.state">V{{ row.version }} · {{ m(row.state) }} <span v-if="row.problem"> · {{ reason(row.problem) }}</span>
            </div>
            <div v-if="row.web_state" class="state" :class="{ready:webGroup(row)==='enriched',failed:row.web_state==='error'}">{{ b('web') }} · {{ b(row.web_state) }}</div>
          </div>
          <div class="actions">
            <template v-if="ready(row)">
              <small v-if="!finished(row)">{{ m('draft') }}</small>
              <t-button size="small" variant="outline" @click="view(row)">JSON</t-button>
              <t-button size="small" :loading="busy===row.version_id" :disabled="!!busy" @click="download(row)">↓ ZIP</t-button>
            </template>
            <t-popconfirm v-if="auth.hasRole('admin') && ['failed','review'].includes(row.state)" :content="m('confirm')" @confirm="retry(row)">
              <t-button size="small" variant="text">{{ m('retry') }}</t-button>
            </t-popconfirm>
          </div>
        </div>
        <t-empty v-if="!loading && !filtered.length" />
      </div>
      <section v-if="content" class="delivery-preview">
        <t-select v-if="deliveries.length>1" v-model="publisher" aria-label="选择媒体" :options="deliveries.map((d,i)=>({label:d.media_info.media+' · '+d.media_placement_info.length+' 条',value:i}))" />
        <t-alert v-if="missingPublisher" theme="warning" :message="m('missingPublisher')" />
        <t-alert v-if="missingPlacements" theme="warning" :message="m('missingPlacements')" />
        <pre>{{ content }}</pre>
      </section>
    </div>
  </t-dialog>
</template>
<script setup lang="ts">
import { ref,computed,onBeforeUnmount,watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { get, getDown, post } from '@/utils/request'
import { useAuthStore } from '@/stores/auth'

interface Row { web_state:string; has_result?: boolean; document_id:string; version_id:string; knowledge_id:string; version:number; file_name:string; state:string; problem:string }
const props=defineProps<{kb:string}>()
const auth=useAuthStore()
const {t}=useI18n()
const b=(key:string)=>t('documentLibrary.business.'+key)
const m=(key:string)=>t('documentLibrary.mediaExport.'+key)
const statuses=['all','queued','running','ready','review','failed']
const reason=(code:string)=>m(['no_text','image_pages','evidence','no_records','truncated','invalid_json'].includes(code)?code:'model')
const visible=ref(false),failed=ref(false),loading=ref(false)
const query=ref(''),filter=ref('all'),busy=ref(''),selected=ref('')
type Delivery={media_info:{media:string|null};media_placement_info:unknown[]}
const deliveries=ref<Delivery[]>([]),publisher=ref(0)
const current=computed(()=>deliveries.value[publisher.value])
const content=computed(()=>current.value?JSON.stringify(current.value,null,2):'')
const rows=ref<Row[]>([])
const missingPublisher=computed(()=>!current.value?.media_info.media)
const missingPlacements=computed(()=>!current.value?.media_placement_info.length)
const finished=(r:Row)=>['review','ready'].includes(r.state)
const ready=(r:Row)=>finished(r)||r.has_result
const available=computed(()=>rows.value.filter(finished).length)
const webFilters=['all','enriched','legacy','noAdditions','pendingWeb','error']
const webFilter=ref('all')
function webGroup(r:Row){
  if(r.web_state==='legacy')return 'legacy'
  if(['enriched','partial'].includes(r.web_state))return 'enriched'
  if(!r.web_state||['queued','running'].includes(r.web_state))return 'pendingWeb'
  return r.web_state==='error'?'error':'noAdditions'
}
const filtered=computed(()=>rows.value.filter(r=>(webFilter.value==='all'||webGroup(r)===webFilter.value)&&(filter.value==='all'||r.state===filter.value)&&r.file_name.toLowerCase().includes(query.value.toLowerCase().trim())))
const base=()=>'/api/v1/document-library/media/'+encodeURIComponent(props.kb)
const url=(r:Row)=>base()+'/'+r.knowledge_id+'/'+r.version_id
const exportRows=computed(()=>filtered.value.filter(ready))
const progress=ref('')
let timer:ReturnType<typeof setTimeout>|undefined
let epoch=0
function close(){
  ++epoch
  clearTimeout(timer)
  visible.value=loading.value=false
  rows.value=[]
  query.value=selected.value=''
  deliveries.value=[]
  webFilter.value=filter.value='all'
}
const enabled=ref(false)
watch(()=>[props.kb,auth.effectiveTenantId,auth.user?.id],async()=>{
  close()
  enabled.value=false
  const run=epoch
  try{
    const config=await get<{data:string}>('/api/v1/document-library/media')
    if(run===epoch)enabled.value=config.data===props.kb
  }catch{ /* optional feature */ }
},{immediate:true})
onBeforeUnmount(close)
function open(){visible.value=true;void load()}
async function load(){
  if(loading.value||!visible.value)return
  clearTimeout(timer)
  const run=epoch
  loading.value=true
  try{
    const result=await get<{data:Row[]}>(base())
    if(run!==epoch)return
    rows.value=result.data
    if(!rows.value.some(r=>r.version_id===selected.value&&ready(r))){selected.value='';deliveries.value=[]}
    failed.value=false
  }catch{if(run===epoch)failed.value=true}
  finally{
    if(run===epoch){
      loading.value=false
      if(!failed.value && rows.value.some(r=>['running','queued'].includes(r.state)||['running','queued'].includes(r.web_state)))timer=setTimeout(load,8000)
    }
  }
}
async function view(r:Row){
  const run=epoch
  selected.value=r.version_id
  deliveries.value=[]
  publisher.value=0
  try{
    const data=await get<Delivery|Delivery[]>(url(r))
    if(run!==epoch||selected.value!==r.version_id)return
    deliveries.value=Array.isArray(data)?data:[data]
  }catch{MessagePlugin.error(m('error'))}
}
function saveFile(blob:Blob,name:string){
  const a=document.createElement('a')
  a.href=URL.createObjectURL(blob)
  a.download=name
  a.click()
  setTimeout(()=>URL.revokeObjectURL(a.href),30000)
}
async function batch(){
  if(busy.value)return
  const run=epoch
  const items=exportRows.value.slice()
  busy.value='batch'
  try{
    const {default:JSZip}=await import('jszip')
    const bundle=new JSZip()
    const manifest=[]
    let bytes=0
    for (const row of items){
      if(run!==epoch)return
      progress.value=String(manifest.length+1)+' / '+items.length
      const part=await getDown(url(row)+'?zip=1')
      bytes+=part.size
      if(bytes>900*1024*1024){MessagePlugin.warning(m('limit'));return}
      const pair=await JSZip.loadAsync(part,{checkCRC32:true})
      const metadata=await pair.file('manifest.json')?.async('string')
      if(!metadata)throw Error()
      const {source:src,...details}=JSON.parse(metadata)
      if(src.document_id!==row.document_id||src.knowledge_id!==row.knowledge_id||src.version_id!==row.version_id||src.knowledge_base_id!==props.kb)throw Error()
      const original=await pair.file(src.original_path)?.async('arraybuffer')
      if(!original||original.byteLength!==src.size_bytes)throw Error()
      const hash=await crypto.subtle.digest('SHA-256',original)
      if(Array.from(new Uint8Array(hash),x=>x.toString(16).padStart(2,'0')).join('')!==src.sha256)throw Error()
      const folder=row.document_id+'/v'+row.version+'/'
      bundle.file(folder+src.original_path,original)
      const files=details.media_files??[{path:'media.json'}]
      if(!Array.isArray(files)||!files.length)throw Error()
      for(const file of files){
        if(!/^(media\.json|media\/\d+\.json)$/.test(file.path))throw Error()
        const text=await pair.file(file.path)?.async('string')
        if(!text)throw Error()
        const data=JSON.parse(text)
        if(!data.media_info || !Array.isArray(data.media_placement_info) || !data.publication_date)throw Error()
        bundle.file(folder+file.path,text)
      }
      manifest.push({folder,...details,...src})
    }
    bundle.file('manifest.json',JSON.stringify(manifest,null,2))
    const output=await bundle.generateAsync({type:'blob',streamFiles:true})
    if(run===epoch)saveFile(output,'media-'+items.length+(manifest.some(item=>item.stage==='source_only')?'-draft':'')+'.zip')
  }catch{MessagePlugin.error(m('error'))}
  finally{busy.value=progress.value=''}
}
async function download(r:Row){
  const run=epoch
  busy.value=r.version_id
  try{
    const blob=await getDown(url(r)+'?zip=1')
    if(run!==epoch)return
    saveFile(blob,r.file_name+(finished(r)?'':'-draft')+'-V'+r.version+'.zip')
  }catch{MessagePlugin.error(m('error'))}
  finally{busy.value=''}
}
async function retry(r:Row){
  try{await post(url(r)+'/retry',{});await load()}catch{MessagePlugin.error(m('error'))}
}
</script>
<style scoped>
.web-filters{display:flex;align-items:center;gap:8px;flex-wrap:wrap;font-size:12px;margin-top:12px}
.web-filters button{border:0;border-radius:6px;background:var(--td-bg-color-secondarycontainer);color:var(--td-text-color-secondary);cursor:pointer;padding:5px 10px}
.web-filters button[aria-pressed=true]{background:var(--td-brand-color-light);color:var(--td-brand-color-active)}
.tools,.item,.actions,.split{display:flex;align-items:center;gap:10px}
.tools{flex-wrap:wrap}.tools span{margin-left:auto}
.hint,.state{color:var(--td-text-color-secondary);font-size:12px;margin:8px 0}
.split{height:58vh;align-items:stretch}
.delivery-preview{flex:1;min-width:0;min-height:0;display:flex;flex-direction:column;gap:6px}
.items,pre{flex:1;min-width:0;overflow:auto}
.item{justify-content:space-between;padding:12px;border-bottom:1px solid var(--td-component-stroke);overflow-wrap:anywhere}
.state{margin:5px 0 0}.ready{color:var(--td-success-color)}.review{color:var(--td-warning-color)}.failed{color:var(--td-error-color)}
.chosen,pre{background:var(--td-bg-color-secondarycontainer)}
pre{margin:0;padding:14px;white-space:pre-wrap;overflow-wrap:anywhere;font-size:12px}
@media(max-width:850px){.split{flex-direction:column}.item{flex-wrap:wrap}}
</style>
