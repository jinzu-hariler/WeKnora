import assert from 'node:assert/strict'
import test from 'node:test'
import { isLibraryWorkspaceRequest, libraryCallerId } from './libraryWorkspace'

const tab = { user: { id: 'member' }, effectiveTenantId: 20 }
const identity = JSON.stringify({ id: 'member', tenant_id: 10 })

test('library, grants, organization and the document KB picker use the caller shown in this tab', () => {
  for (const url of [
    '/api/v1/document-library',
    '/api/v1/document-library?library_id=10',
    '/api/v1/document-library/shares',
    '/api/v1/document-library/42/versions/2/approve?library_id=10',
    '/api/v1/organizations',
    '/api/v1/organizations/team/members',
    '/api/v1/knowledge-bases',
  ]) assert.equal(isLibraryWorkspaceRequest(url), true, url)
  assert.equal(libraryCallerId(tab, identity), '20')
  assert.equal(libraryCallerId({ ...tab, effectiveTenantId: 10 }, identity), '10')
})

test('another login, logout or an invalid identity cannot send an old tab’s request', () => {
  for (const value of [null, '', 'invalid', '{}', '{"id":"other"}']) {
    assert.equal(libraryCallerId(tab, value), null)
  }
  assert.equal(libraryCallerId({ ...tab, effectiveTenantId: null }, identity), null)
  assert.equal(libraryCallerId({ ...tab, user: null }, identity), null)
})

test('a retry is only valid in its original workspace', () => {
  assert.equal(libraryCallerId(tab, identity, '20'), '20')
  assert.equal(libraryCallerId(tab, identity, '10'), null)
})

test('other endpoints and KB writes keep their previous tenant selection', () => {
  for (const url of ['/api/v1/auth/me', '/api/v1/document-library-other', '/api/v1/knowledge-bases/10', '/api/v1/embed/organizations']) {
    assert.equal(isLibraryWorkspaceRequest(url), false, url)
  }
  assert.equal(isLibraryWorkspaceRequest('/api/v1/knowledge-bases', 'post'), false)
})
