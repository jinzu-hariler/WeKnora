<template>
  <t-dialog :visible="true" :header="label('remove')" width="min(580px, 94vw)"
    :footer="false" :close-on-overlay-click="false" :close-on-esc-key="!saving" :close-btn="!saving" @close="close">
    <div class="bin">
      <t-loading v-if="loading" size="small" />
      <t-alert v-else-if="error" theme="error" :message="error" />
      <template v-else-if="entries.length">
        <p>{{ label('warning') }}</p>
        <div class="list">
          <label v-for="row in entries" :key="row.family_id" class="entry">
            <t-icon name="file" size="18px" />
            <span>{{ row.file_name }}
              <small v-if="row.deleted_at">{{ new Date(row.deleted_at).toLocaleString() }}</small>
            </span>
            <small>{{ t('documentLibrary.bin.versions', { n: row.versions }) }}</small>
          </label>
        </div>
        <strong>{{ t('documentLibrary.bin.summary', { count: entries.length, n: versionCount }) }}</strong>
      </template>
      <p v-else class="empty">{{ label('empty') }}</p>
      <footer>
        <t-button variant="outline" theme="default" :disabled="saving" @click="close">
          {{ t('common.cancel') }}
        </t-button>
        <t-button v-if="error" @click="load">{{ t('common.retry') }}</t-button>
        <t-button v-else-if="entries.length" theme="danger" :loading="saving"
          :disabled="!entries.length || entries.length > 200 || loading" @click="submit">
          {{ label('confirm') }}
        </t-button>
      </footer>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { masterBin, type BinEntry } from '@/api/document-library/masterVersions'

const props = defineProps<{ kb: string; ids: string[] }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const { t } = useI18n()
const label = (key: string) => t('documentLibrary.bin.' + key)
const api = masterBin(props.kb)
const entries = ref<BinEntry[]>([])

const versionCount = computed(() => entries.value.reduce((sum, row) => sum + row.versions, 0))
const loading = ref(true)
const saving = ref(false)
const error = ref('')
let active = true
onBeforeUnmount(() => { active = false })
function close() { if (!saving.value) emit('close') }
function describeError(cause: unknown) {
  const { status, message } = (cause ?? {}) as { status?: number; message?: unknown }
  if (status === 404) return label('unavailable')
  if (status === 403) return label('forbidden')
  if ((status === 409 || status === 400) && typeof message === 'string' && message.trim()) return message
  return label('failed')
}
async function load() {
  loading.value = true
  error.value = ''
  entries.value = []
  try {
    entries.value = (await api.list(props.ids)).data || []
    if (!entries.value.length) error.value = label('failed')
  } catch (cause) {
    error.value = describeError(cause)
  } finally {
    loading.value = false
  }
}
async function submit() {
  if (!active || loading.value || saving.value || !entries.value.length || entries.value.length > 200) return
  saving.value = true
  try {
    await api.change('trash', entries.value)
    if (!active) return
    MessagePlugin.success(label('removed'))
    emit('saved')
  } catch (cause) {
    error.value = describeError(cause)
  } finally {
    saving.value = false
  }
}
onMounted(load)
</script>

<style scoped>
.bin { display: grid; gap: 16px; color: var(--td-text-color-primary); }
p, small { color: var(--td-text-color-secondary); margin: 0; }
.list { max-height: 46vh; overflow: auto; border: 1px solid var(--td-component-border); border-radius: 8px; }
.entry { display: flex; align-items: center; gap: 10px; padding: 12px; }
.entry + .entry { border-top: 1px solid var(--td-component-stroke); }
.entry span { flex: 1; overflow-wrap: anywhere; }
small { display: block; font-size: 12px; }
input { accent-color: var(--td-brand-color); }
.empty { padding: 32px; text-align: center; }
footer { display: flex; justify-content: flex-end; gap: 10px; }
</style>
