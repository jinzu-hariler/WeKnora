import { defineStore } from 'pinia'
import { onScopeDispose, watch } from 'vue'
import { createLibraryAPI } from '@/api/document-library'
import { useAuthStore } from './auth'
import { createDocumentUploadQueue } from './documentUploadQueue'

export function useDocumentUploads(source = '') {
  return defineStore('documentUploads' + (source ? '.' + source : ''), () => {
    const { findDocumentCandidates, stageOriginal, listDocumentVersions, uploadLibraryDocument } = createLibraryAPI(source)
    const auth = useAuthStore()
    const queue = createDocumentUploadQueue({
      check: findDocumentCandidates,
      stage: stageOriginal,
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
  })()
}
