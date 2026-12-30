<template>
  <section class="business">
    <button class="group" :aria-expanded="!closed" @click="closed=!closed">
      <t-icon name="app" /> {{ b('group') }} · {{ matches.length }} <t-icon :name="closed?'chevron-right':'chevron-down'" />
    </button>
    <div v-if="!closed && controls" class="control-bar">
      <small>后台调度 · 暂停后完成在途任务，停止后取消在途任务并保留队列。启动沿用各自配置。</small>
      <div class="actions">
        <button v-for="(label,state) in actions" :key="state" :disabled="changing" @click="change('all',state)">全部{{ label }}</button>
      </div>
    </div>
    <small v-if="controlError">调度状态读取失败，正在重试</small>
    <div v-show="!closed" class="cards">
      <article v-for="key in matches" :key="key" :class="key">
        <header>
          <span class="symbol"><t-icon :name="key==='routing'?'fork':'check-circle'" size="19px" /></span>
          <strong>{{ b(key) }}</strong>
          <span v-if="controls?.[key] && controls[key].state!=='running'" class="state">{{ controls[key].state==='paused'?'已暂停':'已停止' }}</span>
          <span v-else-if="key==='fact'" class="state" :class="{active:fact?.enabled}">{{ fact?.ready ? fact.enabled ? b('on') : '仅手动' : status }}</span>
          <span v-else class="state" :class="{active:routing && routing.config.mode!=='manual'}">
            {{ routing ? r(routing.config.mode) : status }}
          </span>
        </header>
        <p>{{ b(key+'Desc') }}</p>
        <div v-if="controls?.[key]" class="runtime">
          <small>模型 · {{ modelName(key) }}</small>
          <small>执行中 {{ controls[key].running }}　排队 {{ controls[key].queued }}　失败 {{ controls[key].failed }}</small>
          <div class="actions">
            <button v-for="(label,state) in actions" :key="state"
              :disabled="changing || controls[key].state===state || (controls[key].state==='stopped' && state==='paused')"
              @click="change(key,state)">{{ state==='running' && controls[key].state==='paused'?'继续':label }}</button>
          </div>
        </div>
        <footer>
          <button v-if="key==='fact' && fact?.pending" class="pending" @click="fact.open('pending')">待处理冲突 {{ fact.pending }}</button>
          <button v-for="(icon,tabKey) in icons" :key="tabKey" @click="open(key,tabKey)">
            <t-icon :name="icon" /> {{ b(tabKey) }}
          </button>
        </footer>
      </article>
    </div>
    <RoutingAgentPanel ref="routePanel" embedded @refresh="load" />
    <FactAgentPanel v-if="routing" ref="fact" :routing="routing" />
  </section>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { get, put } from '@/utils/request'
import { getRoutingAgent, type RoutingAgent } from '@/api/document-library'
import RoutingAgentPanel from '../knowledge/components/RoutingAgentPanel.vue'
import FactAgentPanel from './FactAgentPanel.vue'

defineProps<{ matches: string[] }>()
const { t } = useI18n()
const b = (k: string) => t('documentLibrary.business.' + k)
const r = (k: string) => t('documentLibrary.routing.' + k)
const icons = { settings: 'setting', test: 'play-circle', history: 'history' }
type Tab = keyof typeof icons
const routePanel = ref<InstanceType<typeof RoutingAgentPanel>>()
const fact = ref<InstanceType<typeof FactAgentPanel>>()
const closed = ref(false)
const loading = ref(false)
const routing = ref<RoutingAgent>()
const status = computed(() => loading.value ? '…' : b('unavailable'))
async function load() {
  loading.value = true
  try {
    routing.value = (await getRoutingAgent()).data
  } catch {
    routing.value = undefined
  } finally {
    loading.value = false
  }
}
function open(key: string, tab: Tab) {
  if (key === 'fact') fact.value?.open(tab)
  if (key === 'routing') routePanel.value?.open(tab)
}
type State='running'|'paused'|'stopped'
type Status={state:State;running:number;queued:number;failed:number}
const actions={running:'启动',paused:'暂停',stopped:'停止'} as const
const controls=ref<Record<string,Status>>()
const controlError=ref(false),changing=ref(false)
const controlURL='/api/v1/document-library/business-agents'
let timer:ReturnType<typeof setInterval>
let sequence=0
function modelName(key:string){
  const ids=key==='fact'?fact.value?.modelIds:[routing.value?.config.model_id]
  return [...new Set(ids?.map(id=>id?routing.value?.models.find(m=>m.id===id)?.name||'模型不可用':routing.value?.fallback||'未配置'))].join(' / ')||'—'
}
async function refreshControls(){
  const seq=++sequence
  try{
    const res=await get<{data:Record<string,Status>}>(controlURL)
    if(seq===sequence){controls.value=res.data;controlError.value=false}
  }catch{if(seq===sequence){controlError.value=true;controls.value=undefined}}
}
async function change(agent:string,state:State){
  if(changing.value)return
  if((agent==='all'||state==='stopped')&&!window.confirm('确认'+actions[state]+(agent==='all'?'全部业务智能体':b(agent))+'的后台调度？'+(state==='stopped'?'未完成任务将保留，已发出的外部请求可能仍计费。':'')))return
  changing.value=true
  try{
    await put(controlURL,{agent,state})
    await refreshControls()
  }catch{MessagePlugin.error('调度设置失败，请重试')}
  finally{changing.value=false}
}
onMounted(()=>{
  void load()
  void refreshControls()
  timer=setInterval(()=>{if(!document.hidden&&!closed.value&&!changing.value)void refreshControls()},15000)
})
onBeforeUnmount(()=>{clearInterval(timer);++sequence})
</script>

<style scoped>
.business{margin-bottom:20px;color:var(--td-text-color-primary)}
button{font:inherit;color:inherit;border:0;background:transparent;cursor:pointer;display:inline-flex;align-items:center;gap:6px;padding:0}
button:hover{color:var(--td-brand-color)}
.control-bar,.actions{display:flex;align-items:center;gap:8px;flex-wrap:wrap}
.control-bar{justify-content:space-between;max-width:1275px;margin-bottom:12px}
.actions button{font-size:12px;border:1px solid var(--td-component-stroke);padding:4px 10px;border-radius:6px}
.actions button:first-child:enabled{color:var(--td-brand-color)}
.actions button:last-child:enabled:hover{color:var(--td-error-color)}
.actions button:disabled{cursor:default;color:var(--td-text-color-disabled)}
.runtime{display:grid;gap:5px;margin-bottom:12px;overflow-wrap:anywhere}
.runtime .actions{margin-top:5px}
article{display:flex;flex-direction:column}
article footer{margin-top:auto}
.group{color:var(--td-text-color-secondary);font-size:13px;margin:4px 0 12px}
.cards{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,310px),1fr));gap:14px;max-width:1275px}
.fact .symbol{color:#8354bb;background:#f1ebff}
.fact footer{gap:14px}
.pending{color:var(--td-warning-color)}
article{border:1px solid var(--td-component-stroke);border-radius:12px;padding:16px 18px 12px;background:var(--td-bg-color-container)}
header,footer{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
.symbol{display:grid;place-items:center;border-radius:9px;width:34px;height:34px;color:#04845e;background:#e4f7ef}
.state{margin-left:auto;font-size:12px;color:var(--td-text-color-secondary)}
.active{color:var(--td-brand-color)}
.state:before{content:'';display:inline-block;width:6px;height:6px;border-radius:50%;background:currentColor;margin-right:5px;vertical-align:middle}
p,small{color:var(--td-text-color-secondary);line-height:1.65}
p{font-size:13px;margin:12px 0 16px}
footer{border-top:1px solid var(--td-component-stroke);padding-top:11px;color:var(--td-text-color-secondary);font-size:13px}
footer{gap:24px}
</style>
