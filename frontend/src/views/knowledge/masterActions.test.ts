import test from 'node:test'
import assert from 'node:assert/strict'
import { canManageFiles, folderOptions, mergeTags, metadataFields, metadataUnchanged, parseMetadata, planUpload } from './masterActions'
import type { MasterFile } from './masterLibrary'
import type { KnowledgeFolderNode } from '@/api/knowledge-base'

const base = { id: 'kb', name: '总库', type: 'document', tenant_id: 1, creator_id: 'a' }
const doc = { id: 'f', tags: [{ id: 'a', name: '业务' }, { id: 'auto', name: '已处理' }] } as MasterFile
const translate = (key: string) => key

test('shared grants take precedence, even for local admins', () => {
  assert.equal(canManageFiles({ ...base, my_permission: 'viewer' }, 'a', true, true), false)
  assert.equal(canManageFiles({ ...base, my_permission: 'editor' }, 'b', true, false), true)
  assert.equal(canManageFiles({ ...base, my_permission: 'admin' }, 'b', false, false), false)
  assert.equal(canManageFiles({ ...base, sharedBy: 'org' }, 'a', true, true), false)
  assert.equal(canManageFiles(base, 'a', true, false), true)
  assert.equal(canManageFiles(base, 'b', true, false), false)
  assert.equal(canManageFiles(null, 'a', true, true), false)
})
test('mixed upload keeps folder paths and sends root files without an override', () => {
  const files = [{ name: 'a.pdf' }, { name: 'b.docx', webkitRelativePath: '目录/子目录/b.docx' }] as File[]
  assert.deepEqual(planUpload(files, '市场').map(x => x.fileName), ['市场/a.pdf', '市场/目录/子目录/b.docx'])
  assert.equal(planUpload(files, '')[0].fileName, undefined)
  assert.throws(() => planUpload(files, '../bad'))
  assert.throws(() => planUpload(files, Array(18).fill('a').join('/')))
})
test('directory picker keeps fully qualified names', () => {
  const nodes = [{ name: 'A', path: 'A', children: [{ name: 'B', path: 'A/B' }] }] as KnowledgeFolderNode[]
  assert.equal(folderOptions(nodes)[1].path, 'A/B')
  assert.equal(folderOptions(nodes)[1].depth, 1)
})
test('editing individual tags preserves concurrently added automation tags', () => {
  assert.deepEqual(mergeTags(doc, ['a'], ['b']), ['auto', 'b'])
  assert.deepEqual(mergeTags(doc, ['a', 'auto'], []), [])
  assert.deepEqual(mergeTags(doc, ['a', 'missing'], ['a', 'missing']), ['a', 'auto'])
})
test('batch tagging adds to each existing set, does not duplicate or remove', () => {
  assert.deepEqual(mergeTags(doc, [], ['a', 'b']), ['a', 'auto', 'b'])
  assert.deepEqual(mergeTags({ ...doc, tags: [] }, [], ['a', 'b']), ['a', 'b'])
})
test('metadata preserves scalar types and refuses invalid numbers or duplicate keys', () => {
  const data = { department: '运营', count: 0, released: false, empty: null, version: '01' }
  const fields = metadataFields(data)
  assert.deepEqual({ ...parseMetadata(fields, translate) }, data)
  assert.throws(() => parseMetadata([...fields, fields[0]], translate), /Duplicate/)
  assert.throws(() => parseMetadata([{ key: ' ', type: 'text', value: 'abc' }], translate), /KeyRequired/)
  assert.throws(() => parseMetadata([{ key: 'n', type: 'number', value: 'NaN' }], translate), /NumberRequired/)
  assert.throws(() => metadataFields({ nested: { key: 'data' } }))
})
test('metadata conflict check ignores key order, catches changed types and removed keys', () => {
  const before = { ...doc, custom_metadata: { a: 1, b: true } }
  assert.ok(metadataUnchanged(before, { ...doc, custom_metadata: { b: true, a: 1 } }))
  assert.ok(!metadataUnchanged(before, { ...doc, custom_metadata: { a: '1', b: true } }))
  assert.ok(!metadataUnchanged(before, doc))
})
