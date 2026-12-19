<template>
  <t-drawer attach="body" :visible="true" :footer="false" size="min(820px, 96vw)" @close="emit('close')">
    <template #header>
      <span class="title" :title="name">{{ name }}</span>
      <t-button variant="text" theme="default" shape="square" :aria-label="t('documentLibrary.close')" @click="emit('close')">
        <t-icon name="close" size="18px" />
      </t-button>
    </template>
    <div class="viewer">
      <div class="toolbar">
        <t-radio-group v-if="supportsOriginal" v-model="mode" variant="default-filled" size="small">
          <t-radio-button value="original">{{ t('documentLibrary.original') }}</t-radio-button>
          <t-radio-button value="text">{{ t('documentLibrary.extracted') }}</t-radio-button>
        </t-radio-group>
        <strong v-else>{{ t('documentLibrary.extracted') }}</strong>
        <span>{{ formatFileSize(file.file_size) }}</span>
        <t-button v-if="downloadable" size="small" variant="outline" theme="default" @click="emit('download')">
          <template #icon><t-icon name="download" /></template>{{ t('documentLibrary.download') }}
        </t-button>
      </div>
      <div v-if="mode === 'original'" class="original">
        <DocumentPreview :knowledge-id="file.id" :knowledge-base-id="kbId" :file-name="name"
          :file-type="file.file_type" active fill-height />
      </div>
      <section v-else class="text" :aria-busy="busy">
        <p v-for="chunk in chunks" :key="chunk.id">{{ chunk.content }}</p>
        <div class="more">
          <t-loading v-if="busy" />
          <template v-else-if="failed">
            {{ t('knowledgeBase.chunkLoadFailed') }}
            <t-button theme="primary" variant="text" @click="readPage">{{ t('common.retry') }}</t-button>
          </template>
          <span v-else-if="!chunks.length">{{ t('common.noData') }}</span>
          <t-button v-else-if="chunks.length < total" variant="outline" @click="readPage">
            {{ t('common.loadMore') }}
          </t-button>
        </div>
      </section>
    </div>
  </t-drawer>
</template>

<script setup lang="ts">
import { defineAsyncComponent, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { masterVersions } from '@/api/document-library/masterVersions'
import { getKnowledgeDetailsCon } from '@/api/knowledge-base'
import { formatFileSize } from '@/utils/files'
import { isKnownPreviewableExt, resolveFilePreviewExt } from '@/utils/filePreview'
import type { MasterFile } from '../masterLibrary'

const DocumentPreview = defineAsyncComponent(() => import('@/components/document-preview.vue'))
const props = defineProps<{ file: MasterFile; kbId: string; downloadable: boolean }>()
const emit = defineEmits<{ close: []; download: [] }>()
const { t } = useI18n()
const name = props.file.file_name || props.file.title
// Some archived Word packages cannot be rendered by docx-preview. For
// Word files use existing parsed text and keep the unmodified download.
const ext = resolveFilePreviewExt(name, props.file.file_type)
const supportsOriginal = props.file.type === 'file' && ext !== 'docx' && isKnownPreviewableExt(ext)
const mode = ref(supportsOriginal ? 'original' : 'text')
const chunks = ref<Array<{ id: string; content: string }>>([])
const total = ref(0)
const busy = ref(false)
const failed = ref(false)
let page = 1

// Legacy Word documents have no browser renderer. Read their existing indexed
// text without opening the editable chunk/metadata controls in the KB drawer.
async function readPage() {
  if (busy.value) return
  busy.value = true
  failed.value = false
  try {
    if (props.file.channel === 'master_archive') {
      const text = await masterVersions(props.kbId, props.file.id).text()
      chunks.value = [{ id: props.file.id, content: text }]
      total.value = 1
      page++
      return
    }
    const res = await getKnowledgeDetailsCon(props.file.id, page)
    if (!Array.isArray(res?.data)) throw new Error('Invalid chunk list')
    chunks.value.push(...res.data)
    total.value = res.data.length ? Number(res.total) : chunks.value.length
    page++
  } catch {
    failed.value = true
  } finally {
    busy.value = false
  }
}
watch(mode, value => {
  if (value === 'text' && page === 1) void readPage()
}, { immediate: true })
</script>

<style scoped lang="less">
.title { display: block; margin-right: auto; max-width: min(680px, 72vw); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.viewer { display: flex; flex-direction: column; height: 100%; min-height: 0; }
.toolbar { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; margin-bottom: 16px; }
.toolbar span { color: var(--td-text-color-secondary); font-size: var(--app-text-sm); }
.toolbar > .t-button { margin-left: auto; }
.original, .text { flex: 1; min-height: 0; overflow: auto; }
.text { padding: 8px 12px; color: var(--td-text-color-primary); }
.text p { white-space: pre-wrap; overflow-wrap: anywhere; line-height: 1.85; margin: 0 0 16px; }
.more { display: flex; align-items: center; justify-content: center; padding: 18px 0; color: var(--td-text-color-secondary); }
</style>
