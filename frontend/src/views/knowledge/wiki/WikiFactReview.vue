<template>
  <t-button size="small" variant="outline" @click="open">冲突核查</t-button>
  <t-drawer v-model:visible="visible" header="知识冲突核查" size="min(560px, 96vw)" :footer="false">
    <div class="review">
      <h3>{{ page.title }} · V{{ page.version }}</h3>
      <p>对照此页与引用的有效原文片段。核查会调用当前模型，仅确认修正时写入 Wiki。</p>
      <t-alert v-if="error" theme="warning" :message="error" />
      <t-alert v-if="stale" theme="warning" message="页面已有新版，下方为历史结论，请重新核查。" />
      <t-button :disabled="!loaded || !!busy" :loading="busy==='check'" @click="run('check')">
        {{ history.length ? '重新核查' : '检测本页冲突' }}
      </t-button>
      <template v-if="current && result">
        <div class="headline"><t-tag :theme="current.State==='clear' && !stale?'success':'warning'">{{ labels[current.State] }}</t-tag>
          <small>{{ format(current.CreatedAt) }}</small></div>
        <p>{{ result.Reason }}</p>
        <template v-if="current.State==='wiki'">
          <h4>建议修正 Wiki 正文</h4>
          <div class="before">{{ result.Before }}</div>
          <div class="after">{{ result.After }}</div>
        </template>
        <h4>来源对照</h4>
        <article v-for="(source,i) in last?.Sources" :key="i">
          <t-tag v-if="current.State==='source' && source.ID===result.Target" theme="warning">建议优先核对</t-tag>
          <button type="button" @click="emit('source',source.KnowledgeID)">{{ source.FileName }} ↗</button>
          <small>{{ source.Version ? 'V'+source.Version+' · ' : '' }}原文片段 #{{ source.ChunkIndex+1 }}</small>
          <blockquote>{{ source.Content }}</blockquote>
        </article>
        <t-popconfirm v-if="current.State==='wiki' && !stale" content="确认按上方建议替换这一处 Wiki 正文并复检？原文件不变。" @confirm="run('apply')">
          <t-button :disabled="!!busy" :loading="busy==='apply'">确认修正并复检</t-button>
        </t-popconfirm>
        <template v-if="current.State==='source'">
          <p>核实双方原件，在文档库找到有误文件，打开「版本历史」上传新版并确认生效。等待同步完成后回到本页复检。</p>
          <router-link to="/platform/documents">打开文档库 ↗</router-link>
        </template>
        <p v-if="current.State==='applied'">Wiki 已保存，需复检通过后结案。</p>
        <h4>核查记录</h4>
        <div class="log" v-for="item in history" :key="item.ID">
          <span>{{ labels[item.State] }} · V{{ item.Version }}</span>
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
type Entry = {ID:string, Version:number, State:string, Actor:string, CreatedAt:string}
type Report = {Result:{Reason:string, Target:string, Before:string, After:string}, Sources:{ID:string,KnowledgeID:string,FileName:string,Version:number,ChunkIndex:number,Content:string}[]}
const labels:Record<string,string>={wiki:'待确认修正',source:'待核对原件',uncertain:'证据不足',applied:'待复检',clear:'本页引用核查通过'}
const visible=ref(false), loaded=ref(false), busy=ref(''), error=ref('')
const history=ref<Entry[]>([]), last=ref<Report>()
const current=computed(()=>history.value[0])
const result=computed(()=>last.value?.Result)
const stale=computed(()=>current.value && current.value.Version!==props.page.version)
const format=(s:string)=>new Date(s).toLocaleString()
function request(Action:string){
  return post('/api/v1/knowledgebase/'+props.kb+'/wiki/fact-review',
    {Slug:props.page.slug, Version:props.page.version, Previous:current.value?.ID || '', Action},{timeout:170000})
}
async function read(){
  const res=await request('history')
  history.value=res.data.history || []
  last.value=res.data.last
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
.review{display:grid;gap:14px;line-height:1.65;overflow-wrap:anywhere;grid-template-columns:minmax(0,1fr)}
.review :is(p,h3,h4,blockquote){margin:0}
.review :is(small,p){color:var(--td-text-color-secondary)}
.review article{border:1px solid var(--td-component-border);border-radius:8px;padding:14px;display:grid;gap:6px}
.review article button{background:none;border:0;text-align:left;padding:0;color:var(--td-brand-color);cursor:pointer;white-space:normal;overflow-wrap:anywhere}
.headline,.log{display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap}
.before,.after,blockquote{padding:10px 14px;border-radius:6px;white-space:pre-wrap;background:var(--td-bg-color-secondarycontainer)}
.before{background:var(--td-error-color-1)}
.after{background:var(--td-success-color-1)}
</style>
