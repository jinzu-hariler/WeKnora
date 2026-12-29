import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { fixture, flush } from '../../../test-utils/vueFixture.ts'
import * as retryApi from './wikiRetry.ts'
import { collectWikiRetries, isRetryable, queueWikiRetries } from './wikiRetry.ts'

test('retry is independent from editing and available from both wiki views', () => {
  const read = (path: string) => readFileSync(new URL(path, import.meta.url), 'utf8')
  const parent = read('../KnowledgeBase.vue')
  assert.match(parent, /:can-edit="false" :can-retry="canEdit && kbInfo\?\.wiki_config\?\.auto_generate !== false"/)
  assert.equal(read('./WikiBrowser.vue').match(/<WikiDocumentRecovery [^>]*:can-retry="canRetry"/g)?.length, 2)
  const panel = read('./WikiDocumentRecovery.vue')
  assert.match(panel, /v-if="canRetry && isRetryable\(doc\)"/)
  assert.match(panel, /v-if="canRetry && bulkAction"/)
  assert.match(panel, /v-if="canRetry && failedIds.length > 0"/)
})

for (const canRetry of [false, true]) {
  test(`recovery panel respects retry access and refreshes after queueing (canRetry=${canRetry})`, async t => {
    const sent: string[][] = []
    const { vm } = fixture(t).component(new URL('./WikiDocumentRecovery.vue', import.meta.url), {
      './wikiRetry': retryApi,
      'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
      'tdesign-vue-next': { MessagePlugin: { success() {} } },
      '@/api/wiki': {
        listWikiDocuments: async (kb: string, { status }: { status: string }) => {
          assert.equal(kb, 'kb')
          const documents = ['partial', 'failed', 'completed']
            .filter(s => (!status || s === status) && !sent.flat().includes(s))
            .map(s => ({ wiki_status: s, knowledge_id: s }))
          return { documents, total: documents.length, failed_total: sent.length ? 0 : 2 }
        },
        retryWikiDocuments: async (kb: string, ids: string[]) => {
          assert.equal(kb, 'kb')
          sent.push([...ids])
          return { requeued: ids.length }
        },
      },
    }, { knowledgeBaseId: 'kb', canRetry })
    await flush()
    const panel = vm.$.setupState
    assert.equal(panel.bulkAction.scope, 'all')
    await Promise.all([panel.retry('all'), panel.retry('all')])
    assert.deepEqual(sent, canRetry ? [['failed', 'partial']] : [])
    assert.equal(panel.error, '')
    assert.equal(panel.failedTotal, canRetry ? 0 : 2)
  })
}

test('collects all pages of both statuses before retry, deduplicating overlapping results', async () => {
  const calls: string[] = []
  const ids = await collectWikiRetries('all', async ({ status, page, page_size }) => {
    calls.push(status + page)
    assert.equal(page_size, 100)
    const total = status === 'failed' ? 201 : 2
    const offset = (page - 1) * page_size
    const documents = Array.from({ length: Math.min(page_size, total - offset) }, (_, i) => ({
      knowledge_id: String((status === 'failed' ? 0 : 200) + offset + i),
      wiki_status: status as 'failed' | 'partial',
    }))
    return { total, documents }
  })
  assert.deepEqual(calls, ['failed1', 'failed2', 'failed3', 'partial1'])
  const batches: string[][] = []
  const result = await queueWikiRetries(ids, async batch => {
    batches.push(batch)
    return { requeued: batch.length }
  })
  assert.deepEqual(batches.map(batch => batch.length), [100, 100, 2])
  assert.deepEqual(batches.flat(), Array.from({ length: 202 }, (_, i) => String(i)))
  assert.equal(result.queued, 202)
})

test('filtered retries never include completed or in-flight builds, or the other status', async () => {
  const documents = (['failed', 'partial', 'completed', 'pending', 'running', 'skipped', 'not_started'] as const)
    .map(wiki_status => ({ knowledge_id: wiki_status, wiki_status }))
  assert.deepEqual(documents.filter(isRetryable).map(doc => doc.knowledge_id), ['failed', 'partial'])
  for (const scope of ['failed', 'partial'] as const) {
    const ids = await collectWikiRetries(scope, async ({ status }) => {
      assert.equal(status, scope)
      return { documents, total: documents.length }
    })
    assert.deepEqual(ids, [scope])
  }
})

test('a stale or unindexed source does not block other documents in the same transaction', async () => {
  const accepted: string[] = []
  const result = await queueWikiRetries(['a', 'deleted', 'unready', 'b'], async batch => {
    if (batch.includes('deleted')) throw { status: 404, message: 'retry Wiki for deleted: missing' }
    if (batch.includes('unready')) throw { status: 409, message: 'not ready' }
    accepted.push(...batch)
    return { requeued: batch.length }
  })
  assert.deepEqual(accepted, ['a', 'b'])
  assert.deepEqual(result, { queued: 2, remaining: 2, error: 'retry Wiki for deleted: missing' })
})

test('reports zero accepted, stops on access errors and preserves earlier batches on connection loss', async () => {
  const result = await queueWikiRetries(['a'], async () => ({ requeued: 0 }))
  assert.equal(result.remaining, 1)
  let calls = 0
  await assert.rejects(queueWikiRetries(['a', 'b'], async () => {
    calls++
    throw { status: 403 }
  }), { status: 403 })
  assert.equal(calls, 1)
  const ids = Array.from({ length: 101 }, (_, i) => String(i))
  const partial = await queueWikiRetries(ids, async batch => {
    if (batch.length === 1) throw new Error('offline')
    return { requeued: 100 }
  })
  assert.deepEqual(partial, { queued: 100, remaining: 1, error: 'offline' })
})
