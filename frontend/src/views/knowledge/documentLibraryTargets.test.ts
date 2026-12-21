import assert from 'node:assert/strict'
import test from 'node:test'
import { documentLinkOptions } from './documentLibraryTargets'

const targets = { '10': ['a', 'b'] }
const advisor = { id: 'a', tenant_id: 10, type: 'document', name: 'Advisor' }
const media = { ...advisor, id: 'b', name: 'Media' }
const legacy = { ...advisor, id: 'old' }

test('only configured document libraries can be selected, regardless of name', () => {
  const bases = [legacy, { ...advisor, name: 'Renamed' }, media]
  assert.deepEqual(documentLinkOptions('10', bases, [], targets), [
    { label: 'Renamed', value: 'a' }, { label: 'Media', value: 'b' },
  ])
  assert.deepEqual(documentLinkOptions(10, bases, ['a'], targets), [{ label: 'Media', value: 'b' }])
  assert.deepEqual(documentLinkOptions(10, bases, ['a', 'b'], targets), [])
})

test('missing targets do not expose other libraries and no options cross workspaces', () => {
  const invalid = [legacy, { ...advisor, tenant_id: 11 }, { ...media, is_temporary: true }]
  assert.deepEqual(documentLinkOptions(10, invalid, [], targets), [])
  assert.deepEqual(documentLinkOptions(10, [advisor], [], { '10': [] }), [])
  assert.deepEqual(documentLinkOptions(null, [advisor], [], targets), [])
})

test('other workspaces retain their own eligible knowledge bases', () => {
  const own = { ...legacy, tenant_id: 11 }
  assert.deepEqual(documentLinkOptions(11, [advisor, own, { ...media, tenant_id: 11, type: 'faq' }], [], targets),
    [{ label: 'Advisor', value: 'old' }])
})
