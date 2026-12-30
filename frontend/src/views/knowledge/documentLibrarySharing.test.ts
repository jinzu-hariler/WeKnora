import assert from 'node:assert/strict'
import test from 'node:test'
import type { LibraryAccess, SharedLibrary } from '@/api/document-library'
import { firstLibrary, organizationLibraries } from './documentLibrarySharing'

const shared: SharedLibrary = {
  id: '10', name: 'Main', role: 'editor',
  paths: [
    { organization_id: 's', organization: 'Team', role: 'viewer' },
    { organization_id: 't', organization: 'Team', role: 'editor' },
  ],
}
const access: LibraryAccess = {
  organizations: [{ id: 's', name: 'Team', bound: false }],
  sources: [shared],
  can_share: true,
}

test('an empty local library opens its only source unless the user chose a library', () => {
  assert.equal(firstLibrary([shared], null, true), '10')
  assert.equal(firstLibrary([shared], null, false), '')
  assert.equal(firstLibrary([shared], 'mine', true), '')
  assert.equal(firstLibrary([], null, true), '')
  assert.equal(firstLibrary([shared, { ...shared, id: '11' }], null, true), '')
})

test('a revoked or unknown selection is retained for access validation, never substituted', () => {
  assert.equal(firstLibrary([shared], '99', true), '99')
  assert.equal(firstLibrary([], '99', false), '99')
})

test('match by organization ID, display the effective role and include each library only once', () => {
  assert.deepEqual(organizationLibraries(access, 's', 'Personal'), [{ id: '10', name: 'Main', role: 'editor' }])
  assert.deepEqual(organizationLibraries(access, 't', 'Personal'), [{ id: '10', name: 'Main', role: 'editor' }])
  assert.deepEqual(organizationLibraries(access, 'u', 'Personal'), [])
})

test('local admin status alone never exposes a library and an explicit outgoing grant is labeled mine', () => {
  assert.deepEqual(organizationLibraries({ ...access, sources: [] }, 's', 'Personal'), [])
  const own = { ...access, organizations: [{ id: 's', name: 'Team', bound: true }] }
  assert.deepEqual(organizationLibraries(own, 's', 'Personal'), [
    { id: 'mine', name: 'Personal' }, { id: '10', name: 'Main', role: 'editor' },
  ])
})
