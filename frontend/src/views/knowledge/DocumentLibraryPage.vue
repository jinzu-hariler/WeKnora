<template>
  <div class="library-page">
    <div v-if="!ready || blocked" class="access-state">
      <t-loading v-if="!ready" />
      <template v-else>
        <t-icon name="lock-on" size="30px" />
        <span>{{ label(blocked) }}</span>
        <t-button v-if="blocked === 'revoked'" @click="select('')">{{ label('mine') }}</t-button>
        <t-button v-else @click="refresh">{{ t('common.retry') }}</t-button>
      </template>
    </div>
    <DocumentLibrary v-else :key="workspaceKey" :source="current" @access="refresh" @local-loaded="localLoaded">
      <template #source>
        <div class="scope">
          <div class="tabs" role="group" :aria-label="label('source')">
            <button type="button" :aria-pressed="!current" @click="select('')">
              <t-icon name="folder" />{{ t('listSpaceSidebar.workspace') }}
            </button>
            <button v-if="access.sources.length <= 1" type="button" :aria-pressed="!!current"
              :title="access.sources.length ? access.sources[0].name : label('noShared')"
              @click="access.sources.length ? select(access.sources[0].id) : MessagePlugin.info(label('noShared'))">
              <t-icon name="usergroup" />{{ label('shared') }}<span>{{ access.sources.length }}</span>
            </button>
            <label v-else class="picker" :class="{ active: current }">
              <t-icon name="usergroup" />{{ label('shared') }}<span>{{ access.sources.length }}</span>
              <t-icon name="chevron-down" />
              <select :value="selected" :aria-label="label('source')" @change="select(($event.target as HTMLSelectElement).value)">
                <option disabled value="">{{ label('shared') }}</option>
                <option v-for="item in access.sources" :key="item.id" :value="item.id">
                  {{ paths(item) }} · {{ item.name }} (#{{ item.id }})
                </option>
              </select>
            </label>
          </div>
          <div v-if="current" class="owner" :title="paths(current) + ' · ' + current.name + ' (#' + current.id + ')'">
            <t-icon name="usergroup" />
            <span class="via">{{ paths(current) }}</span>
            <t-icon name="chevron-right" />
            <span class="origin">{{ current.name }}</span>
            <t-tag theme="primary" variant="light" size="small">{{ label(current.role) }}</t-tag>
          </div>
          <span v-else class="local">{{ auth.currentTenantName }}</span>
          <t-button v-if="!current && access.can_share" class="manage" variant="text" theme="default" @click="manage">
            <template #icon><t-icon name="usergroup-add" /></template>
            {{ label('manage') }}
          </t-button>
        </div>
      </template>
    </DocumentLibrary>
    <t-dialog v-if="managing && !selected && access.can_share" :visible="true" :header="label('manage')"
      :footer="false" width="min(560px, 94vw)" :close-on-overlay-click="false" @close="close">
      <div class="share-body">
        <strong>{{ auth.currentTenantName }} · {{ label('mine') }}</strong>
        <p>{{ label('extent') }}</p>
        <div class="permissions">
          <div v-for="role in ['viewer','editor','admin']" :key="role">
            <b>{{ label(role) }}</b><span>{{ label(role+'Rights') }}</span>
          </div>
        </div>
        <p>{{ label('ownerOnly') }}</p>
        <template v-if="confirming">
          <t-alert :theme="confirming.bound ? 'warning' : 'info'"
            :message="t('documentLibrary.sharing.' + (confirming.bound ? 'revokeHint' : 'grantHint'), { name: confirming.name })" />
          <div class="decision">
            <t-button theme="default" :disabled="saving" @click="confirming = null">{{ t('common.cancel') }}</t-button>
            <t-button :theme="confirming.bound ? 'danger' : 'primary'" :loading="saving" @click="save">
              {{ label(confirming.bound ? 'revoke' : 'grant') }}
            </t-button>
          </div>
        </template>
        <div v-else-if="access.organizations.length" class="organizations">
          <div v-for="org in access.organizations" :key="org.id">
            <t-icon name="usergroup" />
            <span>{{ org.name }}</span>
            <t-tag v-if="org.bound" size="small" variant="light" theme="success">{{ label('bound') }}</t-tag>
            <t-button size="small" variant="outline" :theme="org.bound ? 'danger' : 'primary'" @click="confirming = org">
              {{ label(org.bound ? 'revoke' : 'grant') }}
            </t-button>
          </div>
        </div>
        <t-alert v-else theme="info" :message="label('empty')" />
      </div>
    </t-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { firstLibrary } from './documentLibrarySharing'
import { MessagePlugin } from 'tdesign-vue-next'
import { useAuthStore } from '@/stores/auth'
import { useDocumentUploads } from '@/stores/documentUploads'
import { bindLibrary, getLibraryAccess, type LibraryAccess, type SharedLibrary } from '@/api/document-library'
import DocumentLibrary from './DocumentLibrary.vue'

const auth = useAuthStore()
const router = useRouter()
const route = useRoute()
const { t } = useI18n()
const label = (key: string) => t('documentLibrary.sharing.' + key)
const paths = (source: SharedLibrary) => source.paths.map(p => source.paths.length > 1 ? p.organization + ' · ' + label(p.role) : p.organization).join(' / ')
const account = computed(() => auth.effectiveTenantId + '.' + auth.user?.id)
const key = computed(() => 'weknora.library.source.' + account.value)
const access = ref<LibraryAccess>({ sources: [], can_share: false, organizations: [] })
const ready = ref(false)
const blocked = ref('')
const selected = ref('')
const current = computed(() => access.value.sources.find(s => s.id === selected.value))
const workspaceKey = computed(() => [account.value, selected.value, current.value?.role, auth.currentTenantRole].join('.'))
const managing = ref(false)
const confirming = ref<LibraryAccess['organizations'][number] | null>(null)
const saving = ref(false)
let ticket = 0
let preference: string | null = null

function localLoaded(empty: boolean) {
  if (selected.value || preference !== null || managing.value) return
  // Decide once. Refreshing or deleting the last local file must never
  // redirect an upload to a different library.
  const next = firstLibrary(access.value.sources, preference, empty)
  preference = next || 'mine'
  if (next) select(next)
}

function select(id: string) {
  if (id && !access.value.sources.some(item => item.id === id)) return
  preference = id || 'mine'
  selected.value = id
  blocked.value = ''
  try {
    localStorage.setItem(key.value, id || 'mine')
  } catch { /* Private browsing */ }
}

async function refresh() {
  const request = ++ticket
  try {
    const { data } = await getLibraryAccess()
    if (request !== ticket) return
    for (const previous of access.value.sources) {
      const next = data.sources.find(s => s.id === previous.id)
      if (!next || (previous.role !== 'viewer' && next.role === 'viewer')) useDocumentUploads(previous.id).reset()
    }
    access.value = data
    if (selected.value && !current.value) {
      if (!ready.value && /^\d+$/.test(selected.value)) useDocumentUploads(selected.value).reset()
      select('')
      blocked.value = 'revoked'
    } else if (blocked.value !== 'revoked') {
      blocked.value = ''
      if (!ready.value && preference !== null) select(selected.value)
    }
  } catch {
    if (request === ticket) blocked.value = 'failed'
  } finally {
    if (request === ticket) ready.value = true
  }
}
function close() {
  if (saving.value) return
  confirming.value = null
  managing.value = false
}
async function manage() {
  await refresh()
  if (access.value.can_share && !blocked.value && !selected.value) managing.value = true
}
async function save() {
  const target = confirming.value
  if (!target || saving.value || selected.value) return
  const actor = account.value
  saving.value = true
  try {
    await bindLibrary(target.id, !target.bound)
    if (account.value !== actor) return
    MessagePlugin.success(label(target.bound ? 'revokedOk' : 'grantedOk'))
  } catch (error: any) {
    MessagePlugin.error(error?.message || label('failed'))
  } finally {
    saving.value = false
    if (account.value === actor) {
      confirming.value = null
      await refresh()
    }
  }
}
watch(account, () => {
  ready.value = managing.value = false
  confirming.value = null
  blocked.value = selected.value = ''
  access.value = { sources: [], can_share: false, organizations: [] }
  preference = null
  if (route.query.library != null) {
    // A link only selects a source. refresh() must validate it before mount.
    preference = (typeof route.query.library === 'string' && route.query.library) || 'invalid'
    const query = { ...route.query }
    delete query.library
    void router.replace({ query })
  } else {
    try { preference = localStorage.getItem(key.value) } catch { /* No saved source */ }
  }
  selected.value = firstLibrary([], preference, false)
  void refresh()
}, { immediate: true, flush: 'sync' })
onMounted(() => window.addEventListener('focus', refresh))
onBeforeUnmount(() => { ++ticket; window.removeEventListener('focus', refresh) })
</script>

<style scoped lang="less">
.library-page { height:100%; width:100%; min-width:0; color:var(--td-text-color-primary); background:var(--td-bg-color-container) }
.access-state { height:100%; display:flex; flex-direction:column; align-items:center; justify-content:center; gap:16px; color:var(--td-text-color-secondary) }
.scope, .tabs, .tabs button, .picker, .owner, .decision, .organizations>div {display:flex;align-items:center;gap:8px}
.scope {padding:4px 28px 14px;gap:16px;flex-wrap:wrap;border-bottom:1px solid var(--td-component-border);font-size:13px}
.tabs {gap:3px;padding:3px;background:var(--td-bg-color-secondarycontainer);border-radius:8px}
.tabs button, .picker {gap:6px;padding:0 12px;min-height:30px;border-radius:6px;font:inherit;border:0;cursor:pointer;background:transparent;color:var(--td-text-color-secondary)}
.tabs span {font-size:12px;font-variant-numeric:tabular-nums}
.tabs [aria-pressed=true], .picker.active {color:var(--td-brand-color);background:var(--td-bg-color-container);box-shadow:var(--td-shadow-1);font-weight:600}
.tabs button:hover, .picker:hover {color:var(--td-brand-color)}
.picker {position:relative}
.picker:focus-within, .tabs button:focus-visible {outline:2px solid var(--td-brand-color);outline-offset:1px}
.picker select {position:absolute;inset:0;width:100%;height:100%;opacity:0;cursor:pointer}
.owner, .local {color:var(--td-text-color-secondary);min-width:0;max-width:100%}
.owner .via, .owner .origin, .local {white-space:nowrap;overflow:hidden;text-overflow:ellipsis;max-width:min(32vw,310px)}
.owner .origin {color:var(--td-text-color-primary);font-weight:500}
.owner .t-tag, .owner .t-icon {flex-shrink:0}
.manage {margin-left:auto}
@media(max-width:740px){.scope {padding:0 16px 12px;gap:8px}.tabs button,.picker {padding:0 8px}.local {display:none}}
.share-body { color:var(--td-text-color-primary); font-size:14px; line-height:1.6; overflow-wrap:anywhere; max-height:65vh; overflow:auto }
.share-body p { margin:8px 0 14px; color:var(--td-text-color-secondary) }
.permissions { background:var(--td-bg-color-secondarycontainer); border-radius:8px; padding:12px }
.permissions>div { display:grid; grid-template-columns:minmax(72px,23%) 1fr; gap:10px; padding:3px 0 }
.organizations>div { border-top:1px solid var(--td-component-border); padding:12px 0 }
.organizations>div>span:first-of-type { flex:1 }
.decision { justify-content:flex-end; margin-top:16px }
</style>
