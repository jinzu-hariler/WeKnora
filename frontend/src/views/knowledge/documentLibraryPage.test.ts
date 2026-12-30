import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { reactive } from 'vue'
import type { LibraryAccess, SharedLibrary } from '../../api/document-library'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

const shared: SharedLibrary = {
  id: '10', name: '主库', role: 'editor',
  paths: [{ organization_id: 's', organization: '团队', role: 'editor' }],
}
const sources = (items: SharedLibrary[] = [shared]): LibraryAccess => ({
  sources: items, organizations: [], can_share: false,
})

function setup(t: TestContext, library?: string, saved?: string) {
  const auth = reactive({ user: { id: 'user' }, effectiveTenantId: 20, currentTenantRole: 'owner' })
  const storage = new Map<string, string>()
  const key = 'weknora.library.source.20.user'
  if (saved) storage.set(key, saved)
  const f = fixture(t, {
    getItem: name => storage.get(name) ?? null,
    setItem: (name, value) => { storage.set(name, value) },
    removeItem: name => { storage.delete(name) },
  })
  const route = { query: library === undefined ? { tab: 'a' } : { tab: 'a', library } }
  const resets: string[] = []
  const requests: Array<(access: LibraryAccess) => void> = []
  const { vm } = f.component(new URL('./DocumentLibraryPage.vue', import.meta.url), {
    'vue-router': {
      useRoute: () => route,
      useRouter: () => ({ replace: ({ query }: typeof route) => { route.query = query } }),
    },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: {} },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/stores/documentUploads': { useDocumentUploads: (id: string) => ({ reset: () => resets.push(id) }) },
    '@/api/document-library': {
      getLibraryAccess: () => new Promise(resolve => requests.push(data => resolve({ data }))),
    },
  })
  const respond = async (data = sources(), index = 0) => {
    requests.splice(index, 1)[0](data)
    await flush()
  }
  return { vm, auth, route, storage, resets, key, respond, window: f.window }
}

test('empty local library opens its sole authorized source once and respects an explicit local selection', async t => {
  const { vm, storage, key, respond } = setup(t)
  await respond()
  assert.equal(vm.current, undefined)
  vm.localLoaded(true)
  assert.equal(vm.current.id, '10')
  assert.equal(storage.get(key), '10')
  vm.select('')
  vm.localLoaded(true)
  assert.equal(vm.current, undefined)
  assert.equal(storage.get(key), 'mine')
})

test('a saved local choice survives refresh', async t => {
  const saved = setup(t, undefined, 'mine')
  await saved.respond()
  saved.vm.localLoaded(true)
  assert.equal(saved.vm.current, undefined)
})

test('a nonempty library is not redirected when later emptied', async t => {
  const initial = setup(t)
  await initial.respond()
  initial.vm.localLoaded(false)
  initial.vm.localLoaded(true)
  assert.equal(initial.vm.current, undefined)
})

test('space shortcut overrides the prior choice only after grant validation and preserves other query parameters', async t => {
  const { vm, route, storage, key, respond } = setup(t, '10', 'mine')
  assert.equal(vm.ready, false)
  assert.equal(storage.get(key), 'mine')
  await respond()
  assert.deepEqual(Object.keys(route.query), ['tab'])
  assert.equal(vm.current.id, '10')
  assert.equal(vm.current.role, 'editor')
  assert.equal(storage.get(key), '10')
})

test('the owner shortcut returns to the local library even if a shared library was selected', async t => {
  const { vm, storage, key, respond } = setup(t, 'mine', '10')
  await respond()
  vm.localLoaded(true)
  assert.equal(vm.current, undefined)
  assert.equal(storage.get(key), 'mine')
})

test('an unknown shortcut never silently opens the only available library', async t => {
  const { vm, respond } = setup(t, '99')
  await respond()
  assert.equal(vm.blocked, 'revoked')
  assert.equal(vm.current, undefined)
  vm.select('')
  assert.equal(vm.blocked, '')
  assert.equal(vm.current, undefined)
})

test('a response from the old account cannot restore access after a switch', async t => {
  const { vm, auth, respond, storage, key } = setup(t, '10')
  auth.effectiveTenantId = 30
  await respond(sources([]), 1)
  await respond()
  assert.equal(vm.ready, true)
  assert.equal(vm.current, undefined)
  assert.equal(vm.access.sources.length, 0)
  assert.equal(storage.has(key), false)
})

test('focus rechecks downgrade and revocation without transferring uploads', async t => {
  const { vm, respond, resets, window } = setup(t, undefined, '10')
  await respond()
  window.dispatchEvent(new Event('focus'))
  await respond(sources([{ ...shared, role: 'viewer' }]))
  assert.equal(vm.current.role, 'viewer')
  assert.deepEqual(resets, ['10'])
  window.dispatchEvent(new Event('focus'))
  await respond(sources([]))
  assert.equal(vm.blocked, 'revoked')
  assert.equal(vm.current, undefined)
  assert.deepEqual(resets, ['10', '10'])
})
