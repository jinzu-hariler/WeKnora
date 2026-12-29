import type { WikiDocument } from '@/api/wiki'

export type RetryScope = 'failed' | 'partial' | 'all'
type Entry = Pick<WikiDocument, 'knowledge_id' | 'wiki_status'>
type FetchPage = (params: { status: string; page: number; page_size: number }) =>
  Promise<{ documents: Entry[]; total: number }>

// Both the list and the retry endpoints cap requests at 100 documents.
const limit = 100

export function isRetryable(doc: Entry) {
  return doc.wiki_status === 'failed' || doc.wiki_status === 'partial'
}

// Collect before queueing: each successful POST removes entries from the
// filtered list, which would otherwise shift the next page under our cursor.
export async function collectWikiRetries(scope: RetryScope, fetchPage: FetchPage) {
  const ids = new Set<string>()
  for (const status of scope === 'all' ? ['failed', 'partial'] : [scope]) {
    let pages = 1
    for (let page = 1; page <= pages; page++) {
      const result = await fetchPage({ status, page, page_size: limit })
      if (page === 1) pages = Math.ceil(result.total / limit)
      for (const doc of result.documents) {
        if (doc.wiki_status === status) ids.add(doc.knowledge_id)
      }
    }
  }
  return [...ids]
}

export async function queueWikiRetries(
  ids: string[],
  submit: (batch: string[]) => Promise<{ requeued: number }>,
) {
  let queued = 0
  let error = ''
  async function send(batch: string[]): Promise<void> {
    try {
      queued += (await submit(batch)).requeued
    } catch (e: any) {
      // A missing or unindexed source rolls back the entire transaction.
      // Isolate it without repeating requests on authorization or network errors.
      const missingSource = e?.status === 404 && e?.message?.includes('retry Wiki for ')
      if (e?.status !== 409 && !missingSource) throw e
      if (batch.length === 1) {
        error ||= e.message
        return
      }
      const middle = Math.floor(batch.length / 2)
      await send(batch.slice(0, middle))
      await send(batch.slice(middle))
    }
  }
  try {
    for (let index = 0; index < ids.length; index += limit) {
      await send(ids.slice(index, index + limit))
    }
  } catch (e: any) {
    if (!queued) throw e
    error = e?.message || ''
  }
  return { queued, remaining: ids.length - queued, error }
}
