<template>
  <main class="document-library-page">
    <header class="document-library-header">
      <div class="document-library-heading">
        <span class="document-library-icon"><t-icon name="file" /></span>
        <div>
          <h1>{{ $t('documentLibrary.title') }}</h1>
          <p>{{ $t('documentLibrary.subtitle') }}</p>
        </div>
      </div>
      <div class="document-library-actions">
        <t-input v-model="query" clearable class="document-library-search"
          :placeholder="$t('documentLibrary.search')" :aria-label="$t('documentLibrary.search')"
          @enter="loadDocuments">
          <template #prefix-icon><t-icon name="search" /></template>
        </t-input>
        <t-button theme="primary" :loading="candidateLoading" @click="chooseFile">
          <template #icon><t-icon name="upload" /></template>
          {{ $t('documentLibrary.upload') }}
        </t-button>
        <input ref="fileInput" class="document-library-file-input" type="file" @change="onFileSelected">
      </div>
    </header>

    <section class="document-library-content">
      <div v-if="loading" class="document-library-loading"><t-loading /></div>
      <div v-else-if="documents.length === 0" class="document-library-empty">
        <t-icon name="file" />
        <strong>{{ query ? $t('documentLibrary.noResults') : $t('documentLibrary.empty') }}</strong>
        <span>{{ $t('documentLibrary.emptyHint') }}</span>
      </div>
      <div v-else class="document-library-list">
        <article v-for="doc in documents" :key="doc.id" class="document-library-row">
          <div class="document-filetype">{{ doc.file_type?.toUpperCase() || 'FILE' }}</div>
          <div class="document-library-row__main">
            <div class="document-library-row__title">
              <h2>{{ doc.title }}</h2>
              <span class="document-version-pill">{{ $t('documentLibrary.version', { version: doc.current_version }) }}</span>
            </div>
            <div class="document-library-row__meta">
              <span>{{ doc.file_name }}</span><span>{{ formatSize(doc.file_size) }}</span>
              <span v-for="tag in tagsFor(doc)" :key="tag" class="document-tag">{{ tag }}</span>
              <span v-if="doc.parse_status === 'parse_failed'" class="document-parse-warning">
                <t-icon name="error-circle" /> {{ $t('documentLibrary.parseFailed') }}
              </span>
            </div>
          </div>
          <t-button variant="outline" size="small" @click="openVersions(doc)">
            <template #icon><t-icon name="history" /></template>
            {{ $t('documentLibrary.versions') }}
          </t-button>
          <t-button variant="text" size="small" @click="openTags(doc)">
            <t-icon name="edit" /> {{ $t('documentLibrary.editTags') }}
          </t-button>
          <t-button variant="text" size="small" @click="openLinks(doc)">
            <t-icon name="link" /> {{ $t('documentLibrary.linkKnowledgeBases') }}
          </t-button>
        </article>
      </div>
    </section>

    <t-dialog v-model:visible="candidateDialog" :header="$t('documentLibrary.candidateTitle')"
      :cancel-btn="$t('documentLibrary.cancel')" :confirm-btn="$t('documentLibrary.createNew')"
      width="640px" :close-on-overlay-click="false" @cancel="closeCandidateDialog" @confirm="uploadAsNew">
      <p class="candidate-intro">{{ $t('documentLibrary.candidateHint') }}</p>
      <div class="candidate-list">
        <button v-for="candidate in candidates" :key="candidate.document_id" class="candidate-card"
          type="button" :disabled="uploading" @click="uploadAsVersion(candidate)">
          <span class="candidate-card__icon"><t-icon name="file" /></span>
          <span class="candidate-card__body">
            <strong>{{ candidate.title }}</strong>
            <span>{{ $t('documentLibrary.version', { version: candidate.version }) }} · {{ candidate.file_name }}</span>
            <span v-if="candidate.excerpt" class="candidate-excerpt">{{ candidate.excerpt }}</span>
          </span>
          <span class="candidate-match">{{ candidate.matched_terms }} {{ $t('documentLibrary.matchedTerms') }}</span>
        </button>
      </div>
    </t-dialog>

    <t-dialog v-model:visible="conflictDialog" :header="$t('documentLibrary.possibleConflicts')"
      :cancel-btn="$t('documentLibrary.cancel')" :confirm-btn="$t('documentLibrary.uploadAnyway')"
      width="720px" @cancel="closeConflictDialog" @confirm="confirmUploadDespiteConflicts">
      <p class="candidate-intro">{{ $t('documentLibrary.conflictHint') }}</p>
      <div class="conflict-list">
        <article v-for="(conflict, index) in conflicts" :key="`${conflict.document_id}-${index}`" class="conflict-card">
          <strong>{{ conflict.title }} · {{ $t('documentLibrary.version', { version: conflict.version }) }}</strong>
          <span class="conflict-reason">{{ conflict.reason }}</span>
          <div class="conflict-clause"><small>{{ $t('documentLibrary.existingClause') }}</small><p>{{ conflict.existing_clause }}</p></div>
          <div class="conflict-clause"><small>{{ $t('documentLibrary.uploadedClause') }}</small><p>{{ conflict.uploaded_clause }}</p></div>
        </article>
      </div>
    </t-dialog>

    <t-dialog v-model:visible="tagsDialog" :header="$t('documentLibrary.editTags')"
      :confirm-btn="$t('documentLibrary.saveTags')" :cancel-btn="$t('documentLibrary.cancel')"
      @confirm="saveTags">
      <t-input v-model="tagsInput" :placeholder="$t('documentLibrary.tagsHint')" />
    </t-dialog>

    <t-dialog v-model:visible="linksDialog" :header="$t('documentLibrary.linkKnowledgeBases')"
      :confirm-btn="$t('documentLibrary.saveLinks')" :cancel-btn="$t('documentLibrary.cancel')"
      @confirm="saveLinks">
      <div class="library-links-current">
        <div v-for="link in links" :key="link.id" class="library-link-row">
          <span>{{ link.knowledge_base_name }}</span>
          <span :class="['library-link-status', `is-${link.sync_status}`]">
            {{ link.sync_status === 'synced' ? $t('documentLibrary.synced') : link.sync_status === 'failed' ? $t('documentLibrary.syncFailed') : $t('documentLibrary.syncing') }}
          </span>
        </div>
        <p v-if="links.length === 0" class="library-links-empty">{{ $t('documentLibrary.noLinkedKnowledgeBases') }}</p>
      </div>
      <t-select v-model="selectedKnowledgeBaseIds" multiple clearable
        :options="availableKnowledgeBases" :placeholder="$t('documentLibrary.chooseKnowledgeBases')" />
    </t-dialog>

    <t-dialog v-model:visible="versionsDialog" :header="versionsTitle" width="640px"
      :footer="false" @close="versionsDialog = false">
      <div v-if="versionsLoading" class="versions-loading"><t-loading /></div>
      <div v-else class="versions-list">
        <div v-for="version in versions" :key="version.id" class="version-row">
          <div class="version-row__identity">
            <strong>{{ $t('documentLibrary.version', { version: version.version }) }}</strong>
            <span v-if="version.version === activeVersion" class="document-version-pill">{{ $t('documentLibrary.latest') }}</span>
          </div>
          <div class="version-row__file">{{ version.file_name }} · {{ formatSize(version.file_size) }}</div>
          <time>{{ formatDate(version.created_at) }}</time>
          <t-button variant="text" size="small" @click="downloadVersion(version)">
            <t-icon name="download" /> {{ $t('documentLibrary.download') }}
          </t-button>
          <t-popconfirm v-if="version.version !== activeVersion" :content="$t('documentLibrary.restoreConfirm')"
            @confirm="restoreVersion(version)">
            <t-button variant="text" size="small"><t-icon name="rollback" /> {{ $t('documentLibrary.restore') }}</t-button>
          </t-popconfirm>
        </div>
      </div>
    </t-dialog>
  </main>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  addDocumentLink, downloadDocumentVersion, findDocumentCandidates, listDocumentLibrary, listDocumentLinks,
  listDocumentVersions, restoreDocumentVersion, updateDocumentTags, uploadLibraryDocument,
  type LibraryCandidate, type LibraryConflict, type LibraryDocument, type LibraryLink, type LibraryVersion,
} from '@/api/document-library'
import { listKnowledgeBases } from '@/api/knowledge-base'

const loading = ref(false)
const { t } = useI18n()
const candidateLoading = ref(false)
const uploading = ref(false)
const versionsLoading = ref(false)
const query = ref('')
const documents = ref<LibraryDocument[]>([])
const candidates = ref<LibraryCandidate[]>([])
const conflicts = ref<LibraryConflict[]>([])
const selectedFile = ref<File | null>(null)
const fileInput = ref<HTMLInputElement | null>(null)
const candidateDialog = ref(false)
const conflictDialog = ref(false)
const versionsDialog = ref(false)
const tagsDialog = ref(false)
const tagsInput = ref('')
const tagsDocumentId = ref('')
const versions = ref<LibraryVersion[]>([])
const activeVersion = ref(0)
const versionsTitle = ref('')
const activeDocumentId = ref('')
const linksDialog = ref(false)
const links = ref<LibraryLink[]>([])
const selectedKnowledgeBaseIds = ref<string[]>([])
const knowledgeBases = ref<Array<{ id: string; name: string; type?: string }>>([])
const availableKnowledgeBases = computed(() => {
  const linked = new Set(links.value.map(link => link.knowledge_base_id))
  return knowledgeBases.value.filter(kb => kb.type !== 'faq' && !linked.has(kb.id))
    .map(kb => ({ label: kb.name, value: kb.id }))
})

async function loadDocuments() {
  loading.value = true
  try {
    const result: any = await listDocumentLibrary(query.value)
    documents.value = result?.data || []
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('documentLibrary.loadFailed'))
  } finally {
    loading.value = false
  }
}

async function loadKnowledgeBases() {
  try {
    const result: any = await listKnowledgeBases()
    knowledgeBases.value = result?.data || []
  } catch (error) {
    console.warn('Failed to load knowledge bases for document links', error)
  }
}

function chooseFile() {
  if (fileInput.value) {
    fileInput.value.value = ''
    fileInput.value.click()
  }
}

async function onFileSelected(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  selectedFile.value = file
  candidateLoading.value = true
  try {
    const result: any = await findDocumentCandidates(file)
    candidates.value = result?.data || []
    conflicts.value = result?.possible_conflicts || []
    if (candidates.value.length > 0) {
      candidateDialog.value = true
    } else {
      await uploadAsNew()
    }
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('documentLibrary.candidateFailed'))
  } finally {
    candidateLoading.value = false
  }
}

async function uploadAsVersion(candidate: LibraryCandidate) {
  if (!selectedFile.value) return
  uploading.value = true
  try {
    await uploadLibraryDocument(selectedFile.value, { documentId: candidate.document_id })
    candidateDialog.value = false
    selectedFile.value = null
    MessagePlugin.success(t('documentLibrary.uploadSuccess'))
    await loadDocuments()
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('documentLibrary.uploadFailed'))
  } finally {
    uploading.value = false
  }
}

async function uploadAsNew() {
  if (!selectedFile.value) return
  candidateDialog.value = false
  if (conflicts.value.length > 0) {
    conflictDialog.value = true
    return
  }
  await persistNewDocument()
}

async function confirmUploadDespiteConflicts() {
  conflictDialog.value = false
  await persistNewDocument()
}

function closeConflictDialog() {
  conflictDialog.value = false
  selectedFile.value = null
}

async function persistNewDocument() {
  if (!selectedFile.value) return
  uploading.value = true
  try {
    await uploadLibraryDocument(selectedFile.value)
    selectedFile.value = null
    MessagePlugin.success(t('documentLibrary.uploadSuccess'))
    await loadDocuments()
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('documentLibrary.uploadFailed'))
  } finally {
    uploading.value = false
  }
}

function closeCandidateDialog() {
  candidateDialog.value = false
  selectedFile.value = null
}

async function openVersions(document: LibraryDocument) {
  activeDocumentId.value = document.id
  activeVersion.value = document.current_version
  versionsTitle.value = `${document.title} · ${document.current_version}`
  versionsDialog.value = true
  versionsLoading.value = true
  try {
    const result: any = await listDocumentVersions(document.id)
    versions.value = result?.data || []
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('documentLibrary.versionsFailed'))
  } finally {
    versionsLoading.value = false
  }
}

function tagsFor(document: LibraryDocument) {
  if (Array.isArray(document.tags)) return document.tags
  try { return JSON.parse(document.tags || '[]') as string[] } catch { return [] }
}

function openTags(document: LibraryDocument) {
  tagsDocumentId.value = document.id
  tagsInput.value = tagsFor(document).join(', ')
  tagsDialog.value = true
}

async function saveTags() {
  try {
    const tags = tagsInput.value.split(/[,，]/).map(value => value.trim()).filter(Boolean)
    await updateDocumentTags(tagsDocumentId.value, tags)
    tagsDialog.value = false
    await loadDocuments()
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('documentLibrary.tagsFailed'))
  }
}

async function openLinks(document: LibraryDocument) {
  activeDocumentId.value = document.id
  selectedKnowledgeBaseIds.value = []
  linksDialog.value = true
  try {
    const result: any = await listDocumentLinks(document.id)
    links.value = result?.data || []
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('documentLibrary.linksFailed'))
  }
}

async function saveLinks() {
  try {
    for (const knowledgeBaseId of selectedKnowledgeBaseIds.value) {
      await addDocumentLink(activeDocumentId.value, knowledgeBaseId)
    }
    selectedKnowledgeBaseIds.value = []
    const result: any = await listDocumentLinks(activeDocumentId.value)
    links.value = result?.data || []
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('documentLibrary.linkFailed'))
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
    await restoreDocumentVersion(activeDocumentId.value, version.version)
    MessagePlugin.success(t('documentLibrary.uploadSuccess'))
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

onMounted(() => {
  void loadDocuments()
  void loadKnowledgeBases()
})
</script>

<style scoped lang="less">
.document-library-page { width: min(1120px, calc(100% - 48px)); margin: 0 auto; padding: 32px 0 56px; color: var(--td-text-color-primary); }
.document-library-header { display: flex; align-items: flex-end; justify-content: space-between; gap: 24px; margin-bottom: 22px; }
.document-library-heading { display: flex; align-items: center; gap: 14px; min-width: 0; }
.document-library-icon { display: grid; width: 44px; height: 44px; place-items: center; border-radius: var(--app-radius-md); background: var(--td-brand-color-light); color: var(--td-brand-color); font-size: var(--app-text-lg); }
.document-library-heading h1 { margin: 0; font-size: var(--app-text-2xl); font-weight: 650; }
.document-library-heading p { margin: 7px 0 0; color: var(--td-text-color-secondary); font-size: var(--app-text-sm); }
.document-library-actions { display: flex; align-items: center; gap: 10px; }
.document-library-search { width: 260px; }
.document-library-file-input { display: none; }
.document-library-content { min-height: 220px; }
.document-library-list { overflow: hidden; border: 1px solid var(--td-border-level-1-color); border-radius: var(--app-radius-md); background: var(--td-bg-color-container); }
.document-library-row { display: flex; align-items: center; gap: 15px; padding: 16px 18px; border-bottom: 1px solid var(--td-border-level-1-color); &:last-child { border-bottom: 0; } }
.document-filetype { display: grid; flex: 0 0 42px; height: 48px; place-items: center; border-radius: var(--app-radius-sm); background: var(--td-bg-color-secondarycontainer); color: var(--td-text-color-secondary); font-size: var(--app-text-2xs); font-weight: 700; }
.document-library-row__main { flex: 1; min-width: 0; }
.document-library-row__title, .document-library-row__meta { display: flex; align-items: center; gap: 9px; min-width: 0; }
.document-library-row__title h2 { overflow: hidden; margin: 0; font-size: var(--app-text-md); font-weight: 600; text-overflow: ellipsis; white-space: nowrap; }
.document-version-pill { flex: 0 0 auto; padding: 3px 8px; border-radius: var(--app-radius-pill); background: var(--td-brand-color-light); color: var(--td-brand-color); font-size: var(--app-text-xs); }
.document-library-row__meta { overflow: hidden; margin-top: 7px; color: var(--td-text-color-placeholder); font-size: var(--app-text-xs); white-space: nowrap; }
.document-parse-warning { display: inline-flex; align-items: center; gap: 4px; color: var(--td-warning-color); }
.document-tag { padding: 2px 7px; border-radius: var(--app-radius-pill); background: var(--td-bg-color-secondarycontainer); color: var(--td-text-color-secondary); }
.document-library-empty, .document-library-loading { display: flex; min-height: 240px; flex-direction: column; align-items: center; justify-content: center; gap: 10px; color: var(--td-text-color-secondary); }
.document-library-empty > :first-child { color: var(--td-brand-color); font-size: var(--app-text-3xl); }
.document-library-empty strong { color: var(--td-text-color-primary); font-size: var(--app-text-lg); }
.candidate-intro { margin: 0 0 14px; color: var(--td-text-color-secondary); font-size: var(--app-text-sm); }
.candidate-list { display: grid; gap: 9px; max-height: 440px; overflow: auto; }
.candidate-card { display: flex; align-items: flex-start; gap: 12px; width: 100%; padding: 13px; border: 1px solid var(--td-border-level-1-color); border-radius: var(--app-radius-sm); background: var(--td-bg-color-container); color: inherit; text-align: left; cursor: pointer; &:hover { border-color: var(--td-brand-color); background: var(--td-brand-color-light); } &:disabled { opacity: .65; cursor: wait; } }
.candidate-card__icon { display: grid; flex: 0 0 34px; height: 34px; place-items: center; border-radius: var(--app-radius-sm); background: var(--td-brand-color-light); color: var(--td-brand-color); }
.candidate-card__body { display: grid; flex: 1; gap: 4px; min-width: 0; strong { font-size: var(--app-text-sm); } span { overflow: hidden; color: var(--td-text-color-secondary); font-size: var(--app-text-xs); text-overflow: ellipsis; white-space: nowrap; } .candidate-excerpt { display: -webkit-box; white-space: normal; -webkit-box-orient: vertical; -webkit-line-clamp: 2; } }
.candidate-match { flex: 0 0 auto; color: var(--td-text-color-placeholder); font-size: var(--app-text-xs); }
.conflict-list { display: grid; gap: 10px; max-height: 460px; overflow: auto; }
.conflict-card { display: grid; gap: 8px; padding: 14px; border: 1px solid var(--td-warning-color); border-radius: var(--app-radius-sm); background: var(--td-bg-color-container); }
.conflict-reason { color: var(--td-warning-color); font-size: var(--app-text-xs); }
.conflict-clause { padding: 9px 10px; border-radius: var(--app-radius-xs); background: var(--td-bg-color-secondarycontainer); small { color: var(--td-text-color-placeholder); } p { margin: 5px 0 0; font-size: var(--app-text-sm); line-height: 1.5; } }
.versions-list { display: grid; gap: 4px; }
.version-row { display: grid; grid-template-columns: 1fr auto; align-items: center; gap: 7px 16px; padding: 13px 0; border-bottom: 1px solid var(--td-border-level-1-color); &:last-child { border-bottom: 0; } time { color: var(--td-text-color-placeholder); font-size: var(--app-text-xs); } }
.version-row__identity { display: flex; align-items: center; gap: 8px; }
.version-row__file { overflow: hidden; color: var(--td-text-color-secondary); font-size: var(--app-text-xs); text-overflow: ellipsis; white-space: nowrap; }
.version-row > :last-child { grid-column: 2; grid-row: 1 / span 2; }
.versions-loading { display: grid; min-height: 150px; place-items: center; }
.library-links-current { display: grid; gap: 7px; margin-bottom: 16px; }
.library-link-row { display: flex; align-items: center; justify-content: space-between; padding: 8px 10px; border-radius: var(--app-radius-xs); background: var(--td-bg-color-secondarycontainer); font-size: var(--app-text-sm); }
.library-link-status { color: var(--td-text-color-secondary); font-size: var(--app-text-xs); &.is-failed { color: var(--td-error-color); } &.is-synced { color: var(--td-success-color); } }
.library-links-empty { margin: 0; color: var(--td-text-color-secondary); font-size: var(--app-text-sm); }
@media (max-width: 760px) { .document-library-page { width: calc(100% - 32px); padding-top: 22px; } .document-library-header { align-items: stretch; flex-direction: column; } .document-library-actions { flex-wrap: wrap; } .document-library-search { flex: 1; min-width: 180px; } .document-library-row { align-items: flex-start; flex-wrap: wrap; } .document-library-row__main { flex-basis: calc(100% - 60px); } .document-library-row > .t-button { margin-left: auto; } }
</style>
