<template>
  <t-button size="small" variant="outline" @click="open">冲突核查</t-button>
  <t-drawer v-model:visible="visible" header="知识冲突核查" :size="current?.State==='source' ? 'min(840px, 96vw)' : 'min(560px, 96vw)'" :footer="false">
    <div class="review">
      <h3>{{ page.title }} · V{{ page.version }}</h3>
      <p>对照此页与引用的有效原文片段。核查会调用当前模型，仅确认修正时写入 Wiki。</p>
      <t-alert v-if="error" theme="warning" :message="error" />
      <t-alert v-if="stale" theme="warning"  :message="current?.RuleVersion!==2?'旧规则，待重新核查。无需先修改原件。':'页面或来源已变化，下方为历史结论，请重新核查。'" />
      <t-button :disabled="!loaded || !!busy" :loading="busy==='check'" @click="run('check')">
        {{ history.length ? '重新核查' : '检测本页冲突' }}
      </t-button>
      <template v-if="current && result">
        <div class="headline"><t-tag :theme="current.State==='clear' && !stale?'success':'warning'">{{ labels[current.State] }}</t-tag>
          <small>{{ format(current.CreatedAt) }}</small></div>
        <p>{{ result.Reason }}</p>
        <t-alert v-if="last?.Observation" theme="info" :message="'复检暂无法确认，保留原冲突。'+last.Observation" />
        <template v-if="(current.State==='source' || current.State==='wiki') && result.Subject && result.Metric">
          <strong>{{ result.Subject }} · {{ result.Metric }}</strong>
          <small>相同条件 · {{ result.Scope }}</small>
          <div class="values"><span>{{ result.Left }}</span><span>与</span><span>{{ result.Right }}</span></div>
        </template>
        <template v-if="current.State==='wiki'">
          <h4>Wiki 原句</h4>
          <div class="before">{{ result.Before }}</div>
          <div v-if="canApply && !stale" class="after">建议改为 {{ result.After }}</div>
          <small v-else-if="!stale">无法安全替换这段文字，请人工核对。</small>
        </template>
        <h4>来源对照</h4>
        <div class="evidence">
        <article v-for="(source,i) in last?.Sources" :key="i">
          <t-tag v-if="current.State==='source' && source.ID===result.Target" theme="warning">建议优先核对</t-tag>
          <button type="button" @click="emit('source',source.KnowledgeID)">{{ source.FileName }} ↗</button>
          <small>{{ source.Version ? 'V'+source.Version+' · ' : '' }}原文片段 #{{ source.ChunkIndex+1 }}</small>
          <blockquote>{{ source.Content }}</blockquote>
        </article>
        </div>
        <t-popconfirm v-if="canApply && current.State==='wiki' && !stale" content="确认按上方建议替换这一处 Wiki 正文并复检？原文件不变。" @confirm="run('apply')">
          <t-button :disabled="!!busy" :loading="busy==='apply'">确认修正并复检</t-button>
        </t-popconfirm>
        <template v-if="current.State==='source' && !stale">
          <p>核实双方原件，在文档库找到有误文件，打开「版本历史」上传新版并确认生效。等待同步完成后回到本页复检。</p>
          <router-link to="/platform/documents">打开文档库 ↗</router-link>
        </template>
        <p v-if="current.State==='applied'">Wiki 已保存，需复检通过后结案。</p>
        <h4>核查记录</h4>
        <div class="log" v-for="item in history" :key="item.ID">
          <span>{{ item.RuleVersion===2?labels[item.State]:'旧规则 · '+labels[item.State] }} · V{{ item.Version }}</span>
          <small :title="item.Actor">{{ format(item.CreatedAt) }} · {{ item.Actor.slice(0,8) }}</small>
        </div>
      </template>
    </div>
  </t-drawer>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { post } from '@/utils/request'
import type { WikiPage } from '@/api/wiki'

const props = defineProps<{page:WikiPage, kb:string, refresh:()=>Promise<boolean>}>()
const emit = defineEmits<{(e:'source', id:string):void}>()
const route=useRoute()
onMounted(()=>{ if(route.query.review==='1' && route.query.slug===props.page.slug)void open() })
type Entry = {ID:string, Version:number, RuleVersion:number, State:string, Actor:string, CreatedAt:string}
type Report = {Observation?:string, Result:{Subject?:string,Metric?:string,Scope?:string,Left?:string,Right?:string,Reason:string, Target:string, Before:string, After:string}, Sources:{ID:string,KnowledgeID:string,FileName:string,Version:number,ChunkIndex:number,Content:string}[]}
const labels:Record<string,string>={wiki:'待确认修正',source:'待核对原件',uncertain:'证据不足',applied:'待复检',clear:'本页引用核查通过'}
const visible=ref(false), loaded=ref(false), busy=ref(''), error=ref('')
const history=ref<Entry[]>([]), last=ref<Report>()
const current=computed(()=>history.value[0])
const result=computed(()=>last.value?.Result)
const canApply=ref(false), outdated=ref(false)
const stale=computed(()=>current.value && (outdated.value || current.value.Version!==props.page.version))
const format=(s:string)=>new Date(s).toLocaleString()
function request(Action:string){
  return post('/api/v1/knowledgebase/'+props.kb+'/wiki/fact-review',
    {Slug:props.page.slug, Version:props.page.version, Previous:current.value?.ID || '', Action},{timeout:170000})
}
async function read(){
  const res=await request('history')
  history.value=res.data.history || []
  last.value=res.data.last
  canApply.value=!!res.data.can_apply
  outdated.value=!!res.data.stale
  loaded.value=true
}
async function open(){
  visible.value=true
  if(busy.value)return
  loaded.value=false
  history.value=[]
  last.value=undefined
  await run('history')
}
async function run(action:string){
  if(busy.value)return
  busy.value=action
  error.value=''
  try{
    if(action==='apply'){
      await request('apply')
      if(!await props.refresh())throw new Error('修正已保存，请刷新页面并复检')
      await read()
      busy.value='check'
    }
    if(action!=='history')await request('check')
    await read()
  }catch(e:any){
    error.value=e?.message || '未完成核查，请刷新后重试'
    if(action!=='history')await read().catch(()=>{loaded.value=false})
  }finally{busy.value=''}
}
</script>

<style scoped>
.values{display:grid;grid-template-columns:1fr auto 1fr;align-items:center;gap:10px}
.values span:not(:nth-child(2)){padding:10px;border-radius:6px;background:var(--td-bg-color-secondarycontainer);font-weight:600}
.review{display:grid;gap:14px;line-height:1.65;overflow-wrap:anywhere;grid-template-columns:minmax(0,1fr)}
.review :is(p,h3,h4,blockquote){margin:0}
.review :is(small,p){color:var(--td-text-color-secondary)}
.evidence{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(275px,100%),1fr));gap:12px;align-items:start}
.review article{min-width:0;border:1px solid var(--td-component-border);border-radius:8px;padding:14px;display:grid;gap:6px}
.review article button{background:none;border:0;text-align:left;padding:0;color:var(--td-brand-color);cursor:pointer;white-space:normal;overflow-wrap:anywhere}
.headline,.log{display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap}
.before,.after,blockquote{padding:10px 14px;border-radius:6px;white-space:pre-wrap;background:var(--td-bg-color-secondarycontainer)}
.before{background:var(--td-error-color-1)}
.after{background:var(--td-success-color-1)}
</style>
