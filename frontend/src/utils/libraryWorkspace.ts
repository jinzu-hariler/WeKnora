export interface TabWorkspace {
  effectiveTenantId: number | null
  user: { id: string } | null
}

// Other tabs can change the stored tenant while this tab still displays its
// own workspace. Sharing, the library and its KB picker must use that same
// caller. The server always validates membership and any separate library_id.
export function isLibraryWorkspaceRequest(url = '', method = 'get') {
  return /^\/api\/v1\/(?:document-library|organizations)(?:[/?]|$)/.test(url)
    || (method === 'get' && url === '/api/v1/knowledge-bases')
}

export function libraryCallerId(tab: TabWorkspace, storedUser: string | null, original?: unknown) {
  if (!tab.user?.id || !tab.effectiveTenantId || !storedUser) return null
  try {
    if (JSON.parse(storedUser)?.id !== tab.user.id) return null
  } catch {
    return null
  }
  const id = String(tab.effectiveTenantId)
  // A retried write must not follow a workspace switch during token refresh.
  return original != null && original !== id ? null : id
}
