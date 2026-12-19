<template>
  <t-drawer attach="body" :visible="true" :footer="false" size="min(850px, 97vw)" :close-on-overlay-click="!saving && !mode"
    :close-on-esc-key="!saving" @close="close">
    <template #header>
      <div class="headline">
        <strong>{{ t('documentLibrary.versions') }}</strong>
        <t-button shape="square" theme="default" variant="text" :disabled="saving"
          :aria-label="t('documentLibrary.close')" @click="close"><t-icon name="close" /></t-button>
      </div>
    </template>
    <section class="versions">
      <h2>{{ file.file_name || file.title }}</h2>
      <t-loading v-if="loading" />
      <t-alert v-if="error" theme="error" :message="error" />
      <t-button v-if="error && !saving" variant="outline" @click="reload">{{ t('common.refresh') }}</t-button>
      <template v-if="history && !loading">
        <div v-if="!history.versions.length" class="enroll">
          <t-icon name="history" size="32px" />
          <strong>{{ v('unmanaged') }}</strong>
          <p>{{ v('enrollHint') }}</p>
          <t-button v-if="editable" :disabled="file.parse_status !== 'completed'" :loading="saving" @click="submit('enroll', 1)">
            {{ v('enroll') }}
          </t-button>
        </div>
        <template v-else>
          <div class="banner">
            <div>
              <strong v-if="history.current">{{ v('current') }} · V{{ history.current }}</strong>
              <strong v-else>{{ v('noCurrent') }}</strong>
              <p>{{ v('family') }}　{{ history.family_id }}</p>
            </div>
            <t-button v-if="editable && !mode" @click="start('upload', history.versions.length + 1)">
              <template #icon><t-icon name="upload" /></template>{{ v('upload') }}
            </t-button>
          </div>
          <p>{{ v('scope') }}</p>
          <div v-if="history.scheduled" class="schedule">
            <span>V{{ history.scheduled }} · {{ v('scheduled') }} · {{ date(lastEvent.effective_at) }}</span>
            <t-button v-if="editable && !mode" variant="text" size="small" @click="start('cancel', history.current || history.scheduled)">{{ v('cancel') }}</t-button>
          </div>

          <section v-if="mode" class="form">
            <strong>{{ v(mode) }} · V{{ target }}</strong>
            <template v-if="mode === 'upload'">
              <p>{{ v('previous') }} V{{ lastVersion.version }} · {{ v('pendingHint') }}</p>
              <input type="file" :disabled="saving" @change="pick">
            </template>
            <template v-if="mode === 'approve'">
              <p>{{ v('approveHint') }}</p>
              <label>{{ v('effective') }} <input v-model="when" type="datetime-local" :disabled="saving"></label>
              <small>{{ v('localTime') }} · {{ timezone }}</small>
            </template>
            <p v-if="mode === 'rollback'">{{ v('rollbackHint') }}</p>
            <p v-if="mode === 'cancel'">{{ v('cancelHint') }}</p>
            <t-textarea v-model="reason" :disabled="saving" :maxlength="500" :placeholder="v(mode === 'rollback' ? 'required' : 'note')" />
            <div class="buttons">
              <t-button theme="default" variant="outline" :disabled="saving" @click="reset">{{ t('common.cancel') }}</t-button>
              <t-button :loading="saving" :disabled="(mode === 'upload' && !newFile) || (mode === 'rollback' && !reason.trim())"
                @click="submit(mode, target)">{{ v(mode) }}</t-button>
            </div>
          </section>

          <template v-if="!mode">
            <div class="compare" v-if="history.versions.length > 1">
              <t-select v-model="left" :options="options" :aria-label="v('before')" />
              <t-icon name="arrow-right" />
              <t-select v-model="right" :options="options" :aria-label="v('after')" />
              <t-button variant="outline" :disabled="left === right || reading" @click="read(right, left)">{{ v('compare') }}</t-button>
            </div>
            <div v-if="reading || previewTitle" class="content">
              <div class="headline">
                <strong>{{ previewTitle }}</strong>
                <t-button theme="default" variant="text" size="small" @click="clearText">{{ t('documentLibrary.close') }}</t-button>
              </div>
              <t-loading v-if="reading" />
              <div v-else class="lines">
                <div v-for="(line, index) in lines" :key="index" :class="line.type">{{ line.type === 'add' ? '+ ' : line.type === 'del' ? '− ' : '  ' }}{{ line.text }}</div>
              </div>
            </div>

            <article v-for="row in [...history.versions].reverse()" :key="row.knowledge_id">
              <div class="row">
                <strong>V{{ row.version }}</strong>
                <span class="state" :class="status(row.version)">{{ v(status(row.version)) }}</span>
                <small v-if="row.previous_id">{{ v('previous') }} V{{ row.version - 1 }}</small>
                <small class="time">{{ date(row.created_at) }}</small>
              </div>
              <div class="row">{{ row.file_name }} <small>{{ formatFileSize(row.file_size) }}</small></div>
              <p v-if="row.note">{{ row.note }}</p>
              <div class="buttons">
                <t-button size="small" variant="text" :disabled="reading" @click="read(row.version)">{{ t('preview.tab') }}</t-button>
                <t-button v-if="downloadable" size="small" variant="text" theme="default" @click="emit('download', row)">{{ t('documentLibrary.download') }}</t-button>
                <t-button v-if="editable && !history.scheduled && history.current !== row.version" size="small"
                  variant="outline" @click="start(history.released[row.version] ? 'rollback' : 'approve', row.version)">
                  {{ v(history.released[row.version] ? 'rollback' : 'approve') }}
                </t-button>
              </div>
            </article>
            <h3>{{ v('log') }}</h3>
            <div class="event" v-for="entry in [...history.events].reverse()" :key="entry.seq">
              <strong>{{ v(entry.action) }} · V{{ entry.version }}</strong>　{{ date(entry.created_at) }}
              <p>{{ v('actor') }} {{ entry.actor }} <template v-if="entry.effective_at !== entry.created_at"> · {{ v('effective') }} {{ date(entry.effective_at) }}</template></p>
              <p v-if="entry.reason">{{ entry.reason }}</p>
            </div>
          </template>
        </template>
      </template>
    </section>
  </t-drawer>
</template>

<script setup lang="ts">
import { computed, ref, onMounted, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { masterVersions, type VersionHistory, type Revision, type DecisionKind } from '@/api/document-library/masterVersions'
import { diffWikiLines, type WikiDiffLine } from '@/utils/wikiLineDiff'
import { formatFileSize } from '@/utils/files'
import type { MasterFile } from '../masterLibrary'

const props = defineProps<{ file: MasterFile; kbId: string; editable: boolean; downloadable: boolean }>()
const emit = defineEmits<{ loaded: [history: VersionHistory]; close: [changed: boolean]; download: [revision: Revision] }>()
const { t, locale } = useI18n()
const v = (name: string) => t('documentLibrary.revisions.' + name)
const api = masterVersions(props.kbId, props.file.id)
const history = ref<VersionHistory>()
const loading = ref(false)
const saving = ref(false)
const reading = ref(false)
const error = ref('')
const mode = ref<DecisionKind | 'upload' | ''>('')
const target = ref(0)
const reason = ref('')
const newFile = ref<File>()
const when = ref('')
const left = ref(1)
const right = ref(2)
const lines = ref<WikiDiffLine[]>([])
const previewTitle = ref('')
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone
const date = (value: string) => new Date(value).toLocaleString(locale.value)
const lastVersion = computed(() => history.value!.versions[history.value!.versions.length - 1])
const lastEvent = computed(() => history.value!.events[history.value!.events.length - 1])
const options = computed(() => history.value?.versions.map(row => ({ value: row.version, label: 'V' + row.version })) || [])
let active = true
let changed = false
let readRequest = 0
let refreshTimer: ReturnType<typeof setTimeout> | undefined

function status(n: number) {
  const data = history.value!
  if (data.current === n) return 'current'
  if (data.scheduled === n) return 'scheduled'
  return data.released[n] ? 'past' : 'pending'
}
function clearText() {
  readRequest++
  reading.value = false
  previewTitle.value = ''
  lines.value = []
}
function reset() {
  clearText()
  mode.value = ''
  newFile.value = undefined
  reason.value = when.value = error.value = ''
}
function start(action: typeof mode.value, n: number) {
  reset()
  mode.value = action
  target.value = n
}
function close() {
  if (!saving.value) emit('close', changed)
}
function pick(event: Event) {
  newFile.value = (event.target as HTMLInputElement).files?.[0]
}
function accept(data: VersionHistory) {
  if (!active) return
  history.value = data
  emit('loaded', data)
  right.value = data.versions.length
  left.value = !data.current || data.current === right.value ? Math.max(1, right.value - 1) : data.current
  clearTimeout(refreshTimer)
  if (data.scheduled) {
    const delay = Date.parse(lastEvent.value.effective_at) - Date.now()
    refreshTimer = setTimeout(async function check() {
      if (!active) return
      try {
        const updated = await api.history()
        if (!active || saving.value || history.value?.scheduled !== data.scheduled) return
        history.value = updated
        emit('loaded', updated)
        if (updated.scheduled) refreshTimer = setTimeout(check, 30000)
      } catch { if (active) refreshTimer = setTimeout(check, 30000) }
    }, Math.min(Math.max(1500, delay + 500), 3600000))
  }
}
async function reload() {
  loading.value = true
  reset()
  try { accept(await api.history()) }
  catch { error.value = t('documentLibrary.versionsFailed') }
  finally { loading.value = false }
}
async function submit(action: typeof mode.value, n: number) {
  if (!props.editable || !history.value || saving.value || !action) return
  saving.value = true
  error.value = ''
  try {
    if (action === 'upload') {
      if (!newFile.value) return
      accept(await api.upload(newFile.value, lastVersion.value, reason.value))
    } else {
      if (action === 'approve' && when.value && !(Date.parse(when.value) > Date.now())) {
        error.value = v('future')
        return
      }
      const effective = when.value ? new Date(when.value).toISOString() : undefined
      accept(await api.decide(action, n, history.value.events.length, reason.value, effective))
    }
    changed = true
    reset()
    MessagePlugin.success(t('common.saveSuccess'))
  } catch (e) {
    error.value = e instanceof Error ? e.message : t('common.saveFailed')
  } finally { saving.value = false }
}
async function read(n: number, before?: number) {
  if (!history.value || reading.value) return
  const request = ++readRequest
  const text = (num: number) => masterVersions(props.kbId, history.value!.versions[num - 1].knowledge_id).text()
  reading.value = true
  error.value = ''
  previewTitle.value = before ? 'V' + before + ' → V' + n : 'V' + n
  try {
    const [oldText, newText] = await Promise.all([before ? text(before) : '', text(n)])
    if (request !== readRequest || !active) return
    if (before) {
      const diff = diffWikiLines(oldText, newText)
      lines.value = diff.some(line => line.type !== 'same') ? diff : [{ type: 'same', text: v('same') }]
    } else lines.value = [{ type: 'same', text: newText }]
  } catch {
    if (request === readRequest) {
      clearText()
      error.value = v('extractFailed')
    }
  } finally { if (request === readRequest) reading.value = false }
}
onMounted(reload)
onBeforeUnmount(() => { active = false; clearTimeout(refreshTimer) })
</script>

<style scoped lang="less">
.versions { display: flex; flex-direction: column; gap: 14px; padding: 4px 10px 22px; overflow-wrap: anywhere; }
.headline, .banner, .schedule, .row, .buttons, .compare { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.headline, .banner, .schedule { justify-content: space-between; }
.headline { width: 100%; }
.banner, .form, .enroll { border-radius: 9px; padding: 16px; background: var(--td-bg-color-secondarycontainer); }
.banner strong, .current { color: var(--td-brand-color); }
.schedule, .scheduled { color: var(--td-warning-color); }
.form, .enroll { display: flex; flex-direction: column; gap: 12px; }
.enroll { align-items: center; text-align: center; padding: 40px 16px; }
h2, h3, p { margin: 0; }
h2 { font-size: 17px; }
h3 { font-size: 15px; margin-top: 10px; }
small, p, .event { font-size: 13px; line-height: 1.65; color: var(--td-text-color-secondary); }
.buttons { justify-content: flex-end; }
article, .event { border-bottom: 1px solid var(--td-component-stroke); padding-bottom: 12px; }
.row + .row { margin-block: 6px; }
.time { margin-left: auto; }
.state { padding: 2px 8px; border-radius: 4px; background: var(--td-bg-color-secondarycontainer); font-size: 12px; }
.current { background: var(--td-brand-color-light); }
.compare > :deep(.t-select__wrap) { flex: 1; min-width: 68px; }
.content { padding: 12px; border: 1px solid var(--td-component-stroke); border-radius: 8px; }
.lines { max-height: 42vh; overflow: auto; white-space: pre-wrap; line-height: 1.8; }
.add { background: var(--td-success-color-1); color: var(--td-success-color-8); }
.del { background: var(--td-error-color-1); color: var(--td-error-color-8); }
input { color: inherit; max-width: 100%; }
input[type=datetime-local] { background: var(--td-bg-color-container); border: 1px solid var(--td-component-stroke); border-radius: 4px; padding: 5px; }
</style>
