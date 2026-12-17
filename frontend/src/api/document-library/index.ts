import { get, getDown, post, postUpload, put } from '@/utils/request'

export interface LibraryDocument {
  id: string
  title: string
  current_version: number
  tags: string | string[]
  file_name: string
  file_type: string
  file_size: number
  file_hash: string
  parse_status: string
  updated_at: string
}

export interface LibraryCandidate {
  document_id: string
  title: string
  version: number
  file_name: string
  matched_terms: number
  match_percent: number
  excerpt?: string
}

export interface LibraryConflict {
  document_id: string
  title: string
  version: number
  file_name: string
  existing_clause: string
  uploaded_clause: string
  reason: string
}

export interface LibraryVersion {
  id: string
  document_id: string
  version: number
  file_name: string
  file_type: string
  file_size: number
  file_hash: string
  parse_status: string
  created_at: string
  created_by: string
}

export interface LibraryLink {
  id: string
  knowledge_base_id: string
  knowledge_base_name: string
  knowledge_id: string
  synced_version: number
  pending_version: number
  sync_status: 'pending' | 'processing' | 'synced' | 'failed' | string
  last_error?: string
}

export async function listDocumentLibrary(query = '') {
  const params = new URLSearchParams()
  if (query.trim()) params.set('query', query.trim())
  const suffix = params.toString()
  return get<{ success: boolean; data: LibraryDocument[] }>(`/api/v1/document-library${suffix ? `?${suffix}` : ''}`)
}

export async function findDocumentCandidates(file: File) {
  const form = new FormData()
  form.append('file', file)
  return postUpload('/api/v1/document-library/candidates', form)
}

export async function findPossibleConflicts(file: File) {
  const form = new FormData()
  form.append('file', file)
  return postUpload('/api/v1/document-library/conflicts', form)
}

export async function uploadLibraryDocument(file: File, options: { documentId?: string; title?: string } = {}) {
  const form = new FormData()
  form.append('file', file)
  if (options.documentId) form.append('document_id', options.documentId)
  if (options.title) form.append('title', options.title)
  return postUpload(options.documentId
    ? `/api/v1/document-library/${options.documentId}/versions`
    : '/api/v1/document-library', form)
}

export async function listDocumentVersions(documentId: string) {
  return get<{ success: boolean; data: LibraryVersion[] }>(`/api/v1/document-library/${documentId}/versions`)
}

export async function restoreDocumentVersion(documentId: string, version: number) {
  return post<{ success: boolean; data: LibraryVersion }>(`/api/v1/document-library/${documentId}/versions/${version}/restore`)
}

export async function updateDocumentTags(documentId: string, tags: string[]) {
  return put<{ success: boolean; data: { tags: string[] } }>(`/api/v1/document-library/${documentId}/tags`, { tags })
}

export async function listDocumentLinks(documentId: string) {
  return get<{ success: boolean; data: LibraryLink[] }>(`/api/v1/document-library/${documentId}/links`)
}

export async function addDocumentLink(documentId: string, knowledgeBaseId: string) {
  return post<{ success: boolean; data: LibraryLink }>(`/api/v1/document-library/${documentId}/links`, {
    knowledge_base_id: knowledgeBaseId,
  })
}

export async function downloadDocumentVersion(documentId: string, version: number) {
  return getDown(`/api/v1/document-library/${documentId}/versions/${version}/download`)
}
