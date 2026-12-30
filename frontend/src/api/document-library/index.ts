import * as request from '@/utils/request'
import { get, post, put } from '@/utils/request'

export interface RoutingSettings {
  model_id?: string
  threshold?: number
  prompt?: string
  advisor_rule?: string
  media_rule?: string
  mode: 'manual' | 'recommend' | 'auto'
  advisor_id: string
  media_id: string
}
export interface LibraryDocument {
  source?: { name: string; type: string; path: string; url?: string; synced_at: string; removed?: boolean; version: number }
  link_ids?: string[]
  routing?: {
    queued?: boolean
    job: string
    state: 'running' | 'ready' | 'link_failed' | 'failed' | 'dismissed' | 'cancelled'
    error?: string
    advisor_id?: string
    media_id?: string
    advisor_evidence?: string
    media_evidence?: string
    advisor: number
    media: number
    reason?: string
  }
  effective_version?: number
  id: string
  title: string
  current_version: number
  review_note?: string
  business_metadata?: string
  revision?: number
  folder_path?: string
  recycled_at?: string
  deleted_by?: string
  purging?: boolean
  link_count?: number
  link_names?: string[]
  failed_count?: number
  needs_sync_retry?: boolean
  synced_count?: number
  tags: string | string[]
  file_name: string
  file_type: string
  file_size: number
  file_hash: string
  parse_status: string
  updated_at: string
}

export interface LibraryCandidate {
  kind?: 'file' | 'content' | 'version'
  matched_version?: number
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
  review_note?: string
  effective_at?: string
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

export interface PendingComparison {
  status?: 'matched' | 'unmatched' | 'parse_failed'
  data: LibraryCandidate[]
  content_hash?: string
}

export interface PendingOriginal {
  comparison?: PendingComparison
  id: string
  file_hash: string
  file_name: string
  folder_path: string
  file_size: number
}

const pendingPath = '/api/v1/document-library/pending'

export function updateBusinessMetadata(doc: LibraryDocument, fields: Record<string, string>) {
  return put(`/api/v1/document-library/${doc.id}/business-metadata`, { revision: doc.revision, fields })
}

export async function updateDocumentTags(documentId: string, tags: string[]) {
  return put<{ success: boolean; data: { tags: string[] } }>(`/api/v1/document-library/${documentId}/tags`, { tags })
}

type RouteChoice = { id: string; name: string }
export interface RoutingAgent {
  progress?: { queued: number; running: number; ready: number; failed: number }
  config: RoutingSettings
  models: RouteChoice[]
  fallback: string
  bases: RouteChoice[]
  runs: Array<{
    id: string; title: string; version: number; model: string; started: number
    kind: string; outcome: NonNullable<LibraryDocument['routing']>
  }>
  more: boolean
}

export function getRoutingAgent(offset = 0) {
  return get<{ data: RoutingAgent }>('/api/v1/document-library/routing?offset=' + offset)
}

export function updateRouting(config: RoutingSettings) {
  return put('/api/v1/document-library/routing', config)
}

export function classifyDocument(doc: LibraryDocument, dismiss?: string, test = false, retry = false) {
  return post<{ data?: { skipped?: boolean } }>(`/api/v1/document-library/${doc.id}/classify`, {version: doc.current_version, dismiss, test, retry})
}

export type LibraryAction = 'move' | 'trash' | 'restore' | 'purge'

export type SharedRole = 'viewer' | 'editor' | 'admin'
export interface SharedLibrary {
  id: string
  name: string
  role: SharedRole
  paths: Array<{ organization_id: string; organization: string; role: SharedRole }>
}
interface SharedTarget { id: string; name: string; writable: boolean }
export interface LibraryAccess {
  sources: SharedLibrary[]
  can_share: boolean
  organizations: Array<{ id: string; name: string; bound: boolean }>
}

export function getLibraryAccess() {
  return get<{ data: LibraryAccess }>('/api/v1/document-library/shares')
}

export function bindLibrary(organization_id: string, enabled: boolean) {
  return put('/api/v1/document-library/shares', { organization_id, enabled, confirmation: 'WHOLE_LIBRARY' })
}

// Capture the destination once. Later steps in a multi-file upload, download
// or approval must never read a different target from a global selection.
export function createLibraryAPI(source = '', onForbidden?: () => void) {
  const scope = (url: string) => source
    ? url + (url.includes('?') ? '&' : '?') + 'library_id=' + encodeURIComponent(source)
    : url
  function checked<T>(result: Promise<T>) {
    return result.catch(error => {
      if (source && error?.status === 403) onForbidden?.()
      throw error
    })
  }
  const get = <T = any>(url: string) => checked(request.get<T>(scope(url)))
  const getDown = (url: string) => checked(request.getDown(scope(url)))
  const post = <T = any>(url: string, data = {}, config?: unknown) => checked(request.post<T>(scope(url), data, config))
  const postUpload: typeof request.postUpload = (url, data, progress, config) =>
    checked(request.postUpload(scope(url), data, progress, config))

  async function listDocumentLibrary(query = '', trash = false, offset = 0) {
    const params = new URLSearchParams()
    if (trash) params.set('view', 'trash')
    if (offset) params.set('offset', String(offset))
    if (query.trim()) params.set('query', query.trim())
    const suffix = params.toString()
    return get<{ success: boolean; data: LibraryDocument[]; routing?: RoutingSettings; workspace?: boolean; direct_activation?: boolean; can_purge?: boolean; can_manage?: boolean; can_approve?: boolean; shared_targets?: Record<string, SharedTarget>; has_more?: boolean }>(`/api/v1/document-library${suffix ? `?${suffix}` : ''}`)
  }

  function listPendingOriginals() {
    return get<{ data: PendingOriginal[] }>(pendingPath)
  }

  async function stageOriginal(file: File, signal: AbortSignal): Promise<PendingOriginal> {
    const form = new FormData()
    form.append('file', file)
    if (file.webkitRelativePath) form.append('folder', file.webkitRelativePath.split('/').slice(0, -1).join('/'))
    return (await postUpload(pendingPath, form, undefined, { signal })).data
  }

  function downloadPendingOriginal(id: string) {
    return getDown(pendingPath + '/' + id + '/download')
  }

  function checkOriginal(id: string, refresh = false) {
    return post<PendingComparison & {preview?: string; truncated?: boolean}>(
      pendingPath + '/' + id + '/check' + (refresh ? '?refresh=true' : ''), {}, { timeout: 180000 })
  }

  function confirmOriginal(id: string, hash?: string, target?: LibraryCandidate) {
    const form = new FormData()
    form.append('action', target ? 'version' : 'new')
    if (target) {
      form.append('document_id', target.document_id)
      form.append('base_version', String(target.version))
    }
    if (hash) form.append('confirm_content', hash)
    return postUpload(pendingPath + '/' + id + '/confirm', form, undefined, { timeout: 180000 })
  }

  function skipOriginal(id: string) {
    return post(pendingPath + '/' + id + '/skip')
  }

  async function findDocumentCandidates(file: File, signal?: AbortSignal) {
    const form = new FormData()
    form.append('file', file)
    form.append('include_preview', 'true')
    return postUpload('/api/v1/document-library/candidates', form, undefined, { signal })
  }

  async function findPossibleConflicts(file: File) {
    const form = new FormData()
    form.append('file', file)
    return postUpload('/api/v1/document-library/conflicts', form)
  }

  async function uploadLibraryDocument(file: File, options: {
    documentId?: string
    baseVersion?: number
    confirmContent?: string
    title?: string
    signal?: AbortSignal
    onProgress?: (ratio: number) => void
  } = {}) {
    const form = new FormData()
    form.append('file', file)
    if (!options.documentId && file.webkitRelativePath) form.append('folder', file.webkitRelativePath.split('/').slice(0, -1).join('/'))
    if (options.documentId) form.append('document_id', options.documentId)
    if (options.baseVersion) form.append('base_version', String(options.baseVersion))
    if (options.confirmContent) form.append('confirm_content', options.confirmContent)
    if (options.title) form.append('title', options.title)
    return postUpload(options.documentId
      ? `/api/v1/document-library/${options.documentId}/versions`
      : '/api/v1/document-library', form, event => {
        options.onProgress?.(event.progress ?? (event.total ? event.loaded / event.total : 0))
      }, { signal: options.signal })
  }

  async function listDocumentVersions(documentId: string) {
    return get<{ success: boolean; data: LibraryVersion[]; effective_version?: number; current_version?: number }>(`/api/v1/document-library/${documentId}/versions`)
  }

  function retryLibrarySync(id: string, version: number) {
    return post<{ data: { sync_failed: boolean } }>(
      `/api/v1/document-library/${id}/versions/${version}/retry-sync`, {}, { timeout: 180000 })
  }

  async function restoreDocumentVersion(documentId: string, version: number, baseVersion?: number, approve = false) {
    return post<{ success: boolean; data: LibraryVersion; sync_failed?: boolean }>(`/api/v1/document-library/${documentId}/versions/${version}/${approve ? 'approve' : 'restore'}${baseVersion ? `?base_version=${baseVersion}` : ''}`)
  }

  async function listDocumentLinks(documentId: string) {
    return get<{ success: boolean; data: LibraryLink[] }>(`/api/v1/document-library/${documentId}/links`)
  }

  function reparseDocument(id: string, version: number) {
    return post(`/api/v1/document-library/${id}/versions/${version}/reparse`, {}, { timeout: 300000 })
  }

  async function addDocumentLink(documentId: string, knowledgeBaseId: string, expectedVersion?: number, recommendation?: string) {
    return post<{ success: boolean; data: LibraryLink }>(`/api/v1/document-library/${documentId}/links`, {
      knowledge_base_id: knowledgeBaseId, expected_version: expectedVersion, recommendation,
    })
  }

  async function downloadDocumentVersion(documentId: string, version: number) {
    return getDown(`/api/v1/document-library/${documentId}/versions/${version}/download`)
  }

  function manageLibrary(action: LibraryAction, docs: LibraryDocument[], folder: string, confirmation: string) {
    const items = docs.map(({ id, revision, current_version }) => ({ id, revision, version: current_version }))
    return post('/api/v1/document-library/manage', { action, items, folder, confirmation }, { timeout: 180000 })
  }

  function libraryVersionText(documentId: string, version: number) {
    return get<{ data: string; truncated: boolean }>(`/api/v1/document-library/${documentId}/versions/${version}/text`)
  }

  return {
    listDocumentLibrary, listPendingOriginals, stageOriginal, downloadPendingOriginal,
    checkOriginal, confirmOriginal, skipOriginal, findDocumentCandidates,
    findPossibleConflicts, uploadLibraryDocument, listDocumentVersions, retryLibrarySync,
    restoreDocumentVersion, listDocumentLinks, reparseDocument, addDocumentLink,
    downloadDocumentVersion, manageLibrary, libraryVersionText,
  }
}

export const {
  listDocumentLibrary, listPendingOriginals, stageOriginal, downloadPendingOriginal,
  checkOriginal, confirmOriginal, skipOriginal, findDocumentCandidates,
  findPossibleConflicts, uploadLibraryDocument, listDocumentVersions, retryLibrarySync,
  restoreDocumentVersion, listDocumentLinks, reparseDocument, addDocumentLink,
  downloadDocumentVersion, manageLibrary, libraryVersionText,
} = createLibraryAPI()
