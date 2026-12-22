<template>
  <div class="library">
    <header class="top">
      <div class="brand">
        <svg width="44" height="44" viewBox="0 0 44 44" aria-hidden="true">
          <rect width="44" height="44" rx="13" fill="var(--td-brand-color-light)" />
          <path d="M8 14a3 3 0 0 1 3-3h8l4 4h10a3 3 0 0 1 3 3v13H8Z" fill="#219a6b" />
          <rect x="12" y="16" width="21" height="12" rx="2" fill="white" />
          <path d="M8 21a2 2 0 0 1 2-2h24a2 2 0 0 1 2 2l-1 10a3 3 0 0 1-3 3H12a3 3 0 0 1-3-3Z" fill="#38bf88" />
          <path d="M18 26h8" stroke="white" stroke-width="2" stroke-linecap="round"/>
        </svg>
        <div><h1>{{ t('documentLibrary.title') }}</h1>
          <div class="muted">{{ w('overview', { n: docs.length, size: totalSize }) }}</div>
        </div>
      </div>
      <button class="icon" :title="t('common.refresh')" :aria-label="t('common.refresh')" @click="emit('refresh')"><t-icon name="refresh" /></button>
      <slot name="upload"/>
    </header>
    <slot name="queue"/>
    <div class="workspace">
      <nav>
        <section>
          <div class="caption">{{ w('browse') }}</div>
          <button v-for="item in groups" :key="item.key" :class="{ active: scope === item.key }" @click="selectView(item.key)">
            <t-icon :name="item.icon" /><span>{{ item.label }}</span><small>{{ item.count }}</small>
          </button>
        </section>
        <section v-if="folders.length">
          <div class="caption">{{ w('folders') }}</div>
          <button v-for="[path,count] in folders" :key="path" :title="path" :class="{ active: folder === path }"
            :style="{ paddingLeft: 10 + Math.min(4,path.split('/').length-1)*12 + 'px' }" @click="selectView('folder',path)">
            <t-icon name="folder" /><span>{{ path.split('/').pop() }}</span><small>{{ count }}</small>
          </button>
        </section>
        <section>
          <div class="caption">{{ w('types') }}</div>
          <button v-for="[type,count] in typeCounts" :key="type" :class="{active: kind === type}" @click="kind = type === kind ? '' : type">
            <i class="dot" :class="color(type)"/><span>{{ type }}</span><small>{{ count }}</small>
          </button>
          <span v-if="!typeCounts.length" class="muted">{{ t('common.noData') }}</span>
        </section>
        <section v-if="tags.length">
          <div class="caption">{{ w('tags') }}</div>
          <button v-for="name in tags" :key="name" :class="{active: tag === name}" @click="tag = name === tag ? '' : name">
            <t-icon name="tag" /><span>{{ name }}</span>
          </button>
        </section>
        <section v-if="canManage">
          <button :class="{active: bin}" @click="selectView('trash')">
            <t-icon name="delete" /><span>{{ t('documentLibrary.bin.title') }}</span><small>{{ trash.length }}</small>
          </button>
        </section>
      </nav>
      <section class="center">
        <div class="heading">
          <h2>{{ heading }}</h2><span class="number">{{ filtered.length + (scope === 'issues' ? pendingCount : 0) }}</span>
          <div class="spacer"/>
          <DocumentRouting v-if="!bin && editable && routing?.mode" ref="routerPanel" :config="routing" :admin="admin"
            :batch="checked.length ? checked : filtered" @refresh="emit('routed')" @links="doc => emit('links', doc)" />
          <button v-if="!bin" class="utility" :disabled="!filtered.length" @click="exportRows"><t-icon name="download" />{{ w('export') }}</button>
          <template v-else>
            <t-button size="small" variant="outline" :disabled="!recoverable.length" @click="ask('restore',recoverable)">{{ t('documentLibrary.bin.restoreAll') }}</t-button>
            <t-button v-if="canPurge" size="small" variant="outline" theme="danger" :disabled="!trash.length" @click="ask('purge',trash)">{{ t('documentLibrary.bin.clear') }}</t-button>
          </template>
        </div>
        <button v-if="!bin && enabled && (reviewCount || scope === 'review')" class="review-filter"
          :aria-pressed="scope === 'review'" @click="selectView(scope === 'review' ? 'all' : 'review')">
          <t-icon name="filter" />{{ r('pending') }} · {{ reviewCount }}<t-icon v-if="scope === 'review'" name="close" />
        </button>
        <slot v-if="scope === 'issues' && pendingCount" name="pending"/>
        <div v-show="scope !== 'issues' || !pendingCount || docs.some(problem)" class="tools">
          <t-input v-model="query" clearable class="search" :placeholder="w('find')" :aria-label="w('find')">
            <template #prefix-icon><t-icon name="search" /></template>
          </t-input>
          <t-select v-model="kind" :options="typeOptions" :aria-label="w('types')" style="width:115px" />
          <t-select v-model="tag" :options="tagOptions" :aria-label="w('tags')" style="width:115px" />
          <t-select v-model="sort" :options="orders" :aria-label="w('sort')" style="width:132px"/>
          <div class="switch">
            <button v-for="key in ['list','grid']" :key="key" class="icon" :class="{on:layout===key}" :title="w(key)" :aria-label="w(key)" :aria-pressed="layout===key" @click="layout=key">
              <t-icon :name="key==='list'?'view-list':'view-module'" />
            </button>
          </div>
        </div>
        <div v-if="checked.length" class="selection">
          <strong>{{ w('selected',{ n: checked.length }) }}</strong>
          <button v-if="!bin" @click="batchDownload" :disabled="zipping">{{ zipping ? w('packing') : t('knowledgeBase.batchDownload') }}</button>
          <button v-if="!bin && canManage" @click="ask('move',checked)">{{ w('move') }}</button>
          <button v-if="!bin && canManage" @click="ask('trash',checked)">{{ t('documentLibrary.bin.confirm') }}</button>
          <button v-if="bin" :disabled="checked.some(d=>d.purging)" @click="ask('restore',checked)">{{ t('documentLibrary.bin.restore') }}</button>
          <button v-if="bin && canPurge" class="danger" @click="ask('purge',checked)">{{ t('documentLibrary.bin.purge') }}</button>
          <button @click="ids=[]">{{ t('knowledgeBase.clearSelection') }}</button>
        </div>
        <div v-if="failed || loading || !filtered.length" v-show="failed || loading || scope !== 'issues' || !pendingCount || docs.some(problem)" class="blank">
          <t-loading v-if="loading"/>
          <template v-else>
            <t-icon :name="failed ? 'error-circle' : 'folder-open'" size="42px"/>
            <strong>{{ failed ? t('documentLibrary.loadFailed') : narrowed ? t('documentLibrary.noResults') : bin ? t('documentLibrary.bin.empty') : t('documentLibrary.empty') }}</strong>
            <t-button v-if="failed" @click="emit('refresh')">{{ t('common.retry') }}</t-button>
            <button v-else-if="narrowed" @click="selectView(bin?'trash':'all')">{{ w('reset') }}</button>
            <button v-else-if="editable && !bin" @click="emit('pick')">{{ t('documentLibrary.upload') }}</button>
          </template>
        </div>
        <template v-else>
          <div class="headrow row">
            <input type="checkbox" :aria-label="t('common.selectAll')" :checked="pageAll" :indeterminate="!pageAll && visible.some(isChecked)" @change="togglePage">
            <span>{{ t('documentLibrary.fileName') }}</span>
            <span v-if="!bin" class="kb-heading">{{ t('documentLibrary.linkKnowledgeBases') }}</span>
            <span class="status">{{ w('state') }}</span>
            <span class="size">{{ t('documentLibrary.fileSize') }}</span>
            <span class="date">{{ bin?t('documentLibrary.bin.time'):w('updated') }}</span>
            <span class="ops">{{ t('knowledgeBase.columnActions') }}</span>
          </div>
          <div class="items" :class="layout">
            <article v-for="doc in visible" :key="doc.id" class="row" :class="{focused: focus?.id===doc.id, checked:isChecked(doc)}" @click="inspect(doc)">
              <input v-model="ids" type="checkbox" :aria-label="doc.title" :value="doc.id" @click.stop>
              <div class="identity">
                <DocumentFileIcon :file-name="doc.file_name" />
                <div class="name">
                  <button class="doc-title" :title="doc.title" @click.stop="inspect(doc)"><t-icon v-if="pinned.includes(doc.id)" name="pin" />{{ doc.title }}</button>
                  <div class="meta"><b>V{{ doc.current_version }}</b>{{ extension(doc) }}
                    <component :is="editable && !bin ? 'button' : 'span'" class="labels doc-tags"
                      :title="editable && !bin ? t('documentLibrary.editTags') : w('tags')"
                      @click.stop="editable && !bin && emit('tags',doc)">
                      <span v-for="tagName in tagsFor(doc)" :key="tagName" class="chip">{{ tagName }}</span>
                      <span v-if="!tagsFor(doc).length" class="add">
                        <t-icon v-if="editable && !bin" name="add" />{{ editable && !bin ? w('tags') : '—' }}
                      </span>
                    </component>
                  </div>
                  <button v-if="!bin && enabled && doc.routing && doc.routing.state !== 'dismissed'" class="route-hint" :disabled="doc.routing.state === 'running'"
                    :title="doc.routing.reason" @click.stop="routerPanel?.review(doc)">
                    <t-icon :name="doc.routing.state === 'running' ? 'loading' : 'lightbulb'" />{{ routeLabel(doc) }}
                  </button>
                </div>
              </div>
              <component v-if="!bin" :is="editable ? 'button' : 'span'" class="labels doc-links"
                :title="t('documentLibrary.linkKnowledgeBases')" @click.stop="editable && emit('links',doc)">
                <span v-for="(name,i) in doc.link_names" :key="i" class="chip"><t-icon name="link"/>{{ name }}</span>
                <span v-if="(doc.link_count || 0) > (doc.link_names?.length || 0)" class="chip">
                  <t-icon name="link"/>{{ w('linkedCount',{n:(doc.link_count || 0) - (doc.link_names?.length || 0)}) }}
                </span>
                <span v-else-if="!doc.link_names?.length" class="add">
                  <t-icon v-if="editable" name="add" />{{ editable ? w('addLink') : t('documentLibrary.noLinkedKnowledgeBases') }}
                </span>
              </component>
              <span class="status" :class="{warn:problem(doc)}"><i/>{{ status(doc) }}</span>
              <span class="size">{{ formatFileSize(doc.file_size) }}</span>
              <time class="date" :title="date(timestamp(doc))">{{ date(timestamp(doc),true) }}</time>
              <div class="ops" @click.stop>
                <template v-if="!bin">
                  <button v-for="act in ['favorite','history','download']" :key="act" class="icon" :title="actionTitle(doc,act)" :aria-label="actionTitle(doc,act)" @click="run(doc,act)">
                    <t-icon :class="{star:act==='favorite' && starred.includes(doc.id)}" :name="act==='favorite' && starred.includes(doc.id) ? 'star-filled' : act==='favorite'?'star':act"/>
                  </button>
                </template>
                <button v-else-if="!doc.purging" class="utility" @click="ask('restore',[doc])">{{ t('documentLibrary.restore') }}</button>
                <button class="icon" :aria-label="w('details')" :title="w('details')" @click="inspect(doc)"><t-icon name="chevron-right" /></button>
              </div>
            </article>
          </div>
          <t-pagination v-model:current="page" v-model:page-size="pageSize" :total="filtered.length" :page-size-options="[10,20,50,100]" :show-jumper="false" :max-page-btn="5" size="small" @page-size-change="page=1"/>
        </template>
        <button v-if="editable && !bin" class="drop" @click="emit('pick')"><t-icon name="cloud-upload" size="21px"/>{{ w('drop') }}</button>
        <small v-if="legacy && docs.length>=500">{{ w('limit') }}</small>
      </section>
      <aside v-if="focus" :class="{opened: explicit}">
        <div class="heading"><h3>{{ w('details') }}</h3><div class="spacer"/>
          <button class="icon" :aria-label="t('documentLibrary.close')" @click="dismiss"><t-icon name="close"/></button>
        </div>
        <div class="art" :class="color(extension(focus))">
          <div class="paper"><DocumentFileIcon :file-name="focus.file_name"/></div>
        </div>
        <h3 class="title">{{ focus.title }}</h3>
        <t-alert v-if="focus.review_note" theme="warning" :message="w('reviewHold')" @click="emit('history',focus)" />
        <div class="meta"><b>V{{ focus.current_version }}</b>{{ formatFileSize(focus.file_size) }}<span class="status" :class="{warn:problem(focus)}"><i/>{{ status(focus) }}</span></div>
        <div v-if="!bin" class="quick">
          <t-button variant="outline" @click="run(focus,'download')"><t-icon name="download"/>{{ t('documentLibrary.download') }}</t-button>
          <button v-for="act in ['favorite','pin']" :key="act" :title="actionTitle(focus,act)" :aria-label="actionTitle(focus,act)" class="icon" @click="run(focus,act)">
            <t-icon :name="act==='favorite' ? starred.includes(focus.id)?'star-filled':'star':'pin'" :class="{star:act==='favorite'?starred.includes(focus.id):pinned.includes(focus.id)}"/>
          </button>
        </div>
        <dl>
          <dt>{{ t('documentLibrary.fileName') }}</dt><dd>{{ focus.file_name }}</dd>
          <template v-if="!bin && focus.effective_version !== undefined">
            <dt>{{ activation('effective') }}</dt><dd>{{ focus.effective_version ? 'V' + focus.effective_version : activation('inactive') }}</dd>
          </template>
          <dt>{{ w('folders') }}</dt><dd>/{{ focus.folder_path }}</dd>
          <dt>{{ bin?t('documentLibrary.bin.time'):w('updated') }}</dt><dd>{{ date(timestamp(focus)) }}</dd>
          <template v-if="bin"><dt>{{ t('documentLibrary.bin.actor') }}</dt><dd>{{ focus.deleted_by || '—' }}</dd></template>
          <template v-for="(value,key) in metadata(focus)" :key="key">
            <dt :title="key">{{ key }}</dt><dd>{{ value }}</dd>
          </template>
          <dt>{{ w('tags') }}</dt><dd>{{ tagsFor(focus).join(' · ') || '—' }}</dd>
          <template v-if="!legacy"><dt>{{ w('links') }}</dt><dd>{{ w('sync',{ n:focus.synced_count || 0,total:focus.link_count || 0 }) }}</dd></template>
        </dl>
        <section class="shortcuts">
          <template v-if="!bin">
            <button @click="run(focus,'history')"><t-icon name="history"/>{{ t('documentLibrary.versions') }}</button>
            <button v-if="!legacy" @click="emit('read',focus)"><t-icon name="browse"/>{{ w('preview') }}</button>
            <button v-if="editable && focus.business_metadata != null" @click="editFields(focus)"><t-icon name="edit"/>{{ w('business') }}</button>
            <button v-if="editable" @click="emit('tags',focus)"><t-icon name="tag"/>{{ t('documentLibrary.editTags') }}</button>
            <button v-if="editable" @click="emit('links',focus)"><t-icon name="link"/>{{ t('documentLibrary.linkKnowledgeBases') }}</button>
            <button v-if="canManage" @click="ask('move',[focus])"><t-icon name="folder"/>{{ w('move') }}</button>
            <button v-if="canManage" class="danger" @click="ask('trash',[focus])"><t-icon name="delete"/>{{ t('documentLibrary.bin.confirm') }}</button>
          </template>
          <template v-else>
            <button v-if="!focus.purging" @click="ask('restore',[focus])"><t-icon name="rollback"/>{{ t('documentLibrary.restore') }}</button>
            <button v-if="canPurge" class="danger" @click="ask('purge',[focus])"><t-icon name="delete"/>{{ t('documentLibrary.bin.purge') }}</button>
          </template>
        </section>
      </aside>
    </div>
    <t-dialog v-if="pending.length" :visible="true" :header="actionLabel" :close-on-overlay-click="false"
      :close-btn="!saving" :close-on-esc-key="!saving" :footer="false" @close="cancel">
      <t-alert v-if="action==='purge' || action==='trash'" :theme="action==='purge'?'error':'warning'" :message="w(action==='purge'?'erase':'keep')" />
      <p>{{ t('documentLibrary.bin.summary',{ count: pending.length, n:pending.reduce((sum,d)=>sum+d.current_version,0) }) }}</p>
      <ol><li v-for="d in pending" :key="d.id">{{ d.title }}</li></ol>
      <template v-if="action==='move'">
        <t-input v-model="destination" :placeholder="w('path')" clearable :disabled="saving"/>
        <div class="paths"><button @click="destination=''">/</button><button v-for="[path] in folders" :key="path" @click="destination=path">{{ path }}</button></div>
      </template>
      <t-input v-if="action==='purge'" v-model="confirmation" placeholder="DELETE" :disabled="saving"/>
      <footer>
        <span v-if="saving">{{ done }} / {{ pending.length }}</span>
        <t-button theme="default" :disabled="saving" @click="cancel">{{ t('common.cancel') }}</t-button>
        <t-button :theme="action==='purge'||action==='trash'?'danger':'primary'" :loading="saving" :disabled="action==='purge' && confirmation!=='DELETE'" @click="apply">{{ actionLabel }}</t-button>
      </footer>
    </t-dialog>
    <t-dialog v-if="editing" :visible="!!editing" :header="w('business')" :confirm-btn="{ loading: submitting, disabled: invalid }" @confirm="submitFields" @close="editing = undefined">
      <p>{{ editing.title }}</p>
      <p>{{ w('fieldHint') }}</p>
      <div v-for="(field,i) in fields" :key="i" style="display:flex;gap:8px;margin:12px 0">
        <t-input v-model="field.key" :placeholder="w('fieldName')" style="width:36%" />
        <t-input v-model="field.value" :placeholder="w('fieldValue')" style="flex:1"/>
        <t-button variant="text" :aria-label="w('removeField')" @click="fields.splice(i,1)"><t-icon name="delete"/></t-button>
      </div>
      <t-button variant="outline" :disabled="fields.length>=20" @click="fields.push({key:'',value:''})">＋ {{ w('addField') }}</t-button>
      <p v-if="invalid" role="alert">{{ w('invalidField') }}</p>
    </t-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { updateBusinessMetadata, downloadDocumentVersion, manageLibrary, type LibraryDocument as Doc, type LibraryAction } from '@/api/document-library'
import { formatFileSize } from '@/utils/files'
import { csv, extension, folderTree, tagsFor } from '../documentWorkspace'
import DocumentRouting from './DocumentRouting.vue'
import { recommendations, needsReview } from '../documentRouting'
import type { RoutingSettings } from '@/api/document-library'
import DocumentFileIcon from './DocumentFileIcon.vue'

const props = defineProps<{
  pendingCount: number
  routing?: RoutingSettings; admin: boolean; docs: Doc[]; trash: Doc[]; loading: boolean; failed: boolean; editable: boolean
  legacy: boolean; canManage: boolean; canPurge: boolean; storageKey: string
}>()
const emit = defineEmits<{ routed: []; visible: [Doc[]]; refresh: []; pick: []; tags: [Doc]; links: [Doc]; history: [Doc]; read: [Doc] }>()
const { t } = useI18n()
const w = (key:string, data:Record<string,string|number>={}) => t('documentLibrary.desk.' + key, data)
const r = (key:string) => t('documentLibrary.routing.' + key)
const editing = ref<Doc>()
watch(() => props.storageKey, () => { editing.value = undefined })
const submitting = ref(false)
const fields = ref<{key:string;value:string}[]>([])
function metadata(doc: Doc): Record<string,string> {
  return JSON.parse(doc.business_metadata || '{}')
}
function editFields(doc: Doc) {
  fields.value = Object.entries(metadata(doc)).map(([key,value]) => ({key,value}))
  if (!fields.value.length) fields.value.push({key:'',value:''})
  editing.value = doc
}
const bytes = new TextEncoder()
const invalid = computed(() => {
  const keys = fields.value.map(f => f.key.trim())
  return new Set(keys).size !== keys.length || fields.value.some(({key,value}) =>
    !key.trim() || !value.trim() || bytes.encode(key.trim()).length > 64 || bytes.encode(value.trim()).length > 1000)
})
async function submitFields() {
  if (!props.editable || invalid.value || !editing.value || submitting.value) return
  submitting.value = true
  try {
    await updateBusinessMetadata(editing.value, Object.fromEntries(fields.value.map(f => [f.key.trim(),f.value.trim()])))
    editing.value = undefined
    emit('refresh')
  } catch (error:any) {
    MessagePlugin.error(error?.message || t('documentLibrary.tagsFailed'))
  } finally {
    submitting.value = false
  }
}
const routerPanel = ref<InstanceType<typeof DocumentRouting>>()
const enabled = computed(() => props.editable && !!props.routing?.mode && props.routing.mode !== 'manual')
const reviewCount = computed(() => enabled.value ? props.docs.filter(d => needsReview(d,props.routing!)).length : 0)
function routeLabel(doc: Doc) {
  const state = doc.routing?.state
  if (state === 'running' && doc.routing?.queued) return r('waitingSlot')
  if (state === 'failed' || state === 'running') return r(state)
  const names = recommendations(doc,props.routing!).map(item => (item.name === 'media' ? r('media') : item.name)+' '+item.score+'%')
  return names.length ? (state === 'link_failed' ? r('linkFailed') : r('suggest'))+' · '+names.join(' + ') : r('uncertain')
}
const scope = ref('all')
watch(enabled, active => { if (!active && scope.value === 'review') selectView('all') })
const folder = ref('')
const bin = computed(() => scope.value === 'trash')
const pool = computed(() => bin.value ? props.trash : props.docs)
const recoverable = computed(() => props.trash.filter(d=>!d.purging))
const totalSize = computed(()=>formatFileSize(props.docs.reduce((n,d)=>n+Number(d.file_size),0)))
const query = ref('')
const tag = ref('')
const kind = ref('')
const sort = ref('newest')
const page = ref(1)
const pageSize = ref(20)
const ids = ref<string[]>([])
const focused = ref('')
const explicit = ref(false)
const hidden = ref(false)
const zipping = ref(false)
let mounted = true
onBeforeUnmount(()=>{ mounted = false })

function preference<T>(key:string, initial:T) {
  const name = 'weknora.documents.' + props.storageKey + '.' + key
  let value = initial
  try {
    const saved = JSON.parse(localStorage.getItem(name) || 'null')
    if (Array.isArray(initial) ? Array.isArray(saved) && saved.every(v=>typeof v==='string') : ['list','grid'].includes(saved)) value = saved
  } catch { /* Private browsing */ }
  const state = ref(value)
  watch(state, next => { try {localStorage.setItem(name, JSON.stringify(next))} catch { /* Session only */ } })
  return state
}
const layout = preference('layout','list')
const starred = preference<string[]>('stars',[])
const pinned = preference<string[]>('pins',[])
const recent = preference<string[]>('recent',[])
const problem = (d:Doc)=>!!d.review_note || d.parse_status==='parse_failed' || Number(d.failed_count)>0
const activation = (key:string)=>t('documentLibrary.activation.'+key)
const status = (d:Doc)=> !bin.value && d.effective_version && d.effective_version===d.current_version && !problem(d)
  ? activation('effective')
  : w(d.purging?'purging':bin.value?'recycled':d.review_note?'reviewHold':d.parse_status==='parse_failed'?'failed':Number(d.failed_count)>0?'syncFailed':d.parse_status==='ready'?'ready':'processing')
const groups = computed(()=>[
  ['all','folder-open',props.docs.length],
  ['recent','time',props.docs.filter(d=>recent.value.includes(d.id)).length],
  ['favorite','star',props.docs.filter(d=>starred.value.includes(d.id)).length],
  ['multi','history',props.docs.filter(d=>d.current_version>1).length],
  ['issues','error-circle',props.docs.filter(problem).length + props.pendingCount],
].map(([key,icon,count])=>({key:String(key),icon:String(icon),label:w(String(key)),count})))
const heading = computed(()=> scope.value==='review'?r('pending'):bin.value?t('documentLibrary.bin.title'):folder.value || groups.value.find(g=>g.key===scope.value)?.label)
const folders = computed(()=>folderTree(props.docs))
const tags = computed(()=>[...new Set(pool.value.flatMap(tagsFor))].sort())
const typeCounts = computed(()=>{
  const counts = new Map<string, number>()
  for(const d of pool.value) counts.set(extension(d),(counts.get(extension(d))||0)+1)
  return [...counts].sort(([a],[b])=>a.localeCompare(b))
})
const typeOptions = computed(()=>[{value:'',label:t('documentLibrary.bin.allTypes')},...typeCounts.value.map(([value])=>({value,label:value}))])
const tagOptions = computed(()=>[{value:'',label:t('knowledgeBase.allTags')},...tags.value.map(value=>({value,label:value}))])
const orders = computed(()=>['newest','oldest','name','largest','version'].map(value=>({value,label:w(value)})))
const narrowed = computed(()=>!!(query.value || kind.value || tag.value || (!bin.value && scope.value!=='all')))
const timestamp = (d:Doc)=>d.recycled_at || d.updated_at
function date(value:string,short=false) {
  const dt = new Date(value)
  return Number.isNaN(dt.getTime())?'—':short ? dt.toLocaleDateString() : dt.toLocaleString()
}
function color(ext:string) {
  if (/^(XLSX?|CSV|ET)$/.test(ext)) return 'jade'
  if (/^(PDF|PPTX?|DPS)$/.test(ext)) return 'coral'
  return /^(DOCX?|WPS)$/.test(ext)?'blue':'purple'
}
const filtered = computed(()=>{
  const term = query.value.trim().toLowerCase()
  return pool.value.filter(d=>{
    if (scope.value==='review' && (!props.routing || !needsReview(d,props.routing))) return false
    if (scope.value==='recent' && !recent.value.includes(d.id)) return false
    if (scope.value==='favorite' && !starred.value.includes(d.id)) return false
    if (scope.value==='multi' && d.current_version<2) return false
    if (scope.value==='issues' && !problem(d)) return false
    if (folder.value && d.folder_path!==folder.value && !d.folder_path?.startsWith(folder.value+'/')) return false
    if (kind.value && kind.value!==extension(d)) return false
    if (tag.value && !tagsFor(d).includes(tag.value)) return false
    return !term || [d.title,d.file_name,d.folder_path,d.deleted_by,...tagsFor(d),...Object.entries(metadata(d)).flat()].some(v=>v?.toLowerCase().includes(term))
  }).sort((a,b)=>{
    if (!bin.value) {
      const pin = Number(pinned.value.includes(b.id))-Number(pinned.value.includes(a.id))
      if (pin) return pin
      if(scope.value==='recent' && sort.value==='newest') return recent.value.indexOf(a.id)-recent.value.indexOf(b.id)
    }
    if (sort.value==='name') return a.title.localeCompare(b.title)
    if (sort.value==='largest') return b.file_size-a.file_size
    if (sort.value==='version') return b.current_version-a.current_version
    return (Date.parse(timestamp(b))-Date.parse(timestamp(a)))*(sort.value==='oldest'?-1:1)
  })
})
const visible = computed(()=>filtered.value.slice((page.value-1)*pageSize.value,page.value*pageSize.value))
const focus = computed(()=>hidden.value ? undefined : visible.value.find(d=>d.id===focused.value) || visible.value[0])
watch(visible, rows => {
  if (!bin.value) emit('visible', rows)
}, { immediate: true })
const isChecked = (d:Doc)=>ids.value.includes(d.id)
const checked = computed(()=>filtered.value.filter(isChecked))
const pageAll = computed(()=>visible.value.length>0 && visible.value.every(isChecked))
watch([scope,folder,tag,kind,query,sort],()=>{ page.value=1; ids.value=[]; focused.value=''; explicit.value=false })
watch(()=>filtered.value.length,n=>{ page.value=Math.min(page.value,Math.ceil(n/pageSize.value)||1) })
watch(()=>props.docs,()=>{
  if(folder.value && !folders.value.some(([p])=>p===folder.value)) selectView('all')
  if(!tags.value.includes(tag.value)) tag.value=''
  if(!typeCounts.value.some(([k])=>k===kind.value)) kind.value=''
})
function togglePage() {
  const next = new Set(ids.value)
  for (const row of visible.value) pageAll.value ? next.delete(row.id) : next.add(row.id)
  ids.value = [...next]
}
function selectView(key:string,path=''){
  scope.value=key
  folder.value=path
  query.value=tag.value=kind.value=''
  hidden.value=false
}
function dismiss(){explicit.value=false;hidden.value=true}
function inspect(d:Doc) {
  focused.value=d.id
  hidden.value=false
  explicit.value=true
  if(!bin.value) recent.value=[d.id,...recent.value.filter(id=>id!==d.id)].slice(0,50)
}
function actionTitle(d:Doc,act:string) {
  if(act==='history') return t('documentLibrary.versions')
  if(act==='download') return t('documentLibrary.download')
  if(act==='pin') return w(pinned.value.includes(d.id)?'unpin':'pin')
  return w(starred.value.includes(d.id)?'unstar':'star')
}
function run(d:Doc,act:string){
  if(act==='history') emit('history',d)
  else if(act==='download') void download([d])
  else {
    const list=act==='pin'?pinned:starred
    list.value=list.value.includes(d.id)?list.value.filter(id=>id!==d.id):[d.id,...list.value]
  }
}
function save(blob:Blob,name:string){
  const anchor=document.createElement('a')
  anchor.href=URL.createObjectURL(blob)
  anchor.download=name
  anchor.click()
  setTimeout(()=>URL.revokeObjectURL(anchor.href),30000)
}
function exportRows(){
  const rows=checked.value.length?checked.value:filtered.value
  const header=[w('name'),t('documentLibrary.fileName'),w('version'),w('folders'),w('tags'),w('updated'),w('state'),'Bytes']
  const data=rows.map(d=>[d.title,d.file_name,d.current_version,d.folder_path||'',tagsFor(d).join(', '),date(d.updated_at),status(d),d.file_size])
  save(new Blob([csv([header,...data])],{type:'text/csv;charset=utf-8'}),t('documentLibrary.title')+'.csv')
}
function batchDownload(){void download(checked.value)}
async function download(rows:Doc[]){
  if(zipping.value || !rows.length) return
  if(rows.length>1 && rows.reduce((n,d)=>n+Number(d.file_size),0)>250*1024*1024) return MessagePlugin.warning(w('tooLarge'))
  zipping.value=true
  try {
    const zip=rows.length>1?new (await import('jszip')).default():null
    for (const [i,d] of rows.entries()){
      if(!mounted) return
      const blob=await downloadDocumentVersion(d.id,d.current_version)
      if(!mounted) return
      if(zip) zip.file((i+1)+'-'+d.file_name.replace(/[\\/]/g,'_'),blob)
      else save(blob,d.file_name)
    }
    if(zip){
      const blob=await zip.generateAsync({type:'blob'})
      if(mounted) save(blob,t('documentLibrary.title')+'.zip')
    }
  } catch { MessagePlugin.error(t('documentLibrary.downloadFailed')) }
  finally { zipping.value=false }
}

const pending=ref<Doc[]>([])
const action=ref<LibraryAction>('move')
const confirmation=ref('')
const destination=ref('')
const saving=ref(false)
const done=ref(0)
const actionLabel=computed(()=>action.value==='move'?w('move'):t('documentLibrary.bin.'+({trash:'confirm',restore:'restore',purge:'purge'} as const)[action.value]))
function ask(next:LibraryAction,rows:Doc[]){
  if(saving.value || !props.canManage || (next==='purge' && !props.canPurge)) return
  pending.value=[...rows]
  action.value=next
  destination.value=rows[0]?.folder_path||''
  confirmation.value=''
}
function cancel(){if(!saving.value) pending.value=[]}
async function apply(){
  if(!mounted || saving.value || !props.canManage || !pending.value.length || (action.value==='purge' && (!props.canPurge || confirmation.value!=='DELETE'))) return
  saving.value=true
  done.value=0
  try {
    const path=destination.value
    while(mounted && done.value<pending.value.length){
      const batch=pending.value.slice(done.value,done.value+(action.value==='purge'?10:100))
      await manageLibrary(action.value,batch,path,confirmation.value)
      done.value+=batch.length
    }
    if(mounted) MessagePlugin.success(w('completed',{n:done.value}))
  } catch (e:any) {
    if(mounted) MessagePlugin.error(done.value+' / '+pending.value.length+' · '+(e?.message || t('documentLibrary.bin.incomplete')))
  } finally {
    saving.value=false
    pending.value=[]
    ids.value=[]
    if(mounted) emit('refresh')
  }
}
</script>
<style scoped lang="less">
.library {
  --line:var(--td-component-border);
  --soft:var(--td-bg-color-secondarycontainer);
  --muted:var(--td-text-color-secondary);
  --primary:var(--td-brand-color);
  --tint:color-mix(in srgb,var(--primary) 7%,var(--td-bg-color-container));
  --ink:color-mix(in srgb,var(--primary) 72%,var(--td-text-color-primary));
  display:flex; flex-direction:column; min-height:100%; font-size:13px;
}
.top,.brand,.heading,.tools,.quick,.identity,.meta,.selection,.ops,footer,.switch,.drop,button {display:flex;align-items:center;gap:10px}
.top {padding:22px 28px 20px; flex-wrap:wrap; border-bottom:1px solid var(--line)}
.brand {gap:13px; margin-right:auto}
h1,h2,h3 {margin:0;line-height:1.45;font-weight:630}
h1 {font-size:21px} h2 {font-size:17px; overflow-wrap:anywhere} h3 {font-size:15px}
.muted,small,.meta,.caption,.size,time,dt {color:var(--muted);font-size:12px}
button {cursor:pointer;font:inherit;background:none;color:inherit;border:0;padding:0}
button:disabled {cursor:default;opacity:.55}
button:focus-visible,input:focus-visible {outline:2px solid var(--primary);outline-offset:1px}
.icon {justify-content:center;width:29px;height:29px;flex:none;border-radius:7px;font-size:16px;color:var(--muted)}
.icon:hover,.utility:hover,.selection button:hover,.name .doc-title:hover {color:var(--ink)}
.icon:hover,nav button:hover,.shortcuts button:hover {background:var(--soft)}
.utility {font-size:12px;gap:5px;color:var(--muted)}
.workspace {flex:1;display:grid;grid-template-columns:198px minmax(0,1fr);align-items:start;position:relative}
.workspace:has(aside) {grid-template-columns:198px minmax(0,1fr) 288px}
nav,aside {padding:18px 14px;box-sizing:border-box;align-self:stretch}
nav {border-right:1px solid var(--line);background:color-mix(in srgb,var(--soft) 35%,transparent)}
nav section+section {border-top:1px solid var(--line);margin-top:16px;padding-top:15px}
.caption {margin:2px 10px 9px;font-weight:500}
nav button,.shortcuts button {border-radius:7px;width:100%;padding:10px;min-height:37px;text-align:left}
nav button+button {margin-top:2px}
nav button span,.name .doc-title,.meta > span:not(.status):not(.labels) {overflow:hidden;white-space:nowrap;text-overflow:ellipsis;display:block;text-align:left}
nav button small {margin-left:auto;font-variant-numeric:tabular-nums}
nav .active,nav .active:hover {background:var(--td-brand-color-light);font-weight:600;color:var(--ink)}
nav .active small {color:inherit}
nav :deep(.t-icon),.shortcuts :deep(.t-icon) {font-size:16px;flex:none}
.dot,.status i {width:7px;height:7px;border-radius:50%;background:var(--accent);flex:none}
.dot {margin:0 5px}
.blue {--accent:#5482da}.jade {--accent:#23ae82}.coral {--accent:#ed785b}.purple {--accent:#9177da}
.center {min-width:0;padding:22px 24px;container:files / inline-size}
.spacer {flex:1}
.heading,.selection,.tools {flex-wrap:wrap}
.number,.meta b {border-radius:6px;padding:2px 7px;font-size:12px;background:var(--td-brand-color-light);color:var(--ink);font-weight:550}
.tools {margin:18px 0 16px;gap:8px}
.tools .search {flex:1;min-width:165px}
.switch {background:var(--soft);padding:3px;gap:2px;border-radius:7px}
.switch button {height:26px;width:30px}
.switch .on {background:var(--td-bg-color-container);box-shadow:0 1px 4px #10273a1c;color:var(--ink);border-radius:5px}
.selection {margin:8px 0;background:var(--tint);color:var(--ink);gap:18px;padding:10px;border-radius:7px}
.row {display:grid;grid-template-columns:16px minmax(0,1fr) 90px 70px 86px 124px;align-items:center;gap:10px;padding:15px 12px;border-bottom:1px solid var(--line)}
@container files (min-width:901px) {
  .row:has(> .kb-heading),.list .row:has(> .doc-links) {
    grid-template-columns:16px minmax(0,1fr) clamp(146px,17%,224px) 90px 68px 86px 124px;
  }
}
.labels,.chip,.add { display:flex; align-items:center; gap:4px; min-width:0; max-width:100%; }
.labels { flex-wrap:wrap; font-size:12px; text-align:left; }
.chip,.add { padding:2px 7px; line-height:17px; border-radius:5px; overflow-wrap:anywhere; }
.chip { background:var(--td-brand-color-light); color:var(--ink); }
.doc-tags .chip { background:var(--td-bg-color-secondarycontainer); color:var(--td-text-color-secondary); }
.doc-tags { flex:1; }
.doc-links { justify-self:start; }
.labels :deep(.t-icon) { flex:none; font-size:13px; color:inherit; }
.add { color:var(--muted); }
button.labels:hover .add,button.labels:hover .chip { color:var(--ink); background:var(--td-brand-color-light); box-shadow:inset 0 0 0 1px var(--primary); }
.grid .doc-links { width:100%; }
@container files (max-width:900px) {
  .kb-heading { display:none; }
  .list .doc-links { grid-column:2/-1; grid-row:2; margin-left:44px; }
  .list .row:has(.doc-links) { row-gap:5px; }
}
.headrow {background:var(--soft);color:var(--muted);border-radius:8px;border:0;font-size:12px;padding-block:10px}
article {cursor:pointer}
article:hover,.grid article:hover {background:color-mix(in srgb,var(--soft) 55%,transparent)}
article.focused,article.checked {background:var(--tint)}
.list .focused {box-shadow:inset 3px 0 var(--primary)}
input[type=checkbox]{margin:0;accent-color:var(--primary);height:14px;width:14px;cursor:pointer}
.identity,.name {min-width:0}
.identity {gap:12px}
.name .doc-title {width:100%;font-weight:550;font-size:14px;line-height:22px}
.name :deep(.t-icon) {color:var(--ink)}
.name .meta {flex-wrap:wrap}
.name .route-hint,.review-filter {font-size:12px; color:var(--td-brand-color-active); gap:4px; text-align:left; margin-top:6px; overflow-wrap:anywhere}
.name .route-hint:hover {text-decoration:underline}
.review-filter {background:var(--td-brand-color-light); padding:4px 8px; border-radius:6px; margin-top:12px}
.review-filter[aria-pressed=true] {box-shadow:inset 0 0 0 1px currentColor}
.meta {margin-top:6px;gap:8px;min-width:0}
.meta b {font-size:11px;padding:1px 6px}
.status {display:flex;align-items:center;gap:6px;font-size:12px;color:var(--muted)}
.status i {background:var(--td-success-color)}
.status.warn i {background:var(--td-warning-color)}
.ops {justify-content:flex-end;gap:1px}
.ops button {font-size:15px}
.star {color:#e5a537}
.grid {display:grid;grid-template-columns:repeat(auto-fill,minmax(min(250px,100%),1fr));gap:14px;margin-top:12px}
.grid article {position:relative;display:flex;flex-wrap:wrap;gap:10px;padding:16px;border:1px solid var(--line);border-radius:12px}
.grid article.focused,.grid article.checked {border-color:var(--primary)}
.grid input {position:absolute;top:17px;right:16px}
.grid .identity {width:100%;align-items:start;flex-direction:column}
.grid .name {width:100%}
.grid .ops {margin-left:auto}
.grid .date {display:none}
.center:has(.grid) .headrow {display:flex}
.center:has(.grid) .headrow span:not(:nth-child(2)) {display:none}
.center :deep(.t-pagination) {margin-top:18px;flex-wrap:wrap;gap:6px}
.drop {width:100%;justify-content:center;gap:8px;border:1px dashed var(--td-component-border);border-radius:10px;color:var(--muted);font-size:13px;padding:20px;margin:24px 0;background:color-mix(in srgb,var(--soft) 30%,transparent)}
.drop:hover {color:var(--ink);background:var(--tint);border-color:var(--primary)}
aside {border-left:1px solid var(--line);padding:18px 22px;min-width:0;background:var(--td-bg-color-container)}
.art {display:grid;place-items:center;height:144px;margin:16px 0;border-radius:12px;background:radial-gradient(color-mix(in srgb,var(--accent) 15%,transparent) .85px,transparent 1px) 0 0 / 13px 13px,linear-gradient(120deg,color-mix(in srgb,var(--accent) 7%,transparent),color-mix(in srgb,var(--accent) 13%,transparent))}
.paper {transform:scale(2.15) rotate(-5deg);filter:drop-shadow(1px 3px 4px #20365821)}
.title,dd,li,.paths {overflow-wrap:anywhere}
.quick {margin-top:18px;gap:6px}
.quick :deep(.t-button) {flex:1}
dl {display:grid;grid-template-columns:auto 1fr;gap:14px;line-height:1.6;padding:18px 0;margin:18px 0 6px;border-block:1px solid var(--line);font-size:12px}
dd {margin:0;text-align:right}
.shortcuts button {font-size:13px}
.danger {color:var(--td-error-color)}
.blank {display:grid;justify-items:center;align-content:center;gap:14px;min-height:220px;color:var(--muted)}
.blank button,.paths button {color:var(--td-brand-color)}
.paths {display:flex;flex-wrap:wrap;gap:12px;margin-top:12px}
ol,.paths {max-height:22vh;overflow:auto}
footer {justify-content:flex-end;margin-top:18px}
@container files (max-width:800px) {
 .row {grid-template-columns:16px minmax(0,1fr) 76px 82px 118px}
 .list .size,.headrow .size {display:none}
 .tools .search {flex-basis:100%}
}
@container files (max-width:640px) {
 .row {grid-template-columns:16px minmax(0,1fr) 116px}
 .list .date,.headrow .date,.list .status,.headrow .status {display:none}
}
@container files (max-width:430px) {
 .row {grid-template-columns:16px minmax(0,1fr);padding:10px 6px}
 .list .ops {grid-column:2; grid-row:3}
 .list .doc-links {margin-left:0}
 .headrow .ops {display:none}
}
@media (max-width:1350px) {
 .workspace:has(aside),.workspace {grid-template-columns:168px minmax(0,1fr)}
 aside {display:none}
 aside.opened {display:block;position:absolute;right:0;top:0;z-index:5;width:min(315px,96%);max-height:80vh;overflow-y:auto;box-shadow:-8px 10px 25px #14284316}
}
@media (max-width:800px) {
 .workspace:has(aside),.workspace {display:block}
 .top,.center {padding:16px}
 .brand {width:100%}
 nav,nav section {display:flex;align-items:center;gap:4px}
 nav {overflow:auto;padding:8px;border-bottom:1px solid var(--line)}
 nav section+section {padding:0;margin:0;border:0}
 nav button {width:auto;white-space:nowrap}
 nav button+button {margin:0}
 .caption {display:none}
}
</style>
