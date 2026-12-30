<template>
  <section class="comparison">
    <div class="names">
      <strong>{{ w('existingText') }} · V{{ version }} · {{ candidate.file_name }}</strong>
      <strong>{{ w('incomingText') }} · {{ item.name }}</strong>
    </div>
    <t-loading v-if="loading" />
    <t-alert v-else-if="failed" theme="warning" :message="w(missingUpload ? 'missingUpload' : 'noText')">
      <template #operation><t-button size="small" variant="text" @click="retry++">{{ t('common.retry') }}</t-button></template>
    </t-alert>
    <template v-else>
      <t-alert v-if="truncated" theme="warning" :message="w('truncated')" />
      <p v-if="!changes.length">{{ truncated ? w('samePreview') : w('same') }}</p>
      <div class="toolbar">
        <t-checkbox v-model="onlyChanges" :disabled="!changes.length">{{ w('diffOnly') }} ({{ changes.length }})</t-checkbox>
        <t-pagination v-if="visible.length > limit" v-model:current="page" :page-size="limit"
          :total="visible.length" :show-page-size="false" :show-jumper="false" size="small"/>
      </div>
      <div :key="page + String(onlyChanges)" class="diff">
        <div v-for="(row,i) in shown" :key="i" class="pair" :class="{edited:row.changed}">
          <div v-for="(side,index) in row.sides" :key="index"><b v-if="row.changed && (side.prefix || side.change || side.suffix)">{{ index ? '+' : '−' }}</b>{{ side.prefix }}<mark v-if="side.change">{{ side.change }}</mark>{{ side.suffix }}</div>
        </div>
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { DocumentUpload } from '@/stores/documentUploadQueue'
import type { createLibraryAPI, LibraryCandidate } from '@/api/document-library'
import { reviewRows } from '../documentWorkspace'

const props = defineProps<{api: ReturnType<typeof createLibraryAPI>; item: DocumentUpload; target: LibraryCandidate | null}>()
const { findDocumentCandidates, libraryVersionText } = props.api
const { t } = useI18n()
const w = (key: string) => t('documentLibrary.desk.' + key)
const candidate = computed(() => props.target ?? props.item.candidates[0])
const version = computed(() => candidate.value.matched_version || candidate.value.version)
const rows = shallowRef<ReturnType<typeof reviewRows>>([])
const changes = computed(() => rows.value.filter(row => row.changed))
const onlyChanges = ref(true)
const visible = computed(() => onlyChanges.value ? changes.value : rows.value)
const limit = 80
const page = ref(1)
const shown = computed(() => visible.value.slice((page.value - 1) * limit, page.value * limit))
const loading = ref(false)
const failed = ref(false)
const missingUpload = ref(false)
const truncated = ref(false)
const retry = ref(0)
watch(onlyChanges, () => { page.value = 1 })

watch([candidate, retry], async (_, __, cleanup) => {
  const controller = new AbortController()
  cleanup(() => controller.abort())
  loading.value = true
  failed.value = false
  missingUpload.value = false
  page.value = 1
  const item = props.item
  try {
    const stored = await libraryVersionText(candidate.value.document_id, version.value)
    if (controller.signal.aborted) return
    // A duplicate discovered during save may have missed the initial preview.
    if (!item.preview && item.file) {
      const result = await findDocumentCandidates(item.file, controller.signal)
      if (controller.signal.aborted) return
      item.preview = result.preview
      item.truncated = result.truncated
    }
    missingUpload.value = !item.preview?.trim()
    if (!stored.data?.trim() || !item.preview || missingUpload.value) throw new Error()
    truncated.value = !!(stored.truncated || item.truncated)
    rows.value = reviewRows(stored.data, item.preview)
    onlyChanges.value = changes.value.length > 0
  } catch {
    if (!controller.signal.aborted) failed.value = true
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}, { immediate: true })
</script>

<style scoped>
.comparison {margin-bottom:12px}
.names,.pair {display:grid;grid-template-columns:repeat(2,minmax(0,1fr));overflow-wrap:anywhere}
.names strong {padding:10px;background:var(--td-bg-color-secondarycontainer)}
.toolbar {display:flex;justify-content:space-between;align-items:center;padding:8px 0;flex-wrap:wrap}
.diff {overflow:auto;max-height:35vh;border:1px solid var(--td-component-border);border-radius:6px}
.pair + .pair {border-top:1px solid var(--td-component-border)}
.pair div {white-space:pre-wrap;padding:9px 12px;line-height:1.7}
.pair div + div {border-left:1px solid var(--td-component-border)}
.edited div {background:var(--td-error-color-1);--accent:var(--td-error-color)}
.edited div + div {background:var(--td-success-color-1);--accent:var(--td-success-color)}
.edited div:empty {background:var(--td-bg-color-secondarycontainer)}
b {color:var(--accent);margin-right:8px}
mark {background:color-mix(in srgb,var(--accent) 24%,transparent);color:inherit;font-weight:600}
</style>
