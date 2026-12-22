<template>
  <div class="routing">
    <RoutingAgentPanel v-if="admin && config.threshold" :mode="config.mode" @refresh="emit('refresh')" />
    <t-button v-else size="small" variant="text" theme="default" :title="r('settings')" @click="showSettings">
      <template #icon><t-icon name="setting" /></template>{{ r(config.mode) }}
    </t-button>
    <template v-if="config.mode !== 'manual'">
      <t-button size="small" variant="outline" :disabled="busy || !processable.length" @click="open('scan', processable)">
        {{ r('classify') }} · {{ processable.length }}
      </t-button>
      <t-button v-if="failed.length" size="small" variant="outline" :disabled="busy" @click="open('retryFailed', failed)">
        {{ r('retryFailed') }} · {{ failed.length }}
      </t-button>
      <t-button v-if="suggested.length" size="small" variant="outline" :disabled="busy" @click="open('apply', suggested)">
        {{ r('accept') }} · {{ suggested.length }}
      </t-button>
    </template>
  </div>
  <t-dialog :visible="!!action" width="min(560px,94vw)" :header="r(action || 'settings')" :footer="false"
    :close-on-overlay-click="!busy" @close="close">
    <template v-if="action === 'settings'">
      <label v-for="mode in modes" :key="mode" class="mode">
        <input v-model="choice" type="radio" name="routing-mode" :value="mode" :disabled="!admin || busy">
        <span><strong>{{ r(mode) }}</strong><small>{{ r(mode+'Hint') }}</small></span>
      </label>
      <p>{{ r('scope') }}</p>
    </template>
    <template v-else>
      <p v-if="action !== 'review'">{{ r(action+'Hint') }} · {{ rows.length }}</p>
      <div class="preview">
        <section v-for="doc in rows" :key="doc.id">
          <strong>{{ doc.title }} · V{{ doc.current_version }}</strong>
          <template v-if="action !== 'scan'">
            <div>{{ scores(doc) }}</div>
            <p>{{ doc.routing?.state === 'failed' ? r(doc.routing.error || 'unknown') : doc.routing?.reason }}</p>
            <p v-if="doc.routing?.advisor_evidence">Advisor · {{ doc.routing.advisor_evidence }}</p>
            <p v-if="doc.routing?.media_evidence">{{ r('media') }} · {{ doc.routing.media_evidence }}</p>
            <div v-if="missingTargets(doc,config).length" class="target">
              {{ r('add') }} · {{ missingTargets(doc,config).map(item => label(item.name)).join(' + ') }}
            </div>
            <div v-if="doc.routing?.state === 'link_failed'">{{ r('linkFailed') }}</div>
          </template>
        </section>
      </div>
    </template>
    <div class="actions">
      <t-button variant="text" theme="default" :disabled="busy" @click="close">{{ t('common.cancel') }}</t-button>
      <template v-if="action === 'review' && rows[0]">
        <t-button v-if="!canClassify(rows[0])" variant="text" theme="default" :disabled="busy" @click="run('dismiss')">{{ r('dismiss') }}</t-button>
        <t-button v-if="canClassify(rows[0])" variant="outline" :disabled="busy" @click="run('scan')">{{ r('classify') }}</t-button>
        <t-button variant="outline" :disabled="busy" @click="choose">{{ t('documentLibrary.linkKnowledgeBases') }}</t-button>
      </template>
      <t-button v-if="action === 'settings' && admin" :disabled="choice === config.mode" :loading="busy" @click="run('settings')">{{ t('common.save') }}</t-button>
      <t-button v-if="action === 'retryFailed'" :loading="busy" @click="run('retryFailed')">{{ r('retryFailed') }}</t-button>
      <t-button v-if="action === 'scan'" :loading="busy" @click="run('scan')">{{ r('classify') }}</t-button>
      <t-button v-if="action === 'apply' || (action === 'review' && rows[0] && missingTargets(rows[0],config).length)" :loading="busy" @click="run('apply')">{{ r('accept') }}</t-button>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, ref, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { addDocumentLink, classifyDocument, updateRouting, type LibraryDocument as Doc, type RoutingSettings } from '@/api/document-library'
import RoutingAgentPanel from './RoutingAgentPanel.vue'
import { canClassify, missingTargets } from '../documentRouting'

const props = defineProps<{ config: RoutingSettings; admin: boolean; batch: Doc[] }>()
const emit = defineEmits<{ refresh: []; links: [Doc] }>()
const { t } = useI18n()
const r = (key:string) => t('documentLibrary.routing.' + key)
const label = (name:string) => name === 'media' ? r('media') : name
const modes = ['manual','recommend','auto'] as const
const choice = ref<RoutingSettings['mode']>('recommend')
const action = ref('')
const busy = ref(false)
const rows = ref<Doc[]>([])
const processable = computed(() => props.batch.filter(canClassify))
const failed = computed(() => processable.value.filter(doc => doc.routing?.state === 'failed'))
const suggested = computed(() => props.batch.filter(doc => missingTargets(doc,props.config).length))
let mounted = true
onBeforeUnmount(() => { mounted = false })

function scores(d: Doc) {
  if (!d.routing || d.routing.state === 'failed') return ''
  return 'Advisor ' + d.routing.advisor + '% · ' + r('media') + ' ' + d.routing.media + '%'
}
function open(kind: string, docs: Doc[]) {
  if (busy.value) return
  rows.value = [...docs]
  action.value = kind
}
defineExpose({ review: (d: Doc) => open('review',[d]) })
function close() {
  if (!busy.value) action.value = ''
}
function showSettings() {
  choice.value = props.config.mode
  open('settings',[])
}
function choose() {
  emit('links',rows.value[0])
  close()
}
async function run(kind: 'scan'|'retryFailed'|'apply'|'dismiss'|'settings') {
  if (busy.value) return
  busy.value = true
  let failures = 0
  const config = props.config
  try {
    if (kind === 'settings') await updateRouting({...config,mode:choice.value})
    for (const doc of rows.value) {
      if (!mounted) return
      try {
        if (kind === 'apply') {
          for (const target of missingTargets(doc,config)) {
            if (!mounted) return
            await addDocumentLink(doc.id,target.id,doc.current_version,doc.routing?.job)
          }
        } else {
          await classifyDocument(doc,kind === 'dismiss' ? doc.routing?.job : undefined, false, kind === 'retryFailed')
        }
      } catch { failures++ }
    }
    if (mounted) {
      if (failures) MessagePlugin.warning(r('partial')+' · '+failures)
      else MessagePlugin.success(r(kind === 'scan' || kind === 'retryFailed' ? 'started' : 'done'))
      action.value = ''
    }
  } catch (error: any) {
    MessagePlugin.error(error?.message || r('partial'))
  } finally {
    busy.value = false
    if (mounted) emit('refresh')
  }
}
</script>

<style scoped>
.routing,.actions,.mode { display:flex; gap:8px; align-items:center; flex-wrap:wrap }
.actions { justify-content:flex-end; margin-top:20px }
.mode { flex-wrap:nowrap; align-items:flex-start; padding:12px; cursor:pointer; border-radius:8px }
.mode:has(input:checked) { background:var(--td-brand-color-light) }
.mode input { margin-top:5px; accent-color:var(--td-brand-color) }
.mode small,p { display:block; font-size:13px; line-height:1.6; margin:4px 0; color:var(--td-text-color-secondary) }
.preview { max-height:48vh; overflow:auto; overflow-wrap:anywhere }
.preview section { border-bottom:1px solid var(--td-component-stroke); padding:10px 0 }
.target { color:var(--td-brand-color-active) }
</style>
