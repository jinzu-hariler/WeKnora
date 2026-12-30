<template>
  <section v-if="queue.items.length" class="batch" :aria-label="t('uploadTasks.panelLabel')">
    <header>
      <strong>{{ t('uploadTasks.panelLabel') }}</strong>
      <span role="status">{{ t('documentLibrary.batch.saved', { count: saved, total: queue.items.length }) }}</span>
      <button v-for="tab in tabs" :key="tab.id" type="button" class="filter"
        :aria-pressed="filter === tab.id" @click="filter = tab.id; collapsed = false">
        {{ tab.label }} {{ tab.count }}
      </button>
      <div class="actions">
        <t-button v-if="retryable.length" size="small" theme="default" variant="outline"
          @click="queue.retry(retryable)">{{ t('uploadTasks.retryFailed', { count: retryable.length }) }}</t-button>
        <t-button v-if="queue.items.some(row => row.phase === 'waiting')" theme="default" size="small" variant="text"
          @click="skipWaiting">{{ t('documentLibrary.batch.skipWaiting') }}</t-button>
        <t-button size="small" variant="text" theme="default" @click="collapsed = !collapsed">
          {{ t(collapsed ? 'uploadTasks.expand' : 'uploadTasks.collapse') }}
        </t-button>
        <t-button v-if="!queue.unfinished && !queue.busy" size="small" variant="text" theme="default"
          @click="queue.closeBatch()">{{ t('uploadTasks.close') }}</t-button>
      </div>
    </header>
    <progress :value="finished" :max="queue.items.length" :aria-label="t('uploadTasks.panelLabel')" />
    <div v-if="!collapsed" class="rows">
      <div v-for="item in visible" :key="item.id" class="row" :data-phase="item.phase">
        <span class="name" :title="item.name">{{ item.name }}</span>
        <span class="status">
          <t-loading v-if="item.phase === 'checking' || item.phase === 'uploading'" size="small" />
          {{ label(item) }}
        </span>
        <div class="controls">
          <t-button v-if="item.phase === 'review'" size="small" variant="outline"
            @click="emit('review', item)">{{ t('documentLibrary.batch.review') }}</t-button>
          <t-button v-if="item.phase === 'failed' && item.file" size="small" variant="outline"
            @click="queue.retry([item])">{{ t('uploadTasks.retry') }}</t-button>
          <t-button v-if="['waiting', 'review', 'failed'].includes(item.phase)" size="small" variant="text"
            theme="default" @click="item.pendingId ? emit('skip',item) : queue.skip(item)">{{ t('documentLibrary.batch.skip') }}</t-button>
        </div>
        <small v-if="item.error || item.warning">{{ detail(item) }}</small>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useDocumentUploads } from '@/stores/documentUploads'
import type { DocumentUpload } from '@/stores/documentUploadQueue'

const emit = defineEmits<{ review: [item: DocumentUpload]; skip: [item: DocumentUpload] }>()
const { t } = useI18n()
const props = defineProps<{ source?: string }>()
const queue = useDocumentUploads(props.source)
const filter = ref<'all' | 'review' | 'failed'>('all')
const collapsed = ref(false)
const saved = computed(() => queue.items.filter(row => row.phase === 'saved' || (row.phase === 'review' && row.pendingId)).length)
const finished = computed(() => queue.items.filter(row => !row.file).length)
const retryable = computed(() => queue.failed.filter(item => item.file))
const review = computed(() => queue.items.filter(item => item.phase === 'review'))
const visible = computed(() => filter.value === 'review' ? review.value
  : filter.value === 'failed' ? queue.failed : queue.items)
const tabs = computed(() => [
  { id: 'all', label: t('uploadTasks.filterAll'), count: queue.items.length },
  { id: 'review', label: t('documentLibrary.batch.pending'), count: review.value.length },
  { id: 'failed', label: t('uploadTasks.legend.failed'), count: queue.failed.length },
] as const)

watch(() => visible.value.length, count => { if (!count) filter.value = 'all' })
watch(() => queue.items.length, () => { filter.value = 'all'; collapsed.value = false })

function skipWaiting() {
  for (const item of queue.items) if (item.phase === 'waiting') queue.skip(item)
}

function detail(item: DocumentUpload) {
  const text = item.error || item.warning || ''
  const message = text.startsWith('documentLibrary.') ? t(text) : text
  return item.relatedName ? message + ' · ' + item.relatedName : message
}

function label(item: DocumentUpload) {
  switch (item.phase) {
    case 'waiting': return t('uploadTasks.phaseWaiting')
    case 'checking': return t('documentLibrary.batch.checking')
    case 'review': return t(item.pendingId ? 'documentLibrary.batch.staged' : 'documentLibrary.batch.pending')
    case 'uploading': return item.percent >= 100 ? t('uploadTasks.phaseSaving') : item.percent + '%'
    case 'saved': return t('documentLibrary.uploadSuccess')
    case 'failed': return t('uploadTasks.legend.failed')
    case 'skipped': return t('documentLibrary.batch.skipped')
  }
}
</script>

<style scoped lang="less">
.batch { margin: 0 0 18px; border: 1px solid var(--td-border-level-1-color); border-radius: var(--app-radius-md); font-size: var(--app-text-sm); }
header, .actions, .controls, .status { display: flex; align-items: center; gap: 6px; }
header { flex-wrap: wrap; padding: 12px 16px; color: var(--td-text-color-secondary); strong { color: var(--td-text-color-primary); } }
.actions { margin-left: auto; flex-wrap: wrap; }
.filter { border: 0; border-radius: 5px; padding: 5px 9px; background: transparent; color: inherit; cursor: pointer; font: inherit; }
.filter:hover, .filter[aria-pressed=true] { background: var(--td-brand-color-light); color: var(--td-brand-color); }
progress { display: block; width: 100%; height: 4px; accent-color: var(--td-brand-color); border: 0; }
.rows { max-height: min(32vh, 330px); overflow-y: auto; }
.row { display: grid; grid-template-columns: minmax(0, 1fr) auto 140px; align-items: center; gap: 4px 12px; min-height: 30px; padding: 6px 16px; border-bottom: 1px solid var(--td-border-level-1-color); }
.name { white-space: nowrap; text-overflow: ellipsis; overflow: hidden; }
.status { color: var(--td-text-color-secondary); }
.controls { justify-content: flex-end; }
small { grid-column: 1 / -1; overflow-wrap: anywhere; }
[data-phase=saved] .status { color: var(--td-success-color); }
[data-phase=review] .status, small { color: var(--td-warning-color); }
[data-phase=failed] .status, [data-phase=failed] small { color: var(--td-error-color); }
@media (max-width: 760px) {
  .row { grid-template-columns: 1fr auto; }
  .name { grid-column: 1 / -1; }
}
</style>
