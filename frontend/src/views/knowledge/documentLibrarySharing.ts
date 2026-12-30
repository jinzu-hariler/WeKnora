import type { LibraryAccess, SharedRole } from '@/api/document-library'

export interface OrganizationLibrary {
  id: string
  name: string
  role?: SharedRole
}

// A KB grant or being a local admin does not imply a library binding.
export function organizationLibraries(access: LibraryAccess, org: string, ownName: string): OrganizationLibrary[] {
  const entries: OrganizationLibrary[] = access.sources
    .filter(source => source.paths.some(path => path.organization_id === org))
    .map(({ id, name, role }) => ({ id, name, role }))
  if (access.organizations.some(item => item.id === org && item.bound)) {
    entries.unshift({ id: 'mine', name: ownName })
  }
  return entries
}

// Only an absent preference permits automatic selection after a successful local load.
export function firstLibrary(sources: LibraryAccess['sources'], preference: string | null, empty: boolean) {
  if (preference !== null) return preference === 'mine' ? '' : preference
  return empty && sources.length === 1 ? sources[0].id : ''
}
