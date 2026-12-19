<template>
  <t-dialog :visible="true" :header="title" width="min(610px, 94vw)" :footer="false"
    :close-on-overlay-click="false" :close-on-esc-key="!saving" :close-btn="!saving" @close="close">
    <div class="editor">
      <p v-if="items.length" class="subject">
        <t-icon name="file" />{{ items.length === 1 ? name : t('knowledgeBase.selectedCount', { count: items.length }) }}
      </p>
      <t-loading v-if="loading" size="small" />
      <template v-else-if="!loadFailed">
        <template v-if="action === 'details'">
          <dl>
            <dt>{{ t('documentLibrary.currentFolder') }}</dt><dd>{{ base.name }}/{{ item.folder_path }}</dd>
            <dt>{{ t('documentLibrary.fileSize') }}</dt><dd>{{ formatFileSize(item.file_size) }}</dd>
            <dt>{{ t('knowledgeBase.sort.createdTime') }}</dt><dd>{{ new Date(item.created_at).toLocaleString() }}</dd>
            <dt>{{ t('knowledgeBase.sort.updatedTime') }}</dt><dd>{{ new Date(item.updated_at).toLocaleString() }}</dd>
            <dt>{{ t('knowledgeBase.tagLabel') }}</dt><dd>{{ item.tags?.map(tag => tag.name).join(' · ') || '—' }}</dd>
          </dl>
          <strong>{{ t('knowledgeBase.customMetadata') }}</strong>
          <dl v-if="Object.keys(item.custom_metadata || {}).length">
            <template v-for="(value, key) in item.custom_metadata" :key="key">
              <dt>{{ key }}</dt><dd>{{ value === null ? 'null' : value }}</dd>
            </template>
          </dl>
          <span v-else>{{ t('knowledgeBase.noCustomMetadata') }}</span>
        </template>

        <template v-if="action === 'upload'">
          <input ref="fileInput" type="file" multiple hidden @change="pick">
          <input ref="folderInput" type="file" multiple webkitdirectory hidden @change="pick">
          <div class="line">
            <t-button variant="outline" @click="fileInput?.click()"><t-icon name="file-add" />{{ t('documentLibrary.choose') }}</t-button>
            <t-button theme="default" variant="outline" @click="folderInput?.click()"><t-icon name="folder-add" />{{ t('upload.uploadFolder') }}</t-button>
            <span>{{ t('documentLibrary.selected', { count: files.length }) }}</span>
          </div>
          <div v-if="files.length" class="file-list">
            <div v-for="(file, index) in files" :key="index" class="line">
              <span>{{ file.webkitRelativePath || file.name }}</span>
              <small>{{ formatFileSize(file.size) }}</small>
              <t-button size="small" variant="text" theme="default" :aria-label="t('common.remove')" @click="files.splice(index, 1)">
                <t-icon name="close" />
              </t-button>
            </div>
          </div>
          <p>{{ t('documentLibrary.uploadHint') }}</p>
        </template>
        <template v-if="action === 'upload' || action === 'move'">
          <strong>{{ t('documentLibrary.destination') }}　{{ base.name }}/{{ destination }}</strong>
          <FolderPickerMenu class="picker" :options="folderOptions(tree?.folders || [])"
            :current-path="destination" @confirm="destination = $event" @create="destination = $event" />
          <p>{{ t('documentLibrary.folderHint') }}</p>
        </template>
        <template v-if="action === 'tags' || action === 'upload'">
          <strong>{{ t('knowledgeBase.tagLabel') }}</strong>
          <t-select v-model="selected" multiple filterable clearable :placeholder="t('knowledgeBase.tagPlaceholder')"
            :options="tags.map(tag => ({ label: tag.name, value: tag.id }))" />
          <p v-if="items.length > 1">{{ t('documentLibrary.keepTags') }}</p>
        </template>
        <template v-if="action === 'metadata'">
          <p>{{ t('knowledgeBase.metadataCapabilityHint') }}</p>
          <div v-for="(field, i) in fields" :key="i" class="line">
            <t-input v-model="field.key" :placeholder="t('knowledgeBase.metadataKeyPlaceholder')" />
            <t-select class="type" :value="field.type" :options="types" @change="changeType(field, $event)" />
            <t-select v-if="field.type === 'boolean'" v-model="field.value"
              :options="[{ value: 'true', label: 'true' }, { value: 'false', label: 'false' }]" />
            <t-input v-else v-model="field.value" :disabled="field.type === 'null'" :placeholder="t('knowledgeBase.metadataValuePlaceholder')" />
            <t-button variant="text" theme="default" shape="square" :aria-label="t('common.remove')" @click="fields.splice(i, 1)">
              <t-icon name="minus-circle" />
            </t-button>
          </div>
          <t-button variant="dashed" theme="default" :disabled="fields.length >= 20" @click="addField">
            + {{ t('knowledgeBase.addMetadataField') }} ({{ fields.length }}/20)
          </t-button>
        </template>
      </template>
      <t-alert v-if="error" theme="error" :message="error" />
    </div>
    <footer>
      <t-button theme="default" variant="outline" :disabled="saving" @click="close">
        {{ t(action === 'details' ? 'documentLibrary.close' : 'common.cancel') }}
      </t-button>
      <t-button v-if="action !== 'details'" :loading="saving" :disabled="!ready" @click="save">
        {{ action === 'upload' ? t('documentLibrary.upload') : t('common.save') }}
      </t-button>
    </footer>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { getKnowledgeDetails, moveKnowledgeToFolder, updateKnowledgeMetadata,
  updateKnowledgeTagBatch, type KnowledgeFolderTree } from '@/api/knowledge-base'
import { useUploadTasksStore } from '@/stores/uploadTasks'
import { formatFileSize } from '@/utils/files'
import FolderPickerMenu from './FolderPickerMenu.vue'
import type { LibraryTag, MasterBase, MasterFile } from '../masterLibrary'
import { folderOptions, mergeTags, metadataFields, metadataUnchanged, parseMetadata, planUpload,
  type MasterAction, type MetadataField, type MetadataType } from '../masterActions'

const props = defineProps<{
  action: MasterAction; base: MasterBase; path: string; tree: KnowledgeFolderTree | null
  tags: LibraryTag[]; items: MasterFile[]; editable: boolean
}>()
const emit = defineEmits<{ close: []; saved: [destination?: string]; queued: [] }>()
const { t } = useI18n()
const queue = useUploadTasksStore()
const title = computed(() => t({
  details: 'documentLibrary.details', upload: 'documentLibrary.upload',
  tags: props.items.length > 1 ? 'documentLibrary.addTags' : 'documentLibrary.editTags',
  metadata: 'documentLibrary.editMetadata', move: 'knowledgeBase.moveToFolder.action',
}[props.action]))
const item = ref(props.items[0])
const name = computed(() => item.value.file_name || item.value.title)
const destination = ref(props.items.length === 1 ? item.value.folder_path || '' : props.path)
const files = ref<File[]>([])
const fileInput = ref<HTMLInputElement>()
const folderInput = ref<HTMLInputElement>()
const selected = ref<string[]>([])
const fields = ref<MetadataField[]>([])
const types = computed(() => ['Text', 'Number', 'Boolean', 'Null'].map(type => ({
  label: t('knowledgeBase.metadataType' + type), value: type.toLowerCase(),
})))
const saving = ref(false)
const loading = ref(false)
const loadFailed = ref(false)
const error = ref('')
let active = true
onBeforeUnmount(() => { active = false })

function close() { if (!saving.value) emit('close') }
function addField() { fields.value.push({ key: '', value: '', type: 'text' }) }
function changeType(field: MetadataField, type: unknown) {
  field.type = type as MetadataType
  if (type === 'boolean') field.value = 'false'
  if (type === 'null') field.value = ''
}
function pick(event: Event) {
  const input = event.target as HTMLInputElement
  for (const file of Array.from(input.files || [])) {
    if (!files.value.some(f => (f.webkitRelativePath || f.name) === (file.webkitRelativePath || file.name)
      && f.size === file.size && f.lastModified === file.lastModified)) files.value.push(file)
  }
  input.value = ''
}
async function read(id: string): Promise<MasterFile> {
  const result = await getKnowledgeDetails(id)
  if (!active || result.data?.id !== id || result.data.knowledge_base_id !== props.base.id) {
    throw new Error(t('documentLibrary.outdated'))
  }
  return result.data
}
onMounted(async () => {
  if (props.items.length !== 1 || props.action === 'move') return
  loading.value = true
  try {
    item.value = await read(item.value.id)
    if (props.action === 'metadata') {
      fields.value = metadataFields(item.value.custom_metadata || {})
      if (!fields.value.length) addField()
    }
    if (props.action === 'tags') selected.value = (item.value.tags || []).map(tag => String(tag.id))
  } catch {
    loadFailed.value = true
    error.value = t('documentLibrary.loadFailed')
  } finally {
    loading.value = false
  }
})

const ready = computed(() => {
  if (!props.editable || loading.value || loadFailed.value) return false
  if (props.action === 'upload') return files.value.length > 0
  if (props.action === 'move') return props.items.some(row => (row.folder_path || '') !== destination.value)
  if (props.action === 'tags' && props.items.length > 1) return selected.value.length > 0
  return props.action !== 'details'
})

async function saveTags() {
  const updates: Record<string, string[]> = {}
  const before = props.items.length === 1 ? (item.value.tags || []).map(tag => String(tag.id)) : []
  const chosen = [...selected.value]
  // Read a bounded number of fresh documents per request group. A failed read
  // prevents submitting a partially built replacement map.
  for (let offset = 0; offset < props.items.length; offset += 5) {
    const group = props.items.slice(offset, offset + 5)
    const documents = await Promise.all(group.map(row => read(row.id)))
    for (const document of documents) {
      updates[document.id] = mergeTags(document, before, chosen)
    }
  }
  if (active && props.editable) await updateKnowledgeTagBatch({ updates })
}

async function save() {
  if (!active || saving.value || !ready.value) return
  saving.value = true
  error.value = ''
  try {
    const target = destination.value
    if (props.action === 'upload') {
      let uploads
      try {
        uploads = planUpload(files.value, target)
      } catch {
        throw new Error(t('documentLibrary.badPath'))
      }
      queue.enqueue({ masterDraft: true, kbId: props.base.id, kbName: props.base.name, uploads,
        tagIds: [...selected.value], targetFolder: target })
      emit('queued')
      return
    }
    if (props.action === 'move') {
      const ids = props.items.filter(row => (row.folder_path || '') !== target).map(row => row.id)
      await moveKnowledgeToFolder(props.base.id, ids, target)
    } else if (props.action === 'metadata') {
      const data = parseMetadata(fields.value, (key, args) => t(key, args))
      const latest = await read(item.value.id)
      if (!metadataUnchanged(item.value, latest)) throw new Error(t('documentLibrary.outdated'))
      if (!active || !props.editable) return
      await updateKnowledgeMetadata(latest.id, data)
    } else if (props.action === 'tags') {
      await saveTags()
    }
    if (!active) return
    MessagePlugin.success(t('common.saveSuccess'))
    emit('saved', props.action === 'move' ? target : undefined)
  } catch (e) {
    error.value = e instanceof Error ? e.message : t('common.saveFailed')
  } finally {
    saving.value = false
  }
}
</script>

<style scoped lang="less">
.editor { display: flex; flex-direction: column; gap: 12px; max-height: 64vh; overflow: auto; padding: 2px; }
p { margin: 0; font-size: 13px; color: var(--td-text-color-secondary); }
.subject, strong { color: var(--td-text-color-primary); overflow-wrap: anywhere; }
.subject { background: var(--td-bg-color-secondarycontainer); padding: 10px; border-radius: 6px; }
.subject .t-icon { margin-right: 6px; }
.picker, .file-list { padding: 6px; border: 1px solid var(--td-component-stroke); border-radius: 6px; flex: none; }
.picker :deep(.folder-picker__list) { max-height: 160px; }
.file-list { max-height: 134px; overflow: auto; }
.line, footer { display: flex; align-items: center; gap: 8px; }
.line > span { flex: 1; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.line .type { width: 98px; flex-shrink: 0; }
.line > :not(.type) { min-width: 0; }
.line .t-button { flex-shrink: 0; }
dl { display: grid; grid-template-columns: 30% 1fr; gap: 10px; margin: 0; overflow-wrap: anywhere; }
dt { color: var(--td-text-color-secondary); }
dd { margin: 0; }
footer { justify-content: flex-end; padding-top: 20px; }
</style>
