<template>
  <main class="bin">
    <header>
      <t-button variant="text" theme="default" :disabled="busy" @click="$emit('close')">
        <t-icon name="arrow-left" /> {{ label('back') }}
      </t-button>
      <h1>{{ label('title') }} <small>{{ rows.length }}</small></h1>
      <t-button variant="outline" theme="default" :disabled="busy" @click="load">{{ t('common.refresh') }}</t-button>
      <t-button theme="primary" :disabled="busy || !restorable.length" @click="ask(restorable, false)">{{ label('restoreAll') }}</t-button>
      <t-button v-if="admin" variant="outline" theme="danger" :disabled="busy || !rows.length" @click="ask(rows, true)">{{ label('clear') }}</t-button>
    </header>
    <p>{{ label('restoreNote') }}</p>
    <t-alert v-if="error" theme="error" :message="error" />
    <t-alert v-else-if="legacy" theme="warning" :message="label('legacy')" />
    <section>
      <t-input v-model="search" clearable :placeholder="label('search')" style="width:min(340px,100%)">
        <template #prefix-icon><t-icon name="search" /></template>
      </t-input>
      <t-select v-model="kind" :options="types" style="width:145px" />
      <t-select v-model="sort" :options="orders" style="width:155px" />
      <template v-if="selected.length">
        <span>{{ summary(chosen) }}</span>
        <t-button size="small" :disabled="busy || chosen.some(r => r.purging)" @click="ask(chosen, false)">{{ label('restore') }}</t-button>
        <t-button v-if="admin" size="small" theme="danger" variant="outline" :disabled="busy" @click="ask(chosen, true)">{{ label('purge') }}</t-button>
        <t-button variant="text" size="small" @click="selected = []">{{ t('knowledgeBase.clearSelection') }}</t-button>
      </template>
    </section>
    <div class="scroll">
      <table>
        <thead><tr>
          <th><input type="checkbox" :aria-label="t('knowledgeBase.selectAll')" :checked="allPage" :indeterminate="somePage && !allPage" :disabled="!visible.length" @change="togglePage" /></th>
          <th v-for="key in ['name','folder','size','actor','time']" :key="key">{{ label(key) }}</th>
          <th>{{ t('knowledgeBase.columnActions') }}</th>
        </tr></thead>
        <tbody>
          <tr v-for="row in visible" :key="row.family_id">
            <td><input v-model="selected" type="checkbox" :value="row.family_id" :aria-label="row.file_name" /></td>
            <td>
              <div class="file">
                <DocumentFileIcon source-type="file" :file-name="row.file_name" />
                <div><strong>{{ row.file_name }}</strong>
                  <button :disabled="!row.details?.length" @click="detail = row">{{ t('documentLibrary.bin.versions', { n: row.versions }) }} · {{ label('details') }}</button>
                  <small v-if="row.purging">{{ label('purging') }}</small>
                </div>
              </div>
            </td>
            <td>{{ row.details?.length ? '/' + row.details[0].folder_path : '—' }}</td>
            <td>{{ row.details?.length ? formatFileSize(row.details.reduce((n,v) => n + v.file_size, 0)) : '—' }}</td>
            <td>{{ row.deleted_by || '—' }}</td>
            <td>{{ date(row.deleted_at) }}</td>
            <td>
              <t-button v-if="!row.purging" variant="text" size="small" :disabled="busy" @click="ask([row], false)">{{ label('restore') }}</t-button>
              <t-button v-if="admin" variant="text" size="small" theme="danger" :disabled="busy" @click="ask([row], true)">{{ label('purge') }}</t-button>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-if="!visible.length" class="empty">
        <t-loading v-if="loading" />
        <template v-else-if="!error">{{ rows.length ? t('common.noData') : label('empty') }}</template>
      </div>
    </div>
    <t-pagination v-if="filtered.length" v-model:current="page" v-model:page-size="size" :total="filtered.length"
      :page-size-options="[20,50,100]" :show-jumper="false" @page-size-change="page = 1" />
    <t-dialog v-if="detail" :visible="true" :header="label('details')" :footer="false" @close="detail = null">
      <div class="versions">
        <p v-for="v in detail.details" :key="v.version"><strong>V{{ v.version }} · {{ v.file_name }}</strong><br />
          /{{ v.folder_path }} · {{ formatFileSize(v.file_size) }} · {{ date(v.created_at) }}</p>
      </div>
    </t-dialog>
    <t-dialog v-if="pending.length" :visible="true" :header="label(danger ? 'confirmPurge' : 'restore')"
      :close-on-overlay-click="false" :close-on-esc-key="!saving" :close-btn="!saving" :footer="false" @close="cancel">
      <t-alert :theme="danger ? 'error' : 'info'" :message="label(danger ? 'caution' : 'restoreNote')" />
      <p><strong>{{ summary(pending) }}</strong></p>
      <ol><li v-for="item in pending" :key="item.family_id">{{ item.file_name }}</li></ol>
      <t-input v-if="danger" v-model="confirmation" placeholder="DELETE" :disabled="saving" />
      <footer>
        <span v-if="saving">{{ progress() }}</span>
        <t-button variant="outline" theme="default" :disabled="saving" @click="cancel">{{ t('common.cancel') }}</t-button>
        <t-button :theme="danger ? 'danger' : 'primary'" :loading="saving" :disabled="danger && confirmation !== 'DELETE'" @click="submit">
          {{ label(danger ? 'purge' : 'restore') }}
        </t-button>
      </footer>
    </t-dialog>
  </main>
</template>

<script setup lang="ts">
import { computed, ref, onMounted, onBeforeUnmount, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { masterBin, type BinEntry } from '@/api/document-library/masterVersions'
import { formatFileSize } from '@/utils/files'
import DocumentFileIcon from './DocumentFileIcon.vue'

const props = defineProps<{ kb: string }>()
defineEmits<{ close: [] }>()
const { t } = useI18n()
const label = (key: string) => t('documentLibrary.bin.' + key)
const summary = (list: BinEntry[]) => t('documentLibrary.bin.summary', { count: list.length, n: list.reduce((n,r) => n+r.versions, 0) })
const date = (value?: string) => value ? new Date(value).toLocaleString() : '—'
const api = masterBin(props.kb)
const rows = ref<BinEntry[]>([])
const detail = ref<BinEntry | null>(null)
const admin = ref(false)
const legacy = ref(false)
const loading = ref(false)
const saving = ref(false)
const busy = computed(() => loading.value || saving.value)
const error = ref('')
const page = ref(1)
const size = ref(20)
const selected = ref<string[]>([])
const chosen = computed(() => rows.value.filter(r => selected.value.includes(r.family_id)))
const restorable = computed(() => rows.value.filter(r => !r.purging))
const search = ref('')
const kind = ref('')
const sort = ref('newest')
const ext = (r: BinEntry) => r.file_name.split('.').pop()?.toUpperCase() || '—'
const types = computed(() => [{label: label('allTypes'), value: ''}, ...[...new Set(rows.value.map(ext))].sort().map(value => ({ value, label: value }))])
const orders = computed(() => ['newest','oldest','name'].map(value => ({value, label: label(value)})))
const filtered = computed(() => {
  const term = search.value.toLowerCase().trim()
  return rows.value.filter(r => (!kind.value || kind.value === ext(r)) &&
    [r.file_name, r.deleted_by, ...r.details?.flatMap(v => [v.file_name, v.folder_path]) || []].some(s => s?.toLowerCase().includes(term)))
    .sort((a,b) => sort.value === 'name' ? a.file_name.localeCompare(b.file_name) :
      (Date.parse(a.deleted_at || '') - Date.parse(b.deleted_at || '')) * (sort.value === 'oldest' ? 1 : -1))
})
const visible = computed(() => filtered.value.slice((page.value-1)*size.value, page.value*size.value))
const picked = (r: BinEntry) => selected.value.includes(r.family_id)
const allPage = computed(() => !!visible.value.length && visible.value.every(picked))
const somePage = computed(() => visible.value.some(picked))
function togglePage() {
  const next = new Set(selected.value)
  for (const r of visible.value) allPage.value ? next.delete(r.family_id) : next.add(r.family_id)
  selected.value = [...next]
}
watch([kind,search,sort], () => { page.value = 1; selected.value = [] })
let active = true
onBeforeUnmount(() => { active = false })
async function load() {
  loading.value = true
  error.value = ''
  selected.value = []
  rows.value = []
  admin.value = false
  try {
    const result = await api.list([])
    rows.value = result.data || []
    admin.value = result.can_purge === true
    legacy.value = result.can_purge === undefined
    if (!types.value.some(o => o.value === kind.value)) kind.value = ''
    page.value = Math.min(page.value, Math.ceil(filtered.value.length / size.value) || 1)
  } catch (e: any) {
    error.value = label(e?.status === 404 ? 'unavailable' : e?.status === 403 ? 'forbidden' : 'failed')
  } finally { loading.value = false }
}
const pending = ref<BinEntry[]>([])
const danger = ref(false)
const confirmation = ref('')
const done = ref(0)
const progress = () => t('documentLibrary.bin.progress', { n: done.value, total: pending.value.length })
function ask(items: BinEntry[], purge: boolean) {
  if (busy.value || (purge && !admin.value)) return
  danger.value = purge
  confirmation.value = ''
  pending.value = [...items]
}
function cancel() { if (!saving.value) pending.value = [] }
async function submit() {
  if (!active || busy.value || !pending.value.length || (danger.value && (!admin.value || confirmation.value !== 'DELETE'))) return
  saving.value = true
  done.value = 0
  try {
    while (active && done.value < pending.value.length) {
      const batch = pending.value.slice(done.value, done.value + (danger.value ? 20 : 200))
      if (danger.value) await api.purge(batch, confirmation.value)
      else await api.change('restore', batch)
      done.value += batch.length
    }
    if (active) MessagePlugin.success(label(danger.value ? 'done' : 'restored'))
  } catch {
    if (active) MessagePlugin.error(progress() + ' · ' + label('incomplete'))
  } finally {
    saving.value = false
    pending.value = []
    if (active) await load()
  }
}
onMounted(load)
</script>

<style scoped>
.bin { display:flex; flex-direction:column; height:100%; min-height:0; box-sizing:border-box; gap:14px; padding:24px; color:var(--td-text-color-primary); }
header, section, footer, .file { display:flex; align-items:center; gap:10px; flex-wrap:wrap; }
h1 { margin:0 auto 0 0; font-size:22px; }
small, p { color:var(--td-text-color-secondary); font-size:13px; font-weight:400; margin:0; }
.scroll { flex:1; overflow:auto; border:1px solid var(--td-component-border); border-radius:9px; }
table { border-collapse:collapse; width:100%; font-size:13px; }
th, td { text-align:left; padding:12px; border-bottom:1px solid var(--td-component-border); }
th { position:sticky; top:0; background:var(--td-bg-color-secondarycontainer); z-index:1; font-weight:500; white-space:nowrap; }
td:last-child { white-space:nowrap; }
td:nth-child(2) { width:38%; min-width:240px; }
.file { flex-wrap:nowrap; overflow-wrap:anywhere; }
.file button { display:block; color:var(--td-brand-color); background:none; border:0; padding:4px 0 0; cursor:pointer; font-size:12px; }
.file button:disabled { cursor:default; color:var(--td-text-color-secondary); }
input { accent-color:var(--td-brand-color); }
tbody tr:hover { background:var(--td-bg-color-container-hover); }
.empty { padding:70px; text-align:center; }
ol, .versions { max-height:35vh; overflow:auto; overflow-wrap:anywhere; }
footer { justify-content:flex-end; margin-top:18px; }
.versions p { padding:10px 0; border-bottom:1px solid var(--td-component-border); }
</style>
