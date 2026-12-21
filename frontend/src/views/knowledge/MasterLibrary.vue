<template>
  <MasterRecycleBin v-if="route.query.view === 'trash' && base && editable" :key="base.id" :kb="base.id"
    @close="router.push({ query: { ...route.query, view: undefined } })" />
  <main v-else class="master-library">
    <header class="heading">
      <h1><t-icon name="folder-open" size="24px" />{{ t('documentLibrary.title') }}</h1>
      <span v-if="base && !editable" class="readonly"><t-icon name="lock-on" size="13px" />{{ t('documentLibrary.readOnly') }}</span>
      <t-button theme="default" variant="outline" size="small" :loading="initializing" @click="refresh">
        <template #icon><t-icon name="refresh" /></template>{{ t('common.refresh') }}
      </t-button>
      <t-button v-if="editable" variant="outline" theme="default" @click="router.push({ query: { ...route.query, view: 'trash' } })">
        <template #icon><t-icon name="delete" /></template>{{ t('documentLibrary.bin.title') }}
      </t-button>
      <t-button v-if="editable" theme="primary" @click="open('upload')">
        <template #icon><t-icon name="upload" /></template>{{ t('documentLibrary.upload') }}
      </t-button>
    </header>

    <div v-if="!base" class="notice" role="status">
      <t-loading v-if="initializing" />
      <template v-else>
        <t-icon name="folder-open" size="36px" />
        <span>{{ unavailable ? t('documentLibrary.noMaster') : t('knowledgeBase.loadingFailed') }}</span>
        <t-button variant="outline" @click="refresh">{{ t('common.retry') }}</t-button>
      </template>
    </div>
    <div v-else class="workspace">
      <aside class="navigation" :class="{ collapsed }">
        <KbFolderTree v-model:collapsed="collapsed" :tree="tree" :selected-path="path" :root-label="base.name"
          :can-edit="editable && !renaming" @rename="renameFolder" @select="path = $event" />
        <section v-if="!collapsed && tags.length" class="tags">
          <h2>{{ t('knowledgeBase.tagLabel') }}</h2>
          <button type="button" :class="{ chosen: !tag }" :aria-pressed="!tag" @click="tag = ''">
            <t-icon name="view-list" /><span>{{ t('knowledgeBase.allTags') }}</span>
          </button>
          <button v-for="item in tags" :key="item.id" type="button" :title="item.name"
            :aria-pressed="tag === item.id" :class="{ chosen: tag === item.id }" @click="tag = tag === item.id ? '' : item.id">
            <t-icon name="tag" /><span>{{ item.name }}</span><small>{{ item.knowledge_count }}</small>
          </button>
        </section>
      </aside>

      <section class="files">
        <div class="tools">
          <t-input v-model="search" class="search" clearable :placeholder="t('knowledgeBase.docSearchPlaceholder')"
            :aria-label="t('documentLibrary.search')" @enter="applySearch" @clear="resetSearch">
            <template #prefix-icon><t-icon name="search" /></template>
          </t-input>
          <t-select v-model="fileType" class="filter" :options="fileTypes" :placeholder="t('knowledgeBase.allFileTypes')"
            :aria-label="t('knowledgeBase.fileTypeFilter')" />
          <t-select v-model="sort" class="filter" :options="sortOptions" :aria-label="t('knowledgeBase.sort.title')">
            <template #prefixIcon><t-icon name="order-descending" /></template>
          </t-select>
        </div>
        <div v-if="selected.size" class="batch">
          <strong>{{ t('knowledgeBase.selectedCount', { count: selected.size }) }}</strong>
          <t-button v-if="batchFiles.length" size="small" variant="outline" :loading="zipping" @click="downloadBatch">
            {{ t('knowledgeBase.batchDownload') }}
          </t-button>
          <t-button v-if="editable" size="small" variant="outline" @click="open('move', selectedItems)">{{ t('knowledgeBase.moveToFolder.action') }}</t-button>
          <t-button v-if="editable" size="small" variant="outline" @click="open('tags', selectedItems)">{{ t('documentLibrary.addTags') }}</t-button>
          <t-button v-if="editable && selectedItems.every(row => row.type === 'file')" size="small" variant="outline" theme="danger"
            @click="binIds = selectedItems.map(row => row.id)">{{ t('documentLibrary.bin.remove') }}</t-button>
          <t-button size="small" variant="text" theme="default" @click="selected.clear()">{{ t('knowledgeBase.clearSelection') }}</t-button>
        </div>
        <div v-else class="location">
          <nav :aria-label="t('knowledgeBase.folderTree.title')">
            <template v-if="base.sharedBy">{{ base.sharedBy }}<t-icon name="chevron-right" /></template>
            <button type="button" @click="path = ''">{{ base.name }}</button>
            <template v-for="part in folderBreadcrumbs(path)" :key="part.path">
              <t-icon name="chevron-right" />
              <button type="button" :title="part.name" @click="path = part.path">{{ part.name }}</button>
            </template>
          </nav>
          <span v-if="!busy && !failed">{{ t('knowledgeBase.documentCount', { count: total }) }}</span>
          <t-button v-if="isFiltered" variant="text" size="small" theme="primary" @click="clearFilters">
            {{ t('knowledgeBase.clearFilters') }}
          </t-button>
        </div>

        <div v-if="failed || !rows.length" class="notice" role="status">
          <t-loading v-if="busy" />
          <template v-else-if="failed">
            {{ t('documentLibrary.loadFailed') }}
            <t-button variant="outline" @click="refresh">{{ t('common.retry') }}</t-button>
          </template>
          <template v-else>
            <t-icon :name="isFiltered ? 'search' : 'folder-open'" size="36px" />
            {{ isFiltered ? t('knowledgeBase.folderTree.emptySearch') : t('knowledgeBase.folderTree.emptyFolder') }}
          </template>
        </div>
        <div v-else class="table-scroll">
          <table>
            <thead>
              <tr>
                <th v-if="selectable.length" class="check">
                  <t-checkbox :checked="selected.size === selectable.length" :indeterminate="selected.size > 0 && selected.size < selectable.length"
                    :aria-label="t('knowledgeBase.selectLoaded')" @change="selectPage" />
                </th>
                <th>{{ t('documentLibrary.fileName') }}</th>
                <th class="labels">{{ t('knowledgeBase.tagLabel') }}</th>
                <th class="size">{{ t('documentLibrary.fileSize') }}</th>
                <th class="date">{{ t('knowledgeBase.sort.updatedTime') }}</th>
                <th class="status">{{ t('documentLibrary.revisions.parseStatus') }}</th>
                <th class="release">{{ t('documentLibrary.revisions.versionStatus') }}</th>
                <th class="actions">{{ t('documentLibrary.actions') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="item in rows" :key="item.id">
                <td v-if="selectable.length" class="check">
                  <t-checkbox :checked="selected.has(item.id)" :disabled="!editable && !canDownload(item)"
                    :aria-label="fileName(item)" @change="toggle(item.id)" />
                </td>
                <td>
                  <button class="filename" type="button" :title="fileName(item)" @click="preview = item">
                    <DocumentFileIcon :source-type="item.type" :file-name="fileName(item)" />
                    <span class="identity">
                      <span>{{ fileName(item) }}</span>
                      <small v-if="item.folder_path">{{ item.folder_path }}</small>
                    </span>
                  </button>
                </td>
                <td class="labels">
                  <div v-if="item.tags?.length" class="badges">
                    <button v-for="label in item.tags" :key="label.id" :title="label.name" type="button"
                      :class="{ chosen: label.id === tag }" @click="tag = tag === label.id ? '' : label.id">
                      {{ label.name }}
                    </button>
                  </div>
                  <span v-else class="muted">—</span>
                </td>
                <td class="size">{{ formatFileSize(item.file_size) || '—' }}</td>
                <td class="date">{{ formatDate(item.updated_at) }}</td>
                <td class="status">
                  <span :class="item.parse_status">{{ parseLabel(item.parse_status) }}</span>
                </td>
                <td class="release">
                  <button v-if="releaseLabels[item.id]" class="version-state" :class="releaseLabels[item.id].state" @click="versions = item">
                    V{{ releaseLabels[item.id].version }} · {{ t('documentLibrary.revisions.' + releaseLabels[item.id].state) }}
                  </button>
                  <span v-else-if="item.type !== 'file' || loadingStates" class="muted">—</span>
                  <button v-else class="version-state" @click="versions = item">
                    {{ t(statesFailed ? 'documentLibrary.versionsFailed' : 'documentLibrary.revisions.unmanaged') }}
                  </button>
                </td>
                <td class="actions">
                  <t-button variant="text" theme="default" shape="square" :title="t('preview.tab')" :aria-label="t('preview.tab')"
                    @click="preview = item"><t-icon name="browse" size="17px" /></t-button>
                  <t-button v-if="item.type === 'file'" variant="text" theme="default" shape="square"
                    :title="t('documentLibrary.versions')" :aria-label="t('documentLibrary.versions')" @click="versions = item">
                    <t-icon name="history" size="17px" />
                  </t-button>
                  <t-dropdown trigger="click" placement="bottom-right" :min-column-width="158" attach="body">
                    <t-button variant="text" theme="default" shape="square" :title="t('documentLibrary.more')"
                      :aria-label="t('documentLibrary.more')" :loading="downloading.has(item.id)">
                      <t-icon name="more" size="18px" />
                    </t-button>
                    <template #dropdown>
                      <t-dropdown-menu>
                        <t-dropdown-item @click="open('details', [item])"><t-icon name="file" /> {{ t('documentLibrary.details') }}</t-dropdown-item>
                        <t-dropdown-item v-if="item.type === 'file'" @click="versions = item"><t-icon name="history" /> {{ t('documentLibrary.versions') }}</t-dropdown-item>
                        <t-dropdown-item v-if="editable" @click="open('tags', [item])"><t-icon name="tag" /> {{ t('documentLibrary.editTags') }}</t-dropdown-item>
                        <t-dropdown-item v-if="editable" @click="open('metadata', [item])"><t-icon name="edit" /> {{ t('documentLibrary.editMetadata') }}</t-dropdown-item>
                        <t-dropdown-item v-if="canDownload(item)" @click="download(item)"><t-icon name="download" /> {{ t('documentLibrary.download') }}</t-dropdown-item>
                        <t-dropdown-item v-if="item.channel !== 'master_archive'" @click="trace = item"><t-icon name="chart-bar" /> {{ t('knowledgeStages.viewTrace') }}</t-dropdown-item>
                        <t-dropdown-item v-if="editable" @click="open('move', [item])"><t-icon name="folder" /> {{ t('knowledgeBase.moveToFolder.action') }}</t-dropdown-item>
                        <t-dropdown-item v-if="editable || canDownload(item)" @click="selected.add(item.id)"><t-icon name="queue" /> {{ t('menu.batchManage') }}</t-dropdown-item>
                        <t-dropdown-item v-if="editable && item.type === 'file'" theme="error" @click="binIds = [item.id]">
                          <t-icon name="delete" /> {{ t('documentLibrary.bin.remove') }}
                        </t-dropdown-item>
                      </t-dropdown-menu>
                    </template>
                  </t-dropdown>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <t-pagination v-if="total > 0 && !failed" v-model:current="page" v-model:page-size="pageSize"
          :total="total" :page-size-options="[20, 50, 100]" :show-page-number="true" :show-jumper="false"
          :total-content="false" :max-page-btn="5" size="small" @page-size-change="page = 1" />
      </section>
    </div>
    <MasterTrash v-if="binIds && base && editable" :key="base.id" :kb="base.id" :ids="binIds"
      @close="binIds = null" @saved="refresh" />
    <MasterVersions v-if="versions && base" :kb-id="base.id" :file="versions" :editable="editable"
      :downloadable="canDownload(versions)" @loaded="noteHistory" @close="closeVersions" @download="downloadRevision" />
    <MasterFileDialog v-if="dialog && base" :base="base" :tree="tree" :path="path" :tags="tags" :editable="editable"
      :action="dialog.action" :items="dialog.items" @close="dialog = null" @queued="queued" @saved="saved" />
    <t-drawer v-if="trace" attach="body" :visible="true" :header="false" :footer="false" size="min(880px, 96vw)" @close="trace = null">
      <KnowledgeProcessingTimeline :knowledge-id="trace.id" :parse-status="trace.parse_status"
        :doc-title="fileName(trace)" read-only show-close @close="trace = null" />
    </t-drawer>
    <MasterFilePreview v-if="preview && base" :key="preview.id" :file="preview" :kb-id="base.id"
      :downloadable="canDownload(preview)" @close="preview = null" @download="download(preview)" />
  </main>
</template>

<script setup lang="ts">
import { computed, ref, watch, onMounted, onBeforeUnmount, defineAsyncComponent } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { listSharedKnowledgeBases } from '@/api/organization'
import { useAuthStore } from '@/stores/auth'
import {
  getKnowledgeDetails, listKnowledgeBases, listKnowledgeFiles, listKnowledgeFolders, listKnowledgeTags,
  batchDownloadKnowledge, renameKnowledgeFolder, downKnowledgeDetails, type KnowledgeFolderTree,
} from '@/api/knowledge-base'
import { formatFileSize } from '@/utils/files'
import KbFolderTree from './components/KbFolderTree.vue'
import DocumentFileIcon from './components/DocumentFileIcon.vue'
import MasterFilePreview from './components/MasterFilePreview.vue'
import MasterFileDialog from './components/MasterFileDialog.vue'
import { canManageFiles, type MasterAction } from './masterActions'
import { canMoveFolderTo, folderBreadcrumbs, folderPathExists } from './folderTree'
import { DEFAULT_DOCUMENT_SORT, DOCUMENT_SORT_OPTIONS, type DocumentSortValue } from './documentSorting'
import { isBatchDownloadableKnowledge, resolveKnowledgeDownloadFileName } from './knowledgeDownloadFileName'
import { resolveMaster, masterFileQuery, type MasterBase, type MasterFile, type LibraryTag } from './masterLibrary'

import { masterStatuses, type VersionHistory, type Revision } from '@/api/document-library/masterVersions'
const binIds = ref<string[] | null>(null)
const MasterRecycleBin = defineAsyncComponent(() => import('./components/MasterRecycleBin.vue'))
const MasterTrash = defineAsyncComponent(() => import('./components/MasterTrash.vue'))
const MasterVersions = defineAsyncComponent(() => import('./components/MasterVersions.vue'))
const KnowledgeProcessingTimeline = defineAsyncComponent(() => import('@/components/knowledge-processing-timeline.vue'))
const { t, locale } = useI18n()
const auth = useAuthStore()
const base = ref<MasterBase | null>(null)
const tree = ref<KnowledgeFolderTree | null>(null)
const tags = ref<LibraryTag[]>([])
const initializing = ref(false)
const unavailable = ref(false)
const collapsed = ref(false)
const path = ref('')
const tag = ref('')
const fileType = ref('')
const search = ref('')
const keyword = ref('')
const sort = ref<DocumentSortValue>(DEFAULT_DOCUMENT_SORT)
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
const rows = ref<MasterFile[]>([])
const busy = ref(false)
const failed = ref(false)
const preview = ref<MasterFile | null>(null)
const versions = ref<MasterFile | null>(null)
const releaseLabels = ref<Record<string, { version: number; state: string }>>({})
function noteHistory(history: VersionHistory) {
  for (const row of history.versions) {
    const n = row.version
    const state = n === history.current ? 'current' : n === history.scheduled ? 'scheduled'
      : history.released[n] ? 'past' : 'pending'
    releaseLabels.value[row.knowledge_id] = { version: n, state }
  }
}
const loadingStates = ref(false)
const statesFailed = ref(false)
async function showArchiveStatus(kbId: string, list: MasterFile[], signal: AbortSignal) {
  const ids = list.filter(row => row.type === 'file').map(row => row.id)
  if (!ids.length || signal.aborted) return
  loadingStates.value = true
  statesFailed.value = false
  try {
    const data = await masterStatuses(kbId, ids, signal)
    if (signal.aborted) return
    releaseLabels.value = data
    const due = Math.min(...Object.values(data).map(row => row.effective_at ? Date.parse(row.effective_at) : Infinity))
    if (Number.isFinite(due)) {
      const timer = setTimeout(() => void showArchiveStatus(kbId, list, signal),
        Math.min(3600000, Math.max(5000, due - Date.now() + 500)))
      signal.addEventListener('abort', () => clearTimeout(timer), { once: true })
    }
  } catch {
    if (!signal.aborted) statesFailed.value = true
  } finally {
    if (!signal.aborted) loadingStates.value = false
  }
}
const route = useRoute()
const router = useRouter()
watch([base, () => route.query.revision], async ([master, id], _, cleanup) => {
  if (!master || typeof id !== 'string' || !id) return
  let stale = false
  cleanup(() => { stale = true })
  try {
    const result = await getKnowledgeDetails(id)
    if (stale) return
    if (result.data?.id !== id || result.data.knowledge_base_id !== master.id || result.data.type !== 'file') {
      throw new Error()
    }
    versions.value = result.data
  } catch {
    if (!stale) MessagePlugin.warning(t('documentLibrary.versionsFailed'))
  } finally {
    if (!stale) void router.replace({ query: { ...route.query, revision: undefined } })
  }
}, { immediate: true })

function closeVersions(changed: boolean) {
  versions.value = null
  if (changed) void refresh()
}
function downloadRevision(rev: Revision) {
  if (!versions.value || !canDownload(versions.value)) return
  void download({ ...versions.value, id: rev.knowledge_id, file_name: rev.file_name, title: rev.file_name })
}
const downloading = ref(new Set<string>())
const fileTypes = computed(() => [
  { label: t('knowledgeBase.allFileTypes'), value: '' },
  ...['doc', 'docx', 'pdf', 'md', 'txt', 'xlsx', 'xls', 'pptx', 'ppt', 'csv', 'wps', 'et', 'dps', 'epub', 'mhtml']
    .map(value => ({ value, label: value.toUpperCase() })),
])
const sortOptions = computed(() => DOCUMENT_SORT_OPTIONS.map(option => ({
  label: t('knowledgeBase.sort.' + option.labelKey), value: option.value,
})))
const isFiltered = computed(() => !!(tag.value || fileType.value || keyword.value))
function applySearch() { keyword.value = search.value.trim() }
function resetSearch() { search.value = keyword.value = '' }
function clearFilters() {
  resetSearch()
  tag.value = fileType.value = ''
}
watch(search, (_, __, onCleanup) => {
  const timer = setTimeout(applySearch, 250)
  onCleanup(() => clearTimeout(timer))
})
watch([keyword, tag, path, fileType, sort, pageSize], () => { page.value = 1 }, { flush: 'sync' })

watch(() => route.query.view, (view, old) => {
  if (old === 'trash' && view !== 'trash') void refresh()
})
let generation = 0
async function refresh() {
  const current = ++generation
  const tenant = auth.effectiveTenantId
  binIds.value = null
  dialog.value = null
  versions.value = null
  trace.value = null
  selected.value.clear()
  uploadsChanged.value = false
  zipRequest?.abort()
  preview.value = base.value = tree.value = null
  rows.value = []
  total.value = 0
  tags.value = []
  unavailable.value = false
  initializing.value = true
  try {
    const [result, shared] = await Promise.all([listKnowledgeBases(), listSharedKnowledgeBases()])
    if (current !== generation) return
    const master = resolveMaster(result.data || [], tenant, import.meta.env.VITE_MASTER_KB_ID?.trim(), shared.data)
    if (!master) {
      unavailable.value = !!shared.success
      return
    }
    const [folders, labels] = await Promise.all([listKnowledgeFolders(master.id), readTags(master.id, current)])
    if (current !== generation) return
    tree.value = folders.data
    tags.value = labels
    if (!folderPathExists(tree.value?.folders || [], path.value)) path.value = ''
    if (!labels.some(item => item.id === tag.value)) tag.value = ''
    base.value = master
  } catch {
    if (current === generation) base.value = null
  } finally {
    if (current === generation) initializing.value = false
  }
}

async function readTags(id: string, current: number) {
  const labels: LibraryTag[] = []
  for (let n = 1; current === generation; n++) {
    const { data } = await listKnowledgeTags(id, { page: n, page_size: 100 })
    const batch: LibraryTag[] = data?.data || []
    labels.push(...batch.map(item => ({ ...item, id: String(item.id) })))
    if (!batch.length || labels.length >= (data?.total || 0)) break
  }
  return labels
}

const editable = computed(() => canManageFiles(base.value, auth.user?.id, auth.hasRole('contributor'), auth.hasRole('admin')))
const dialog = ref<{ action: MasterAction; items: MasterFile[] } | null>(null)
const trace = ref<MasterFile | null>(null)
const selected = ref(new Set<string>())
const selectedItems = computed(() => rows.value.filter(item => selected.value.has(item.id)))
const selectable = computed(() => rows.value.filter(item => editable.value || canDownload(item)))
const batchFiles = computed(() => selectedItems.value.filter(canDownload))
const renaming = ref(false)
const zipping = ref(false)
let zipRequest: AbortController | undefined

function open(action: MasterAction, items: MasterFile[] = []) {
  if (action !== 'details' && !editable.value) return
  dialog.value = { action, items }
}
function toggle(id: string) {
  if (selected.value.has(id)) selected.value.delete(id)
  else selected.value.add(id)
}
function selectPage() {
  selected.value = new Set(selected.value.size === selectable.value.length ? [] : selectable.value.map(item => item.id))
}
function saved(destination?: string) {
  dialog.value = null
  if (destination !== undefined) path.value = destination
  void refresh()
}
function queued() {
  dialog.value = null
  clearFilters()
  page.value = 1
  sort.value = DEFAULT_DOCUMENT_SORT
}

async function renameFolder({ from, to }: { from: string; to: string }) {
  if (!editable.value || !base.value || !from || !to || renaming.value) return
  if (!canMoveFolderTo(from, to)) return MessagePlugin.warning(t('knowledgeBase.folderTree.renameInvalid'))
  if (folderPathExists(tree.value?.folders || [], to)) return MessagePlugin.warning(t('knowledgeBase.moveToFolder.duplicate'))
  const stamp = generation
  renaming.value = true
  try {
    const result = await renameKnowledgeFolder(base.value.id, from, to)
    if (stamp !== generation) return
    if (!result.data?.moved_count) throw new Error()
    if (path.value === from || path.value.startsWith(from + '/')) path.value = to + path.value.slice(from.length)
    MessagePlugin.success(t('knowledgeBase.folderTree.renameSuccess'))
    await refresh()
  } catch {
    MessagePlugin.error(t('knowledgeBase.folderTree.renameFailed'))
  } finally {
    renaming.value = false
  }
}

function saveBlob(blob: Blob, name: string) {
  const link = document.createElement('a')
  link.href = URL.createObjectURL(blob)
  link.download = name
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}
async function downloadBatch() {
  const files = batchFiles.value
  if (!base.value || !files.length || zipping.value) return
  if (files.length > 200 || files.reduce((sum, file) => sum + Number(file.file_size || 0), 0) > 512 * 1024 * 1024) {
    return MessagePlugin.warning(t('knowledgeBase.batchDownloadTooLarge'))
  }
  const controller = new AbortController()
  zipRequest = controller
  zipping.value = true
  try {
    const blob = await batchDownloadKnowledge(base.value.id, files.map(file => file.id), controller.signal)
    if (!controller.signal.aborted) saveBlob(blob, 'documents-' + Date.now() + '.zip')
  } catch {
    if (!controller.signal.aborted) MessagePlugin.error(t('knowledgeBase.batchDownloadFailed'))
  } finally {
    zipping.value = false
  }
}

// Background transfers may finish while the user is editing another document.
// Defer the reload until the current dialog or selection is dismissed.
const uploadsChanged = ref(false)
function uploaded(event: Event) {
  const detail = (event as CustomEvent).detail
  if (base.value && detail?.kbId === base.value.id) uploadsChanged.value = true
}
watch(() => uploadsChanged.value && !binIds.value && !versions.value && !dialog.value && !preview.value && !trace.value &&
  !renaming.value && !selected.value.size && !initializing.value, ready => {
  if (ready) void refresh()
})
onMounted(() => window.addEventListener('knowledgeFileUploaded', uploaded))
onBeforeUnmount(() => {
  generation++
  zipRequest?.abort()
  window.removeEventListener('knowledgeFileUploaded', uploaded)
})

watch([() => auth.effectiveTenantId, () => auth.user?.id], () => {
  releaseLabels.value = {}
  clearFilters()
  path.value = ''
  page.value = 1
  void refresh()
}, { immediate: true })

const query = computed(() => masterFileQuery({
  path: path.value, keyword: keyword.value, fileType: fileType.value, tag: tag.value, sort: sort.value,
}, page.value, pageSize.value))
watch([base, query], async ([master, params], _, onCleanup) => {
  if (!master) return
  selected.value.clear()
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  busy.value = true
  failed.value = false
  rows.value = []
  try {
    const result = await listKnowledgeFiles(master.id, { ...params, master_library: true }, { signal: controller.signal })
    if (controller.signal.aborted) return
    total.value = Number(result.total || 0)
    const lastPage = Math.max(1, Math.ceil(total.value / pageSize.value))
    if (page.value > lastPage) {
      page.value = lastPage
      return
    }
    rows.value = (result.data || []).map((item: MasterFile) => ({
      ...item, tags: item.tags?.map(label => ({ ...label, id: String(label.id) })),
    }))
    releaseLabels.value = {}
    void showArchiveStatus(master.id, rows.value, controller.signal)
  } catch {
    if (!controller.signal.aborted) failed.value = true
  } finally {
    if (!controller.signal.aborted) busy.value = false
  }
})

const fileName = (item: MasterFile) => item.file_name || item.title
const dateFormat = computed(() => new Intl.DateTimeFormat(locale.value, {
  year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false,
}))
const formatDate = (value: string) => value ? dateFormat.value.format(new Date(value)) : '—'
const parseLabel = (status: string) => status ? t('knowledgeBase.parseStatus' + status[0].toUpperCase() + status.slice(1)) : ''

function canDownload(item: MasterFile) {
  const permission = base.value?.my_permission
  return auth.hasRole('contributor') && (!permission || ['owner', 'admin', 'editor'].includes(permission))
    && isBatchDownloadableKnowledge(item)
}
async function download(item: MasterFile | null) {
  if (!item || !canDownload(item) || downloading.value.has(item.id)) return
  const current = generation
  downloading.value.add(item.id)
  try {
    const blob = await downKnowledgeDetails(item.id)
    if (current !== generation) return
    saveBlob(blob, resolveKnowledgeDownloadFileName(item))
  } catch {
    MessagePlugin.error(t('documentLibrary.downloadFailed'))
  } finally {
    downloading.value.delete(item.id)
  }
}
</script>

<style scoped lang="less">
.master-library {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  height: 100%;
  box-sizing: border-box;
  padding: 20px 26px 14px;
  container-type: inline-size;
  color: var(--td-text-color-primary);
  font-size: var(--app-text-sm);
  background: var(--td-bg-color-container);
}
.heading, h1, .readonly, .workspace, .tools, .location, nav, .badges, .filename, .tags button {
  display: flex;
  align-items: center;
  gap: 10px;
}
.heading {
  padding-bottom: 16px;
  border-bottom: 1px solid var(--td-component-stroke);
  h1 { font-size: 22px; font-weight: 600; margin: 0; }
  .t-button:first-of-type { margin-left: auto; }
}
.readonly {
  gap: 4px;
  padding: 2px 7px;
  border-radius: 5px;
  font-size: 12px;
  color: var(--td-text-color-secondary);
  background: var(--td-bg-color-secondarycontainer);
}
.workspace { flex: 1; min-height: 0; align-items: stretch; gap: 22px; padding-top: 18px; }
.navigation, .files, .notice { display: flex; flex-direction: column; min-height: 0; min-width: 0; }
.navigation {
  width: 210px;
  padding-right: 14px;
  border-right: 1px solid var(--td-component-stroke);
  &.collapsed { width: 32px; padding-right: 6px; }
  .kb-folder-tree { width: 100%; max-height: 55%; border: 0; padding: 0; margin: 0; }
}
.tags button, nav button, .badges button, .filename {
  border: 0;
  background: none;
  color: inherit;
  cursor: pointer;
  font: inherit;
  padding: 0;
  text-align: left;
}
.tags button span, nav button, .identity > *, .badges button {
  white-space: nowrap;
  text-overflow: ellipsis;
  overflow: hidden;
}
.tags {
  margin-top: 20px;
  border-top: 1px solid var(--td-component-stroke);
  overflow: auto;
  h2 { font-size: 13px; margin: 16px 8px 10px; font-weight: 500; color: var(--td-text-color-secondary); }
  button { width: 100%; border-radius: 6px; padding: 9px 10px; }
  button:hover { background: var(--td-bg-color-container-hover); }
  small { margin-left: auto; font-size: 12px; color: var(--td-text-color-secondary); }
  .t-icon { flex-shrink: 0; }
}
.files, .notice { flex: 1; }
.tools {
  .search { flex: 1; max-width: 440px; min-width: 0; margin-right: auto; }
  .filter { width: 148px; }
}
.location {
  min-height: 46px;
  color: var(--td-text-color-secondary);
  font-size: 13px;
  nav { gap: 4px; min-width: 0; color: var(--td-text-color-primary); font-weight: 500; }
  span, .t-icon { flex-shrink: 0; }
}
.notice { justify-content: center; align-items: center; gap: 12px; color: var(--td-text-color-secondary); }
.table-scroll { flex: 1; overflow: auto; }
table { width: 100%; table-layout: fixed; border-spacing: 0; color: var(--td-text-color-secondary); }
th, td { text-align: left; padding: 0 12px; box-sizing: border-box; }
th {
  position: sticky;
  top: 0;
  z-index: 1;
  height: 38px;
  font-size: 13px;
  font-weight: 500;
  background: var(--td-bg-color-secondarycontainer);
  &:first-child { border-radius: 6px 0 0 6px; }
  &:last-child { border-radius: 0 6px 6px 0; }
}
td { height: 56px; padding-block: 6px; border-bottom: 1px solid var(--td-component-stroke); }
tbody tr:hover { background: var(--td-bg-color-container-hover); }
.batch { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; min-height: 46px; padding-block: 4px; }
.batch strong { color: var(--td-brand-color); font-weight: 500; margin-right: 6px; }
.check { width: 36px; text-align: center; padding: 0; }
.status { width: 100px; font-size: 13px; }
.release { width: 136px; font-size: 13px; overflow-wrap: anywhere; }
.version-state { border: none; border-radius: 4px; background: var(--td-bg-color-secondarycontainer); padding: 3px 6px; cursor: pointer; color: inherit; }
.version-state.current { background: var(--td-brand-color-light); color: var(--td-brand-color); }
.version-state.pending, .version-state.scheduled { color: var(--td-warning-color); }
.status span::before { content: ''; display: inline-block; width: 6px; height: 6px; border-radius: 50%; margin-right: 6px; background: var(--td-warning-color); }
.status .completed::before { background: var(--td-success-color); }
.status .failed::before { background: var(--td-error-color); }
.size { width: 100px; }
.labels { width: 18%; }
.date { width: 180px; }
.actions { width: 124px; text-align: center; white-space: nowrap; }
.filename {
  width: 100%;
  color: var(--td-text-color-primary);
  > :first-child { flex-shrink: 0; transform: scale(.8); }
}
.identity { display: flex; flex-direction: column; min-width: 0; gap: 3px; }
.identity small, .muted { color: var(--td-text-color-placeholder); }
.badges {
  flex-wrap: wrap;
  gap: 4px;
  button {
    max-width: 100%;
    font-size: 12px;
    padding: 2px 7px;
    border-radius: 4px;
    background: var(--td-bg-color-secondarycontainer);
  }
}
.tags button.chosen, .badges button.chosen, .badges button:hover {
  color: var(--td-brand-color);
  background: var(--td-brand-color-light);
}
.filename:hover, nav button:hover { color: var(--td-brand-color); }
.t-pagination { justify-content: flex-end; padding-top: 14px; flex-wrap: wrap; gap: 6px; }
@container (max-width: 1140px) {
  .navigation { width: 178px; }
  .date { display: none; }
  .workspace { gap: 12px; }
}
@container (max-width: 930px) {
  .size { display: none; }
  .tools { flex-wrap: wrap; gap: 6px; }
  .tools .search { flex-basis: 100%; max-width: none; }
  .tools .filter { flex: 1; min-width: 0; }
}
@container (max-width: 840px) {
  .labels { display: none; }
}
@container (max-width: 700px) {
  .workspace { flex-direction: column; }
  .navigation, .navigation.collapsed { width: 100%; max-height: 30%; padding: 0; border-right: none; }
  .navigation .kb-folder-tree { max-height: 120px; flex-shrink: 1; }
  .tags { display: flex; flex-shrink: 0; margin-top: 4px; border-top: 0; }
  .tags h2, .labels, .status { display: none; }
  .release { width: 104px; }
  .tags button { width: auto; flex-shrink: 0; }
  .actions { width: 100px; padding-inline: 0; }
  th, td { padding-inline: 4px; }
}
</style>
