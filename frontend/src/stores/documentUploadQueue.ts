import { computed, ref } from 'vue'
import type { LibraryCandidate, LibraryConflict } from '../api/document-library'

type Phase = 'waiting' | 'checking' | 'review' | 'uploading' | 'saved' | 'failed' | 'skipped'

export interface DocumentUpload {
  id: number
  name: string
  file?: File
  phase: Phase
  percent: number
  candidates: LibraryCandidate[]
  revisionTarget?: LibraryCandidate
  fileHash?: string
  contentHash?: string
  preview?: string
  truncated?: boolean
  relatedName?: string
  decision?: { versionOf?: LibraryCandidate }
  error?: string
  warning?: string
}

interface UploadApi {
  check(file: File, signal: AbortSignal): Promise<{
    data: LibraryCandidate[]
    possible_conflicts?: LibraryConflict[]
    preview?: string
    truncated?: boolean
    file_hash?: string
    content_hash?: string
  }>
  latest(documentId: string): Promise<number>
  save(file: File, options: {
    documentId?: string
    baseVersion?: number
    confirmContent?: string
    signal: AbortSignal
    onProgress: (ratio: number) => void
  }): Promise<{ data: { version?: { parse_status: string }; sync_failed?: boolean; duplicate?: LibraryCandidate; content_hash?: string } }>
}

export function createDocumentUploadQueue(api: UploadApi) {
  const items = ref<DocumentUpload[]>([])
  const busy = ref(false)
  const saved = ref(0)
  let nextId = 0
  let session = new AbortController()
  const pending = computed(() => items.value.filter(item => item.phase === 'review'))
  const failed = computed(() => items.value.filter(item => item.phase === 'failed'))
  const unfinished = computed(() => items.value.some(item => item.file))

  function finish(item: DocumentUpload, phase: 'saved' | 'skipped') {
    item.phase = phase
    item.file = undefined
    item.preview = undefined
    item.decision = undefined
    item.error = undefined
    item.candidates = []
  }

  function duplicateFile(item: DocumentUpload, name: string) {
    item.warning = 'documentLibrary.activation.duplicate'
    item.relatedName = name
    finish(item, 'skipped')
  }

  async function process(item: DocumentUpload, signal: AbortSignal) {
    const file = item.file!
    item.phase = 'checking'
    try {
      // Recheck a chosen target if another upload may have advanced it during review.
      let target = item.decision?.versionOf
      if (target && (!target.document_id || !Number.isInteger(target.version) || target.version < 1)) {
        throw new Error('documentLibrary.outdated')
      }
      if (target && await api.latest(target.document_id) !== target.version) {
        item.decision = item.revisionTarget = target = undefined
        item.warning = 'documentLibrary.outdated'
      }
      if (signal.aborted) return
      if (!item.decision) {
        const result = await api.check(file, signal)
        if (signal.aborted) return
        if (!Array.isArray(result.data)) throw new Error()
        item.fileHash = result.file_hash
        item.contentHash = result.content_hash
        item.preview = result.preview
        item.truncated = result.truncated
        const earlier = items.value.filter(other => other.id !== item.id &&
          (other.phase === 'review' || other.phase === 'saved' || (other.phase === 'waiting' && other.decision)))
        const exact = result.data.find(row => row.kind === 'file')
        const twin = item.fileHash && earlier.find(row => row.fileHash === item.fileHash)
        if (exact) return duplicateFile(item, exact.file_name)
        if (twin) return duplicateFile(item, twin.name)
        const sameText = item.contentHash && earlier.find(row => row.contentHash === item.contentHash)
        // Only new typed candidates can stop the queue. Legacy term hits and
        // possible_conflicts are retrieval hints, never evidence of identity.
        item.candidates = result.data.filter(row => row.kind === 'content' ||
          (row.kind === 'version' && row.match_percent >= 80))
        if (sameText || item.candidates.some(row => row.kind === 'content')) {
          item.warning = 'documentLibrary.activation.sameText'
          item.relatedName = sameText ? sameText.name : item.candidates[0]?.file_name
        }
        if (item.revisionTarget) {
          const desired = item.revisionTarget
          item.candidates = [desired, ...item.candidates.filter(row => row.document_id !== desired.document_id)]
          if (!item.warning) {
            if (await api.latest(desired.document_id) !== desired.version) {
              if (signal.aborted) return
              throw new Error('documentLibrary.outdated')
            }
            target = desired
          }
        }
        if (signal.aborted) return
        if ((!target && item.candidates.length) || item.warning) {
          item.phase = 'review'
          return
        }
        const possible = result.data.find(row => row.kind === 'version' && row.match_percent >= 75)
        if (possible) {
          item.warning = 'documentLibrary.activation.similar'
          item.relatedName = possible.file_name
        }
      }
      item.phase = 'uploading'
      const result = await api.save(file, {
        documentId: target?.document_id,
        baseVersion: target?.version,
        confirmContent: item.decision ? item.contentHash : undefined,
        signal,
        onProgress: ratio => {
          if (!signal.aborted && item.phase === 'uploading') {
            item.percent = Math.max(0, Math.min(100, Math.round(ratio * 100)))
          }
        },
      })
      if (signal.aborted) return
      const duplicate = result.data?.duplicate
      if (duplicate) {
        if (duplicate.kind === 'file') return duplicateFile(item, duplicate.file_name)
        item.decision = undefined
        item.contentHash = result.data.content_hash
        item.candidates = [duplicate]
        item.warning = 'documentLibrary.activation.sameText'
        item.relatedName = duplicate.file_name
        item.phase = 'review'
        return
      }
      if (!result.data?.version) throw new Error()
      if (result.data.version.parse_status === 'parse_failed') item.warning = 'documentLibrary.parseFailed'
      if (result.data.sync_failed) item.warning = 'documentLibrary.syncFailed'
      finish(item, 'saved')
      saved.value++
    } catch (error) {
      if (signal.aborted) return
      const message = (error as { message?: string })?.message
      item.error = message || (item.phase === 'checking' ? 'documentLibrary.candidateFailed' : 'documentLibrary.uploadFailed')
      item.phase = 'failed'
    }
  }

  // A later file should see any originals just saved in the same batch.
  // Files awaiting a human decision never hold the worker.
  async function run() {
    if (busy.value) return
    const { signal } = session
    busy.value = true
    try {
      while (!signal.aborted) {
        const item = items.value.find(row => row.phase === 'waiting')
        if (!item) break
        await process(item, signal)
      }
    } finally {
      if (!signal.aborted) busy.value = false
    }
  }

  function enqueue(files: File[], revisionTarget?: LibraryCandidate) {
    if (!files.length) return
    for (const file of files) {
      const invalid = !file.size || file.size > 100 * 1024 * 1024
      items.value.push({
        id: ++nextId, revisionTarget, name: file.webkitRelativePath || file.name, file: invalid ? undefined : file,
        phase: invalid ? 'failed' : 'waiting', percent: 0, candidates: [],
        error: invalid ? 'documentLibrary.batch.invalidSize' : undefined,
      })
    }
    return run()
  }

  function resolve(item: DocumentUpload, versionOf?: LibraryCandidate) {
    if (item.phase !== 'review' || !items.value.includes(item)) return
    if (versionOf && !item.candidates.includes(versionOf)) return
    item.decision = { versionOf }
    item.warning = item.relatedName = undefined
    item.phase = 'waiting'
    return run()
  }

  function retry(rows: DocumentUpload[]) {
    for (const item of rows) {
      if (item.phase !== 'failed' || !item.file) continue
      // A request can fail after the server committed. Check again before writing.
      item.decision = undefined
      item.error = item.warning = item.relatedName = undefined
      item.percent = 0
      item.phase = 'waiting'
    }
    return run()
  }

  function skip(item: DocumentUpload) {
    if (['waiting', 'review', 'failed'].includes(item.phase)) finish(item, 'skipped')
  }

  function reset() {
    session.abort()
    session = new AbortController()
    items.value = []
    busy.value = false
    saved.value = 0
  }

  return { items, busy, pending, failed, saved, unfinished, enqueue, resolve, retry, skip, reset }
}
