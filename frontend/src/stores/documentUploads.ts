import { defineStore } from 'pinia'
import { onScopeDispose, watch } from 'vue'
import { findDocumentCandidates, listDocumentVersions, uploadLibraryDocument } from '@/api/document-library'
import { useAuthStore } from './auth'
import { createDocumentUploadQueue } from './documentUploadQueue'

export const useDocumentUploads = defineStore('documentUploads', () => {
  const auth = useAuthStore()
  const queue = createDocumentUploadQueue({
    check: findDocumentCandidates,
    latest: async id => (await listDocumentVersions(id)).data[0]?.version ?? 0,
    save: uploadLibraryDocument,
  })
  watch([() => auth.user?.id, () => auth.effectiveTenantId, () => auth.hasRole('contributor')],
    queue.reset, { flush: 'sync' })

  function warnOnClose(event: BeforeUnloadEvent) {
    event.preventDefault()
    event.returnValue = true
  }
  watch(queue.unfinished, (active, _, cleanup) => {
    if (!active) return
    window.addEventListener('beforeunload', warnOnClose)
    cleanup(() => window.removeEventListener('beforeunload', warnOnClose))
  })
  onScopeDispose(queue.reset)
  return queue
})
