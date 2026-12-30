<template>
  <main class="document-library-page" :class="{ dragging }" @dragover="dragOver" @dragleave="dragLeave" @drop="dropFiles">
    <LibraryBrowser :api="api" :can-download="canDownload" :target-label="targetLabel" :pending-count="editable ? queue.pending.length : 0" :key="storageKey" :storage-key="storageKey" :docs="documents" :trash="trash"
      :legacy="legacy" :loading="loading" :failed="loadFailed" :editable="editable" :can-manage="canManage" :can-purge="canPurge"
      :routing="routing" :admin="canRetrySync" @routed="loadDocuments(true)" @visible="loadVisibleLinks" @refresh="refreshLibrary" @pick="fileInput?.click()" @history="openVersions" @links="openLinks"
      @read="doc => readVersion(doc.id, doc.current_version, undefined, doc.file_name)">
      <template #source><slot name="source"/></template>
      <template v-if="editable && directActivation" #upload>
        <t-button v-if="canRetrySync && !source" theme="default" variant="outline" @click="sourcesVisible = true">
          <template #icon><t-icon name="data-base" /></template>
          {{ t('datasource.library.title') }}
        </t-button>
        <t-button theme="default" variant="outline" @click="folderInput?.click()">
          <template #icon><t-icon name="folder-open" /></template>
          {{ t('upload.uploadFolder') }}
        </t-button>
        <t-button theme="primary" @click="fileInput?.click()">
          <template #icon><t-icon name="upload" /></template>
          {{ $t('documentLibrary.upload') }}
        </t-button>
        <input ref="fileInput" class="document-library-file-input" type="file" multiple @change="onFileSelected">
        <input ref="folderInput" class="document-library-file-input" type="file" webkitdirectory multiple @change="onFileSelected">
      </template>
      <template #pending>
        <section class="pending-list">
          <p>{{ t('documentLibrary.batch.inbox') }}</p>
          <div v-for="item in queue.pending" :key="item.id">
            <t-icon name="file-search" />
            <strong>{{ item.name }}</strong>
            <span v-if="item.candidates[0]?.match_percent">{{ a('similarity') }} {{ item.candidates[0].match_percent }}%</span>
            <span v-if="item.pendingId">{{ reviewStatus(item) }}</span>
            <t-button v-if="item.pendingId && item.comparisonStatus" size="small" variant="text" :disabled="!!checking" @click="openReview(item, true)">{{ t('documentLibrary.batch.recheck') }}</t-button>
            <t-button v-if="item.pendingId" size="small" theme="default" variant="text" @click="downloadPending(item)">{{ t('documentLibrary.download') }}</t-button>
            <t-button size="small" variant="outline" :loading="checking === item.id" @click="openReview(item)">{{ reviewTitle(item) }}</t-button>
            <t-button size="small" theme="default" variant="text" @click="skipReview(item)">{{ t('documentLibrary.batch.skip') }}</t-button>
          </div>
        </section>
      </template>
      <template v-if="editable" #queue>
        <t-alert v-if="!directActivation && !loading && !loadFailed" theme="warning" :message="a('upgrade')" />
        <t-alert v-if="inboxFailed" theme="warning" :message="t('documentLibrary.batch.inboxFailed')" />
        <DocumentUploadBatch :source="source?.id" v-if="directActivation" @review="openReview" @skip="skipReview" />
      </template>
    </LibraryBrowser>

    <t-dialog v-if="incoming" :visible="true" :header="t('documentLibrary.upload')" :confirm-btn="t('documentLibrary.upload')" :cancel-btn="t('common.cancel')" @confirm="confirmUpload" @close="incoming = null">
      <strong>{{ targetLabel }}</strong>
      <p>{{ t('documentLibrary.sharing.uploadHint', { count: incoming.files.length }) }}</p>
      <div class="upload-files">
        <div v-for="(file, i) in incoming.files" :key="i">{{ file.webkitRelativePath || file.name }}</div>
      </div>
    </t-dialog>
    <t-dialog v-if="sourcesVisible && canRetrySync && !source" :visible="true" :header="t('datasource.library.title')"
      :footer="false" width="min(900px, 94vw)" :close-on-overlay-click="false" @close="closeSources">
      <div style="max-height: 68vh; overflow: auto; padding: 0 4px 12px">
        <DataSourceSettings library kb-id="" />
      </div>
    </t-dialog>

    <t-dialog v-if="reader" :visible="true" :header="reader.compare ? t('documentLibrary.desk.compare') : t('documentLibrary.desk.preview')"
      :footer="false" width="min(1080px, 94vw)" @close="reader=null">
      <t-loading v-if="reader.loading" />
      <div v-else-if="reader.pdf && !reader.failed" style="height:65vh">
        <PdfSourceViewer :data="reader.pdf" :file-name="reader.name" @error="reader && (reader.failed=true)" />
      </div>
      <t-alert v-else-if="reader.failed" theme="warning" :message="t('documentLibrary.desk.noText')" />
      <template v-else>
        <t-alert v-if="reader.truncated" theme="warning" :message="t('documentLibrary.desk.truncated')" />
        <p v-else-if="reader.compare && !reader.panes.some(p=>p.lines.some(l=>l.changed))">{{ t('documentLibrary.desk.same') }}</p>
        <div class="reading">
          <section v-for="(pane,i) in reader.panes" :key="pane.version">
            <strong>V{{ pane.version }} <template v-if="reader.compare"> · {{ t('documentLibrary.desk.' + (i ? 'added':'removed')) }} {{ pane.lines.filter(l=>l.changed).length }}</template></strong>
            <div v-for="(line,n) in pane.lines" :key="n" :class="{changed:line.changed}">{{ line.text }}</div>
          </section>
        </div>
      </template>
    </t-dialog>

    <t-dialog v-if="reviewItem" :visible="true" :header="reviewTitle(reviewItem)"
      width="min(1120px, 96vw)" top="5vh" :close-on-overlay-click="false" @close="reviewItem = null">
      <template #footer>
        <div class="review-actions">
          <t-button theme="default" variant="text" @click="reviewItem = null">{{ t('documentLibrary.cancel') }}</t-button>
          <t-button theme="default" variant="outline" :disabled="deciding" @click="confirmReview('new')">{{ t('documentLibrary.createNew') }}</t-button>
          <t-button v-if="versionOf" theme="primary" :disabled="deciding" @click="confirmReview('version')">
            {{ t('documentLibrary.useCandidate') }} · V{{ versionOf.version + 1 }}
          </t-button>
        </div>
      </template>
      <p v-if="source">{{ targetLabel }}</p>
      <UploadComparison :api="api" v-if="reviewItem.candidates.length" :item="reviewItem" :target="versionOf" />
      <template v-else>
        <strong class="review-name">{{ reviewItem.name }}</strong>
        <p class="incoming-preview">{{ reviewItem.preview || t('documentLibrary.desk.noText') }}</p>
      </template>
      <t-alert v-if="reviewItem.warning" theme="warning" :message="t(reviewItem.warning) + (reviewItem.relatedName ? ' · ' + reviewItem.relatedName : '')" />
      <template v-if="reviewItem.candidates.length">
        <p class="candidate-intro">{{ t('documentLibrary.candidateHint') }}</p>
        <div class="candidate-list">
          <label v-for="candidate in reviewItem.candidates" :key="candidate.document_id" class="candidate-card">
            <input v-model="targetID" type="radio" name="target" :value="candidate.document_id">
            <span class="candidate-card__body">
              <strong>{{ candidate.title }}</strong>
              <span>{{ t('documentLibrary.version', { version: candidate.version }) }} · {{ candidate.file_name }}
                <template v-if="candidate.matched_version && candidate.matched_version !== candidate.version"> · {{ a('sameText') }} V{{ candidate.matched_version }}</template>
              </span>
              <span v-if="candidate.excerpt" class="candidate-excerpt">{{ candidate.excerpt }}</span>
            </span>
            <span v-if="candidate.match_percent" class="candidate-match">{{ a('similarity') }} {{ candidate.match_percent }}%</span>
          </label>
        </div>
      </template>
    </t-dialog>

    <t-dialog v-model:visible="linksDialog" :header="$t('documentLibrary.linkKnowledgeBases')"
      :confirm-btn="{ content: $t('documentLibrary.saveLinks'), disabled: linksLoading || !selectedKnowledgeBaseIds.length }"
      :cancel-btn="$t('documentLibrary.cancel')"
      @confirm="saveLinks">
      <p v-if="source">{{ targetLabel }}</p>
      <t-alert v-if="linkVersion" theme="info" :message="a('effective')+' V'+linkVersion" />
      <div class="library-links-current">
        <div v-for="link in links" :key="link.id" class="library-link-row">
          <span>{{ link.knowledge_base_name }}</span>
          <span :class="['library-link-status', `is-${link.sync_status}`]">
            {{ link.sync_status === 'synced' ? $t('documentLibrary.synced') : link.sync_status === 'failed' ? $t('documentLibrary.syncFailed') : $t('documentLibrary.syncing') }}
          </span>
        </div>
        <t-loading v-if="linksLoading" />
        <p v-else-if="links.length === 0" class="library-links-empty">{{ $t('documentLibrary.noLinkedKnowledgeBases') }}</p>
      </div>
      <t-alert v-if="source && !linksLoading && !availableKnowledgeBases.length" theme="info" :message="t('documentLibrary.sharing.noTargets')" />
      <t-select v-else v-model="selectedKnowledgeBaseIds" multiple clearable :disabled="linksLoading"
        :options="availableKnowledgeBases" :placeholder="$t('documentLibrary.chooseKnowledgeBases')" />
    </t-dialog>

    <t-dialog v-model:visible="versionsDialog" :header="versionsTitle" width="min(840px, 94vw)"
      :footer="false" @close="versionsDialog = false">
      <div v-if="versionsLoading" class="versions-loading"><t-loading /></div>
      <div v-else class="versions-list">
        <div class="version-tools">
          <strong>{{ effectiveVersion ? a('effective') + ' V' + effectiveVersion : a('inactive') }}</strong>
          <label v-if="!legacy && versions.length>1">{{ a('baseline') }}
            <select v-model.number="baseline">
              <option v-for="v in versions" :key="v.id" :value="v.version">V{{ v.version }}</option>
            </select>
          </label>
          <t-button v-if="editable && directActivation && versions.length" variant="outline" size="small" @click="revisionInput?.click()">{{ a('uploadRevision') }}</t-button>
          <input ref="revisionInput" class="document-library-file-input" type="file" @change="uploadRevision">
        </div>
        <t-button v-if="canRetrySync && directActivation && effectiveVersion && syncFailed" :disabled="syncing" variant="outline" @click="retrySync">{{ a('retry') }} V{{ effectiveVersion }}</t-button>
        <div v-for="version in versions" :key="version.id" class="version-row">
          <div class="version-row__identity">
            <strong>{{ $t('documentLibrary.version', { version: version.version }) }}</strong>
            <span v-if="version.version === activeVersion" class="document-version-pill">{{ $t('documentLibrary.latest') }}</span>
            <t-tag v-if="version.version === effectiveVersion" theme="success" variant="light">{{ a('effective') }}</t-tag>
          </div>
          <div class="version-row__file">{{ version.file_name }} · {{ formatSize(version.file_size) }}</div>
          <time>{{ formatDate(version.created_at) }}</time>
          <div v-if="version.effective_at" class="audit">{{ a('activated') }} · {{ formatDate(version.effective_at) }}</div>
          <t-button v-if="editable && !legacy && version.version===activeVersion && version.parse_status==='parse_failed'" size="small" :loading="reparsing" @click="reparse(activeDocumentId,version.version)">{{ t('documentLibrary.routing.reparseFile') }}</t-button>
          <div v-if="version.parse_status === 'parse_failed'" class="audit">{{ t('documentLibrary.parseFailed') }}</div>
          <t-alert v-if="version.review_note" theme="warning" style="white-space:pre-wrap;overflow-wrap:anywhere" :message="version.review_note"/>
          <div class="version-tools">
          <t-button v-if="!legacy" variant="text" size="small" @click="readVersion(activeDocumentId,version.version,undefined,version.file_name)">{{ t('documentLibrary.desk.preview') }}</t-button>
          <t-button v-if="canDownload" variant="text" size="small" @click="downloadVersion(version)">
            <t-icon name="download" /> {{ $t('documentLibrary.download') }}
          </t-button>
          <t-button v-if="!legacy && version.version !== baseline" variant="text" size="small"
            @click="readVersion(activeDocumentId, Math.max(baseline,version.version), Math.min(baseline,version.version))">{{ t('documentLibrary.desk.compare') }}</t-button>
          <t-popconfirm v-if="editable && directActivation && (version.review_note ? canRetrySync && version.version === activeVersion : version.version !== activeVersion && (!source || version.effective_at || version.version === effectiveVersion)) && version.parse_status === 'ready'" :content="[targetLabel, version.review_note ? t('documentLibrary.sharing.approveHint') : a('restoreHint')].filter(Boolean).join(' · ')"
            @confirm="restoreVersion(version)">
            <t-button variant="text" size="small"><t-icon name="rollback" /> {{ version.review_note ? t('documentLibrary.desk.publishReviewed') : t('documentLibrary.restore') }}</t-button>
          </t-popconfirm>
          </div>
        </div>
      </div>
    </t-dialog>
  </main>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { useAuthStore } from '@/stores/auth'
import { useDocumentUploads } from '@/stores/documentUploads'
import type { DocumentUpload } from '@/stores/documentUploadQueue'
import { collectDroppedFiles } from '../platform/collectDroppedFiles'
import { defineAsyncComponent } from 'vue'
const PdfSourceViewer = defineAsyncComponent(() => import('@/components/source-preview/PdfSourceViewer.vue'))
const DataSourceSettings = defineAsyncComponent(() => import('./settings/DataSourceSettings.vue'))
import LibraryBrowser from './components/LibraryBrowser.vue'
import { compareParagraphs } from './documentWorkspace'
import UploadComparison from './components/UploadComparison.vue'
import DocumentUploadBatch from './components/DocumentUploadBatch.vue'
import {
  createLibraryAPI, type SharedLibrary, type RoutingSettings, type LibraryCandidate, type LibraryDocument, type LibraryLink, type LibraryVersion,
} from '@/api/document-library'
import { listKnowledgeBases } from '@/api/knowledge-base'
import { documentLinkOptions, type LinkTarget } from './documentLibraryTargets'

const props = defineProps<{ source?: SharedLibrary }>()
const emit = defineEmits<{ access: []; localLoaded: [empty: boolean] }>()
const api = createLibraryAPI(props.source?.id, () => emit('access'))
const {
  listPendingOriginals, checkOriginal, confirmOriginal, skipOriginal, downloadPendingOriginal,
  reparseDocument, retryLibrarySync, addDocumentLink, downloadDocumentVersion, libraryVersionText,
  listDocumentLibrary, listDocumentLinks, listDocumentVersions, restoreDocumentVersion,
} = api
const auth = useAuthStore()
const editable = computed(() => auth.hasRole('contributor') && props.source?.role !== 'viewer')
const canDownload = computed(() => !props.source || editable.value)
const loading = ref(false)
const loadFailed = ref(false)
const { t } = useI18n()
const targetLabel = computed(() => props.source ? t('documentLibrary.sharing.target', { name: props.source.name }) : '')
const queue = useDocumentUploads(props.source?.id)
const a = (key: string) => t('documentLibrary.activation.' + key)
const canRetrySync = computed(() => props.source ? editable.value && props.source.role === 'admin' : auth.hasRole('admin'))
const sourcesVisible = ref(false)
function closeSources() {
  sourcesVisible.value = false
  void loadDocuments()
}
const effectiveVersion = ref(0)
const baseline = ref(0)
const linkVersion = ref(0)
const syncFailed = ref(false)
const syncing = ref(false)
const revisionInput = ref<HTMLInputElement | null>(null)
const versionsLoading = ref(false)
const storageKey = computed(() => String(auth.effectiveTenantId) + '.' + auth.user?.id + (props.source ? '.shared.' + props.source.id : ''))
const legacy = ref(true)
const directActivation = ref(false)
const canManage = ref(false)
const canPurge = ref(false)
const trash = ref<LibraryDocument[]>([])
const reparsing = ref(false)
async function reparse(id: string, version: number) {
  if (reparsing.value) return
  reparsing.value = true
  try {
    await reparseDocument(id,version)
    await loadDocuments(true)
    const doc = documents.value.find(item => item.id === id)
    if (doc && activeDocumentId.value === id && versionsDialog.value) await openVersions(doc)
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('documentLibrary.parseFailed'))
  } finally { reparsing.value = false }
}
const reader = ref<{
  loading: boolean; failed: boolean; truncated: boolean; compare: boolean
  pdf?: ArrayBuffer; name?: string
  panes: { version: number; lines: ReturnType<typeof compareParagraphs> }[]
} | null>(null)
async function readVersion(id:string, version:number, previous?:number, name?: string) {
  reader.value = { loading: true, failed: false, truncated: false, compare: !!previous, panes: [] }
  const current = reader.value
  try {
    if (canDownload.value && !previous && name && /\.pdf$/i.test(name)) {
      current.name = name
      current.pdf = await (await downloadDocumentVersion(id,version)).arrayBuffer()
      return
    }
    const numbers = previous ? [previous,version] : [version]
    const results = await Promise.all(numbers.map(n => libraryVersionText(id,n)))
    current.truncated = results.some(r=>r.truncated)
    current.panes = results.map((r,i)=>({
      version:numbers[i],
      lines:compareParagraphs(r.data, results[1-i]?.data ?? r.data),
    }))
  } catch { current.failed = true }
  finally { current.loading = false }
}
const documents = ref<LibraryDocument[]>([])
const fileInput = ref<HTMLInputElement | null>(null)
const folderInput = ref<HTMLInputElement | null>(null)
const dragging = ref(false)
const inboxFailed = ref(false)
const checking = ref<number>()
const deciding = ref(false)
const reviewItem = ref<DocumentUpload | null>(null)
const targetID = ref('')
const versionOf = computed(() => reviewItem.value?.candidates.find(c => c.document_id === targetID.value) ?? null)
const versionsDialog = ref(false)
const versions = ref<LibraryVersion[]>([])
const activeVersion = ref(0)
const versionsTitle = ref('')
const activeDocumentId = ref('')
const linksDialog = ref(false)
const linksLoading = ref(false)
const links = ref<LibraryLink[]>([])
const selectedKnowledgeBaseIds = ref<string[]>([])
const knowledgeBases = ref<LinkTarget[]>([])
// Optional deployment-local map of workspace IDs to document KB IDs.
const targetConfig = import.meta.glob<Record<string, string[]>>('./.documentLibraryTargets.json', {
  eager: true, import: 'default',
})['./.documentLibraryTargets.json']
const sharedTargets = ref<LinkTarget[]>([])
const availableKnowledgeBases = computed(() => props.source
  ? documentLinkOptions(props.source.id, sharedTargets.value, links.value.map(link => link.knowledge_base_id))
  : documentLinkOptions(
  auth.effectiveTenantId, knowledgeBases.value, links.value.map(link => link.knowledge_base_id),
  routing.value?.threshold ? { [String(auth.effectiveTenantId)]: [routing.value.advisor_id, routing.value.media_id] } : targetConfig,
))

async function fetchRows(bin: boolean, request: number) {
  const result = await listDocumentLibrary('', bin)
  const data = new Map((result.data || []).map(d=>[d.id,d]))
  let more = result.has_more
  let offset = result.data?.length || 0
  while (more && request === listRequest) {
    const next = await listDocumentLibrary('', bin, offset)
    if (!next.data?.length) break
    next.data.forEach(d=>data.set(d.id,d))
    offset += next.data.length
    more = next.has_more
  }
  return { ...result, data: [...data.values()] }
}

const routing = ref<RoutingSettings>()
let syncPolls = 0
let poll: ReturnType<typeof setTimeout> | undefined
function refreshLibrary() {
  emit('access')
  void loadDocuments()
}
let disposed = false
let listRequest = 0
onBeforeUnmount(() => { disposed = true; ++listRequest; clearTimeout(poll) })
async function loadDocuments(background = false) {
  if (disposed) return
  clearTimeout(poll)
  const request = ++listRequest
  if (!background) loading.value = true
  loadFailed.value = false
  try {
    const result = await fetchRows(false,request)
    if (request !== listRequest) return
    const manage = !!result.can_manage && editable.value
    if (props.source) {
      if (manage !== editable.value || !!result.can_approve !== canRetrySync.value) {
        documents.value = trash.value = []
        emit('access')
        return
      }
      const id = props.source.id
      sharedTargets.value = Object.values(result.shared_targets ?? {}).filter(kb => kb.writable)
        .map(kb => ({ id: kb.id, name: kb.name, tenant_id: id, type: 'document' }))
    }
    const recycled = manage ? (await fetchRows(true,request)).data : []
    if (request !== listRequest) return
    if (manage && !background && !queue.busy) {
      const inbox = await listPendingOriginals().catch(() => null)
      if (request !== listRequest) return
      inboxFailed.value = !Array.isArray(inbox?.data)
      if (inbox && !inboxFailed.value && !queue.busy) queue.restorePending(inbox.data)
    }
    const config = result.routing
    const allowed = targetConfig?.[String(auth.effectiveTenantId)]
    routing.value = config?.mode && (config.threshold || !allowed || [config.advisor_id, config.media_id].every(id => allowed.includes(id)))
      ? config : undefined
    documents.value = result.data
    trash.value = recycled
    legacy.value = !result.workspace
    directActivation.value = !!result.direct_activation
    canManage.value = manage
    canPurge.value = manage && !!result.can_purge
    if (!props.source && !background) {
      emit('localLoaded', !documents.value.length && !trash.value.length && !inboxFailed.value &&
        !queue.busy && !queue.unfinished && !queue.pending.length)
    }
  } catch {
    if (request === listRequest) {
      if (props.source) {
        documents.value = trash.value = []
        canManage.value = directActivation.value = false
      }
      loadFailed.value = true
    }
  } finally {
    if (request === listRequest) {
      loading.value = false
      // Poll only outstanding links. Don't keep refreshing an abandoned parse forever.
      if (!background) syncPolls = 0
      const pending = documents.value.some(d => (props.source || d.business_metadata != null) &&
        Number(d.link_count) > Number(d.synced_count) + Number(d.failed_count))
      if (!pending) syncPolls = 0
      if (!loadFailed.value && (documents.value.some(doc => doc.routing?.state === 'running') ||
        (pending && syncPolls++ < 40))) {
        poll = setTimeout(() => void loadDocuments(true), 3000)
      }
    }
  }
}

const incoming = ref<{ files: File[]; target?: LibraryCandidate } | null>(null)
function enqueue(files: File[], target?: LibraryCandidate) {
  if (disposed || !files.length || !editable.value || !directActivation.value) return
  if (props.source) incoming.value = { files, target }
  else void queue.enqueue(files, target)
}
function confirmUpload() {
  if (!disposed && incoming.value && editable.value && directActivation.value) {
    void queue.enqueue(incoming.value.files, incoming.value.target)
  }
  incoming.value = null
}
function onFileSelected(event: Event) {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files ?? []).filter(file =>
    !file.webkitRelativePath?.split('/').some(segment => segment.startsWith('.')))
  input.value = ''
  enqueue(files)
}

function dragOver(event: DragEvent) {
  if (!editable.value || !event.dataTransfer?.types.includes('Files')) return
  event.preventDefault()
  if (!directActivation.value) return
  event.dataTransfer.dropEffect = 'copy'
  dragging.value = true
}

function dragLeave(event: DragEvent) {
  if (!(event.relatedTarget instanceof Node) || !(event.currentTarget as HTMLElement).contains(event.relatedTarget)) {
    dragging.value = false
  }
}

async function dropFiles(event: DragEvent) {
  dragging.value = false
  if (!editable.value || !event.dataTransfer?.types.includes('Files')) return
  event.preventDefault()
  if (!directActivation.value) return MessagePlugin.warning(a('upgrade'))
  const tenant = auth.effectiveTenantId
  const user = auth.user?.id
  const files = await collectDroppedFiles(event)
  if (!editable.value || tenant !== auth.effectiveTenantId || user !== auth.user?.id) return
  if (!files.length) return MessagePlugin.warning(t('knowledgeBase.dragFileNotText'))
  enqueue(files)
}

async function downloadPending(item: DocumentUpload) {
  if (!item.pendingId) return
  try {
    const blob = await downloadPendingOriginal(item.pendingId)
    const anchor = document.createElement('a')
    anchor.href = URL.createObjectURL(blob)
    anchor.download = item.name.split('/').pop() || item.name
    anchor.click()
    URL.revokeObjectURL(anchor.href)
  } catch { MessagePlugin.error(t('documentLibrary.downloadFailed')) }
}

function reviewStatus(item: DocumentUpload) {
  if (item.comparisonStatus === 'parse_failed') return t('documentLibrary.batch.compareFailed')
  if (item.comparisonStatus === 'unmatched' && !item.candidates.length) return t('documentLibrary.batch.noMatch')
  return t('documentLibrary.batch.staged')
}

function reviewTitle(item: DocumentUpload) {
  return item.comparisonStatus === 'unmatched' && !item.candidates.length
    ? t('documentLibrary.batch.confirmEntry') : t('documentLibrary.batch.review')
}

async function openReview(item: DocumentUpload, refresh = false) {
  if (deciding.value || checking.value) return
  if (item.pendingId) {
    checking.value = item.id
    try {
      const result = await checkOriginal(item.pendingId, refresh)
      if (checking.value !== item.id) return
      item.comparisonStatus = result.status
      item.preview = result.preview
      item.truncated = result.truncated
      item.contentHash = result.content_hash
      item.candidates = result.data.filter(row => row.kind === 'content' ||
        (row.kind === 'version' && row.match_percent >= 80))
      if (item.revisionTarget && !item.candidates.some(row => row.document_id === item.revisionTarget!.document_id)) {
        item.candidates.unshift(item.revisionTarget)
      }
    } catch (error: any) {
      MessagePlugin.error(error?.message || t('documentLibrary.candidateFailed'))
      return
    } finally {
      if (checking.value === item.id) checking.value = undefined
    }
  }
  targetID.value = item.revisionTarget?.document_id ?? item.candidates[0]?.document_id ?? ''
  reviewItem.value = item
}

async function skipReview(item: DocumentUpload) {
  if (!item.pendingId) return queue.skip(item)
  if (deciding.value || checking.value || !window.confirm(t('documentLibrary.batch.skipHint'))) return
  deciding.value = true
  try {
    await skipOriginal(item.pendingId)
    queue.completePending(item.pendingId, 'skipped')
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('documentLibrary.outdated'))
  } finally { deciding.value = false }
}

async function confirmReview(action: 'new' | 'version') {
  const target = action === 'version' ? versionOf.value : undefined
  const item = reviewItem.value
  if (!item || target === null || deciding.value || !editable.value || !directActivation.value) return
  if (!item.pendingId) {
    void queue.resolve(item, target)
    reviewItem.value = null
    return
  }
  deciding.value = true
  try {
    const result = await confirmOriginal(item.pendingId, item.contentHash, target)
    if (!result.data?.version) throw new Error(t('documentLibrary.outdated'))
    queue.completePending(item.pendingId, 'saved')
    if (reviewItem.value === item) reviewItem.value = null
    if (result.data.sync_failed) MessagePlugin.warning(t('documentLibrary.syncFailed'))
    else if (result.data.version.parse_status === 'parse_failed') MessagePlugin.warning(t('documentLibrary.parseFailed'))
    else MessagePlugin.success(t('documentLibrary.uploadSuccess'))
    void loadDocuments()
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('documentLibrary.uploadFailed'))
  } finally { deciding.value = false }
}

watch([() => auth.user?.id, () => auth.effectiveTenantId, editable], () => {
  sourcesVisible.value = false
  checking.value = undefined
  inboxFailed.value = false
  reviewItem.value = null
  targetID.value = ''
  dragging.value = false
})

// Refresh during long batches without reloading the full document list for every file.
let lastRefresh = 0
watch([() => queue.saved, () => queue.busy], ([saved, busy]) => {
  if (!busy && (saved || queue.pending.length)) {
    void loadDocuments()
    return
  }
  if (!saved || Date.now() - lastRefresh < 2000) return
  lastRefresh = Date.now()
  void loadDocuments(true)
})

async function openVersions(document: LibraryDocument) {
  activeDocumentId.value = document.id
  activeVersion.value = document.current_version
  versionsTitle.value = document.title
  versions.value = []
  syncFailed.value = !!document.failed_count || !!document.needs_sync_retry
  versionsDialog.value = true
  versionsLoading.value = true
  try {
    const result = await listDocumentVersions(document.id)
    if (activeDocumentId.value !== document.id) return
    versions.value = result.data || []
    activeVersion.value = result.current_version ?? document.current_version
    effectiveVersion.value = result.effective_version ?? 0
    baseline.value = effectiveVersion.value || activeVersion.value
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('documentLibrary.versionsFailed'))
  } finally {
    versionsLoading.value = false
  }
}

function uploadRevision(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || !editable.value || !directActivation.value || !versions.value[0]) return
  const { document_id, file_name, version } = versions.value[0]
  enqueue([file], { document_id, file_name, version, title: versionsTitle.value, matched_terms: 0, match_percent: 0 })
  versionsDialog.value = false
}

async function retrySync() {
  if (syncing.value || !canRetrySync.value || !directActivation.value) return
  syncing.value = true
  const id = activeDocumentId.value
  const n = effectiveVersion.value
  try {
    const response = await retryLibrarySync(id, n)
    if (response.data.sync_failed) MessagePlugin.warning(t('documentLibrary.syncFailed'))
    else MessagePlugin.success(a('recorded'))
    await loadDocuments(true)
    const doc = documents.value.find(d => d.id === id)
    if (doc && activeDocumentId.value === id && versionsDialog.value) {
      await openVersions(doc)
      syncFailed.value ||= response.data.sync_failed
    }
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('documentLibrary.versionsFailed'))
  } finally { syncing.value = false }
}

function showLinks(doc: LibraryDocument, rows: LibraryLink[]) {
  doc.link_ids = rows.map(link => link.knowledge_base_id)
  doc.link_names = rows.map(link => link.knowledge_base_name).filter(Boolean)
  doc.link_count = rows.length
  doc.synced_count = rows.filter(link => link.sync_status === 'synced' && link.synced_version === doc.effective_version).length
}

// Older list endpoints only supply counts. Resolve visible, linked rows once
// per list snapshot, with limited concurrency and no requests for empty rows.
const requested = new WeakSet<LibraryDocument>()
async function loadVisibleLinks(rows: LibraryDocument[]) {
  const snapshot = documents.value
  const pending = rows.filter(doc => doc.link_names == null && doc.link_count && !requested.has(doc))
  pending.forEach(doc => requested.add(doc))
  async function resolve() {
    while (pending.length && snapshot === documents.value) {
      const doc = pending.shift()!
      try {
        const result = await listDocumentLinks(doc.id)
        if (snapshot === documents.value && doc.link_names == null) showLinks(doc, result.data || [])
      } catch {
        // Keep the count visible. Refreshing the list retries the lookup.
      }
    }
  }
  await Promise.all(Array.from({ length: Math.min(pending.length, 4) }, resolve))
}

function updateOpenLinks(documentId: string, rows: LibraryLink[]) {
  if (activeDocumentId.value !== documentId) return
  links.value = rows
  const doc = documents.value.find(item => item.id === documentId)
  if (doc) showLinks(doc, rows)
}

async function openLinks(document: LibraryDocument) {
  if (document.effective_version === 0) {
    MessagePlugin.info(a('inactive'))
    return openVersions(document)
  }
  linkVersion.value = document.effective_version || 0
  activeDocumentId.value = document.id
  selectedKnowledgeBaseIds.value = []
  links.value = []
  knowledgeBases.value = []
  linksLoading.value = true
  linksDialog.value = true
  try {
    // Documents exist independently of KBs. Only the link picker needs their list.
    const [result, bases] = await Promise.all([listDocumentLinks(document.id), props.source ? null : listKnowledgeBases()])
    if (activeDocumentId.value !== document.id) return
    updateOpenLinks(document.id, result?.data || [])
    knowledgeBases.value = bases?.data || []
  } catch (error: any) {
    if (activeDocumentId.value !== document.id) return
    linksDialog.value = false
    MessagePlugin.error(error?.message || t('documentLibrary.linksFailed'))
  } finally {
    if (activeDocumentId.value === document.id) linksLoading.value = false
  }
}

async function saveLinks() {
  if (linksLoading.value || !selectedKnowledgeBaseIds.value.length) return
  const documentId = activeDocumentId.value
  const tenant = auth.effectiveTenantId
  const selected = new Set(selectedKnowledgeBaseIds.value)
  const options = new Set(availableKnowledgeBases.value.map(option => option.value))
  if ([...selected].some(id => !options.has(id))) {
    MessagePlugin.error(t('documentLibrary.linkFailed'))
    return
  }
  linksLoading.value = true
  try {
    for (const knowledgeBaseId of selected) {
      if (auth.effectiveTenantId !== tenant || activeDocumentId.value !== documentId) return
      await addDocumentLink(documentId, knowledgeBaseId, props.source ? linkVersion.value : undefined)
    }
    if (activeDocumentId.value !== documentId) return
    selectedKnowledgeBaseIds.value = []
    const result = await listDocumentLinks(documentId)
    updateOpenLinks(documentId, result?.data || [])
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('documentLibrary.linkFailed'))
    if (auth.effectiveTenantId === tenant && activeDocumentId.value === documentId) void loadDocuments(true)
  } finally {
    if (activeDocumentId.value === documentId) linksLoading.value = false
  }
}

async function downloadVersion(version: LibraryVersion) {
  try {
    const blob = await downloadDocumentVersion(activeDocumentId.value, version.version)
    const url = URL.createObjectURL(blob)
    const anchor = document.createElement('a')
    anchor.href = url
    anchor.download = version.file_name
    anchor.click()
    URL.revokeObjectURL(url)
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('documentLibrary.downloadFailed'))
  }
}

async function restoreVersion(version: LibraryVersion) {
  try {
    const response = await restoreDocumentVersion(activeDocumentId.value, version.version, activeVersion.value, !!version.review_note)
    if (response.data?.review_note) MessagePlugin.warning(t('documentLibrary.desk.reviewHold'))
    else if (response.sync_failed) MessagePlugin.warning(t('documentLibrary.syncFailed'))
    else MessagePlugin.success(t('documentLibrary.uploadSuccess'))
    await loadDocuments()
    const document = documents.value.find(item => item.id === activeDocumentId.value)
    if (document) await openVersions(document)
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('documentLibrary.restoreFailed'))
  }
}

function formatSize(size: number) {
  if (size < 1024) return `${size} B`
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`
  return `${(size / (1024 * 1024)).toFixed(1)} MB`
}

function formatDate(value: string) {
  return new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(value))
}

watch(storageKey, () => {
  routing.value = undefined
  documents.value = []
  trash.value = []
  directActivation.value = canManage.value = canPurge.value = false
  linksDialog.value = versionsDialog.value = false
  reviewItem.value = reader.value = null
  activeDocumentId.value = ''
  // The parent remounts this view for a new account or library. The old API
  // instance still targets the previous library until it is unmounted.
  ++listRequest
  clearTimeout(poll)
}, { flush: 'sync' })
onMounted(() => loadDocuments())
</script>

<style scoped lang="less">
.document-library-page { width:100%; height:100%; min-width:0; overflow:auto; color:var(--td-text-color-primary); background:var(--td-bg-color-container); }
.upload-files {max-height:28vh; overflow:auto; overflow-wrap:anywhere; font-size:13px}
.dragging { outline: 2px dashed var(--td-brand-color); outline-offset:-4px; }
.document-library-file-input { display:none; }
.review-actions {display:flex;justify-content:flex-end;gap:8px;flex-wrap:wrap}
.review-name { display:block; overflow-wrap:anywhere; }
.document-version-pill { padding:3px 8px; border-radius:8px; background:var(--td-brand-color-light); color:var(--td-brand-color); font-size:12px; }
.reading { display:grid; grid-template-columns:repeat(auto-fit,minmax(min(380px,100%),1fr)); gap:14px; }
.reading section { padding:14px; border:1px solid var(--td-component-border); border-radius:9px; max-height:63vh; overflow:auto; white-space:pre-wrap; overflow-wrap:anywhere; line-height:1.8; }
.reading strong { display:block; margin-bottom:12px; }
.reading section div { min-height:1em; }
.reading .changed { background:var(--td-error-color-1); }
.reading section+section .changed { background:var(--td-success-color-1); }
.pending-list {margin:16px 0; max-height:38vh; overflow:auto; border:1px solid var(--td-component-border);border-radius:8px}
.incoming-preview {white-space:pre-wrap;overflow-wrap:anywhere;max-height:48vh;overflow:auto}
.pending-list p {margin:0;padding:10px 12px;background:var(--td-bg-color-secondarycontainer);color:var(--td-text-color-secondary);font-size:13px}
.pending-list div {display:flex;gap:10px;align-items:center;padding:12px;flex-wrap:wrap}
.pending-list div+div {border-top:1px solid var(--td-component-border)}
.pending-list strong {flex:1;min-width:140px;overflow-wrap:anywhere}
.pending-list span {color:var(--td-warning-color);font-size:12px}
.candidate-intro { margin: 14px 0; color: var(--td-text-color-secondary); font-size: var(--app-text-sm); }
.candidate-list { display: grid; gap: 9px; max-height: 19vh; overflow: auto; }
.candidate-card { box-sizing:border-box; min-width:0; display: flex; align-items: flex-start; gap: 12px; width: 100%; padding: 13px; border: 1px solid var(--td-border-level-1-color); border-radius: var(--app-radius-sm); background: var(--td-bg-color-container); color: inherit; text-align: left; cursor: pointer; &:hover { border-color: var(--td-brand-color); background: var(--td-brand-color-light); } &:disabled { opacity: .65; cursor: wait; } }
.candidate-card:has(input:checked) { border-color: var(--td-brand-color); }
.candidate-card__body { display: grid; flex: 1; gap: 4px; min-width: 0; strong { font-size: var(--app-text-sm); } span { overflow: hidden; color: var(--td-text-color-secondary); font-size: var(--app-text-xs); text-overflow: ellipsis; white-space: nowrap; } .candidate-excerpt { display: -webkit-box; white-space: normal; -webkit-box-orient: vertical; -webkit-line-clamp: 2; } }
.candidate-match { flex: 0 0 auto; color: var(--td-text-color-placeholder); font-size: var(--app-text-xs); }
.versions-list { display: grid; gap: 4px; }
.version-tools { display:flex; flex-wrap:wrap; gap:8px; align-items:center; justify-content:space-between; }
.version-tools select { color:inherit; background:var(--td-bg-color-container); border:1px solid var(--td-component-border); padding:4px; }
.audit { overflow-wrap:anywhere; font-size:12px; color:var(--td-text-color-secondary); }
.version-row { display: grid; grid-template-columns: minmax(0,1fr); align-items: center; gap: 7px 16px; padding: 13px 0; border-bottom: 1px solid var(--td-border-level-1-color); &:last-child { border-bottom: 0; } time { color: var(--td-text-color-placeholder); font-size: var(--app-text-xs); } }
.version-row__identity { display: flex; align-items: center; gap: 8px; }
.version-row__file { overflow: hidden; color: var(--td-text-color-secondary); font-size: var(--app-text-xs); text-overflow: ellipsis; white-space: nowrap; }

.versions-loading { display: grid; min-height: 150px; place-items: center; }
.library-links-current { display: grid; gap: 7px; margin-bottom: 16px; }
.library-link-row { display: flex; align-items: center; justify-content: space-between; padding: 8px 10px; border-radius: var(--app-radius-xs); background: var(--td-bg-color-secondarycontainer); font-size: var(--app-text-sm); }
.library-link-status { color: var(--td-text-color-secondary); font-size: var(--app-text-xs); &.is-failed { color: var(--td-error-color); } &.is-synced { color: var(--td-success-color); } }
.library-links-empty { margin: 0; color: var(--td-text-color-secondary); font-size: var(--app-text-sm); }
</style>
