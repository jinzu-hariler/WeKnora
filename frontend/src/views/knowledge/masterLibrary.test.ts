import test from 'node:test'
import assert from 'node:assert/strict'
import { masterFileQuery, resolveMaster } from './masterLibrary'

const master = { id: 'main', tenant_id: 10, name: '总库', type: 'document' }
const other = { ...master, id: 'other', name: '异常文件' }
const shared = { ...master, id: 'shared', tenant_id: 20 }

test('only the active workspace master is shown', () => {
  const bases = [other, shared, { ...master, type: 'faq' }, { ...master, is_temporary: true }, master]
  assert.equal(resolveMaster(bases, '10'), master)
  assert.equal(resolveMaster(bases, null), null)
  assert.equal(resolveMaster([other, shared], 10), null)
})
test('ambiguous names and inaccessible pinned IDs fail closed', () => {
  const bases = [master, shared, { ...master, id: 'second' }]
  assert.equal(resolveMaster(bases, 10), null)
  assert.equal(resolveMaster(bases, 10, 'main'), master)
  assert.equal(resolveMaster(bases, 10, 'shared'), null)
  assert.equal(resolveMaster(bases, 10, 'missing'), null)
})
test('root includes all subfolders and uses server pagination', () => {
  const query = masterFileQuery({ path: '', keyword: '', fileType: '', tag: '', sort: 'created_desc' }, 2, 20)
  assert.equal('folder_path' in query, false)
  assert.equal(query.page, 2)
  assert.equal(query.page_size, 20)
})
test('folder, search, tag and type can be combined with sorting', () => {
  assert.deepEqual(masterFileQuery({
    path: '资料/市场', keyword: ' 方案 ', fileType: 'docx', tag: '42', sort: 'name_asc',
  }, 1, 50), {
    page: 1, page_size: 50, folder_path: '资料/市场', folder_recursive: true,
    keyword: '方案', file_type: 'docx', tag_ids: '42', sort_by: 'file_name', sort_order: 'asc',
  })
})

test('a unique directly shared master retains its source and permission', () => {
  const share = {
    share_id: 'a', source_tenant_id: 20, permission: 'viewer' as const, shared_at: '',
    org_name: 'Team', organization_id: 'org', knowledge_base: { ...shared, description: '' },
  }
  const second = { ...share, share_id: 'b', knowledge_base: { ...share.knowledge_base, id: 'second' } }
  const selected = resolveMaster([other], 10, '', [share, share])
  assert.equal(selected?.id, 'shared')
  assert.equal(selected?.my_permission, 'viewer')
  assert.equal(selected?.sharedBy, 'Team')
  assert.equal(resolveMaster([other], 10, '', [share, second]), null)
  assert.equal(resolveMaster([master], 10, '', [share]), master)
  assert.equal(resolveMaster([], 10, '', [{ ...share, share_id: '' }]), null)
  assert.equal(resolveMaster([], 10, 'second', [share, second])?.id, 'second')
})
