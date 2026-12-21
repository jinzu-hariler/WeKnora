import { get, post, postUpload } from '@/utils/request'

export interface Revision {
  knowledge_id: string
  version: number
  previous_id: string
  file_name: string
  file_size: number
  actor: string
  created_at: string
  note: string
}
export type DecisionKind = 'enroll' | 'approve' | 'rollback' | 'cancel'
export interface Decision {
  seq: number
  version: number
  action: DecisionKind | 'trash' | 'restore'
  actor: string
  created_at: string
  effective_at: string
  reason: string
}
export interface VersionHistory {
  family_id: string
  versions: Revision[]
  events: Decision[]
  current: number
  scheduled: number
  released: Record<number, boolean>
}

export interface MasterStatus {
  version: number
  state: 'current' | 'scheduled' | 'pending' | 'past'
  effective_at?: string
}

export async function masterStatuses(kb: string, ids: string[], signal: AbortSignal): Promise<Record<string, MasterStatus>> {
  return (await post('/api/v1/document-library/master/' + encodeURIComponent(kb) + '/statuses', { ids }, { signal })).data
}

export function uploadMasterDraft(kb: string, file: File, fileName: string | undefined, tags: string[] | undefined,
  onProgress: (ratio: number) => void, signal: AbortSignal) {
  const body = new FormData()
  body.append('file', file)
  body.append('folder', fileName?.slice(0, -file.name.length - 1) || '')
  if (tags?.length) body.append('tag_ids', tags.join(','))
  return postUpload('/api/v1/document-library/master/' + encodeURIComponent(kb) + '/files', body,
    event => onProgress(event.progress ?? (event.total ? event.loaded / event.total : 0)), { signal })
}

export function masterVersions(kb: string, id: string) {
  const root = '/api/v1/document-library/master/' + encodeURIComponent(kb) + '/files/' + encodeURIComponent(id)
  return {
    history: async (): Promise<VersionHistory> => (await get(root + '/history')).data,
    text: async (): Promise<string> => (await get(root + '/text', { timeout: 120000 })).data,
    upload: async (file: File, previous: Revision, note: string): Promise<VersionHistory> => {
      const body = new FormData()
      body.append('file', file)
      body.append('latest', String(previous.version))
      body.append('previous_id', previous.knowledge_id)
      body.append('note', note)
      return (await postUpload(root + '/versions', body)).data
    },
    decide: async (action: DecisionKind, version: number, expected: number, reason: string, date?: string): Promise<VersionHistory> =>
      (await post(root + '/decisions', { action, version, expected_seq: expected, reason, effective_at: date })).data,
  }
}

export interface BinEntry {
  family_id: string
  file_name: string
  versions: number
  seq: number
  deleted_at?: string
  deleted_by?: string
  purging?: boolean
  details?: { version: number; file_name: string; file_size: number; folder_path: string; created_at: string }[]
}

export function masterBin(kb: string) {
  const root = '/api/v1/document-library/master/' + encodeURIComponent(kb) + '/trash'
  return {
    list: (ids: string[]) => post<{ data: BinEntry[] | null; can_purge?: boolean }>(root + '/list', { ids }),
    purge: (entries: BinEntry[], confirmation: string) => post(root + '/purge', {
      confirmation, items: entries.map(({ family_id, seq, versions }) => ({ family_id, seq, versions })),
    }, { timeout: 180000 }),
    change: (action: 'restore' | 'trash', entries: BinEntry[]) =>
      post(root + '/change', { action, items: entries.map(({ family_id, seq, versions }) => ({ family_id, seq, versions })) }),
  }
}
