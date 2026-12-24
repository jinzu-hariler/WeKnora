import assert from 'node:assert/strict'
import test from 'node:test'
import { createDocumentUploadQueue } from './documentUploadQueue'

const file = (name: string) => new File([name], name)
const candidate = { kind: 'version' as const, document_id: 'doc', version: 1, file_name: 'old.txt', title: 'Old', matched_terms: 8, match_percent: 90 }
const conflict = { ...candidate, existing_clause: '10', uploaded_clause: '20', reason: 'Changed' }
const saved = { data: { version: { parse_status: 'ready' } } }

test('only likely revisions wait while unrelated files and numeric warnings save', async () => {
  const writes: string[] = []
  const queue = createDocumentUploadQueue({
    check: async f => ({
      data: f.name === 'v2' ? [candidate] : [],
      possible_conflicts: f.name === 'rule' ? [conflict] : [],
    }),
    latest: async () => 1,
    save: async (f, opts) => { writes.push(f.name + '/' + (opts.documentId ?? 'new')); return saved },
  })
  await queue.enqueue(['v2', 'rule', 'ok'].map(file))
  assert.deepEqual(writes, ['rule/new', 'ok/new'])
  assert.deepEqual(queue.pending.value.map(row => row.name), ['v2'])
  const [version] = queue.pending.value
  await queue.resolve(version, version.candidates[0])
  await queue.resolve(version)
  assert.deepEqual(writes, ['rule/new', 'ok/new', 'v2/doc'])
  assert.equal(queue.unfinished.value, false)
})

test('bad files and transient failures do not stop the queue; retries recheck before writing', async () => {
  const counts: Record<string, number> = {}
  const queue = createDocumentUploadQueue({
    async check(f) {
      counts[f.name] = (counts[f.name] ?? 0) + 1
      if (f.name === 'error' && counts.error === 1) throw new Error('offline')
      return { data: counts[f.name] > 1 && f.name === 'timeout' ? [candidate] : [] }
    },
    latest: async () => 1,
    save: async f => {
      if (f.name === 'timeout') throw new Error('timeout')
      return saved
    },
  })
  await queue.enqueue([new File([], 'empty'), ...['error', 'timeout', 'ok'].map(file)])
  assert.equal(queue.failed.value.length, 3)
  assert.equal(queue.saved.value, 1)
  await queue.retry(queue.failed.value)
  assert.deepEqual(counts, { error: 2, timeout: 2, ok: 1 })
  assert.equal(queue.saved.value, 2)
  assert.equal(queue.pending.value[0].name, 'timeout')
  queue.skip(queue.pending.value[0])
  assert.equal(queue.unfinished.value, false)
})

test('a changed target requires a new decision instead of blindly adding a version', async () => {
  let version = 1
  const queue = createDocumentUploadQueue({
    check: async () => ({ data: [{ ...candidate, version }] }),
    latest: async () => version,
    save: async () => assert.fail('stale selection must not be saved'),
  })
  await queue.enqueue([file('revision')])
  version++
  const row = queue.pending.value[0]
  await queue.resolve(row, row.candidates[0])
  assert.equal(row.phase, 'review')
  assert.equal(row.candidates[0].version, 2)
})

test('adding files mid-batch preserves order and skipping a queued item prevents its upload', async () => {
  const writes: string[] = []
  const queue = createDocumentUploadQueue({
    check: async () => ({ data: [] }),
    latest: async () => 1,
    save: async (f, opts) => {
      opts.onProgress(0.42)
      writes.push(f.name)
      return { data: { version: { parse_status: 'parse_failed' } } }
    },
  })
  const running = queue.enqueue([file('first'), file('skip')])
  queue.skip(queue.items.value[1])
  void queue.enqueue([file('last')])
  await running
  assert.deepEqual(writes, ['first', 'last'])
  assert.equal(queue.items.value[0].percent, 42)
  assert.equal(queue.items.value[0].warning, 'documentLibrary.parseFailed')
  assert.equal(queue.items.value[1].phase, 'skipped')
})

test('reset stops old workspace checks before any write', async () => {
  const queue = createDocumentUploadQueue({
    check: async () => ({ data: [] }),
    latest: async () => 1,
    save: async () => assert.fail('workspace changed'),
  })
  const running = queue.enqueue([file('first'), file('second')])
  queue.reset()
  await running
  assert.equal(queue.items.value.length, 0)
  assert.equal(queue.busy.value, false)
})

test('a legacy term hit and a medium score do not block unrelated uploads', async () => {
  const q = createDocumentUploadQueue({
    check: async f => ({ data: [{...candidate, kind: f.name === 'legacy' ? undefined : 'version', match_percent: f.name === 'legacy' ? 100 : Number(f.name) }] }),
    latest: async () => 1,
    save: async () => saved,
  })
  await q.enqueue(['legacy','79','80','82'].map(file))
  assert.equal(q.saved.value, 2)
  assert.deepEqual(q.pending.value.map(row => row.name), ['80', '82'])
  assert.equal(q.items.value[1].warning, 'documentLibrary.activation.similar')
})

test('duplicate bytes skip, equal text needs confirmation, distinct articles save', async () => {
  const writes: (string | undefined)[] = []
  const q = createDocumentUploadQueue({
    check: async f => ({
      file_hash: f.name.split('.')[0], content_hash: f.name.startsWith('article') ? 'body' : f.name,
      data: f.name === 'existing' ? [{ ...candidate, kind: 'file' }] : [],
    }),
    latest: async () => 1,
    save: async (_, opts) => { writes.push(opts.confirmContent); return saved },
  })
  await q.enqueue(['article.doc','article.doc','article2.docx','other','existing'].map(file))
  assert.deepEqual(q.items.value.map(i=>i.phase), ['saved','skipped','review','saved','skipped'])
  await q.resolve(q.pending.value[0])
  assert.deepEqual(writes, [undefined,undefined,'body'])
})

test('review queue also deduplicates pending items before they have a database ID', async () => {
  const q = createDocumentUploadQueue({
    check: async () => ({ data: [candidate], file_hash: 'file' }),
    latest: async () => 1,
    save: async () => assert.fail('pending duplicate'),
  })
  await q.enqueue(['a','b'].map(file))
  assert.deepEqual(q.items.value.map(i=>i.phase), ['review','skipped'])
})

test('save-time duplicate response never counts as saved; manual target carries the base version', async () => {
  const q = createDocumentUploadQueue({
    check: async () => ({ data: [] }),
    latest: async () => 1,
    save: async (_, opts) => {
      assert.equal(opts.baseVersion, 1)
      assert.equal(opts.documentId, 'doc')
      return {data:{duplicate:{ ...candidate, kind:'file' }}}
    },
  })
  await q.enqueue([file('manual')],candidate)
  assert.equal(q.saved.value,0)
  assert.equal(q.items.value[0].phase,'skipped')
})

test('a pending original survives batch close and reload without classifying or saving a version', async () => {
  const row = { id: 'p', folder_path: 'A/B', file_name: 'new.doc', file_size: 5, file_hash: 'pending' }
  let stages = 0
  const api = {
    check: async () => ({ data: [candidate], file_hash: row.file_hash }),
    latest: async () => 1,
    stage: async () => { stages++; return row },
    save: async () => assert.fail('unconfirmed original reached normal upload'),
  }
  const q = createDocumentUploadQueue(api)
  await q.enqueue([file(row.file_name)])
  assert.equal(q.unfinished.value, false)
  assert.equal(q.pending.value.length, 1)
  q.closeBatch()
  assert.equal(q.items.value.length, 0)
  assert.equal(q.pending.value[0].pendingId, row.id)
  const reloaded = createDocumentUploadQueue(api)
  reloaded.restorePending([row])
  assert.equal(reloaded.pending.value[0].name, 'A/B/new.doc')
  for (const score of [79, 80, 98, 100]) {
    const status: 'matched' | 'unmatched' = score >= 80 ? 'matched' : 'unmatched'
    const snapshot = { ...row, comparison: { status, data: [{ ...candidate, kind: 'version' as const, match_percent: score }] } }
    reloaded.restorePending([snapshot])
    assert.equal(reloaded.pending.value[0].comparisonStatus, status)
    assert.equal(reloaded.pending.value[0].candidates[0]?.match_percent, score >= 80 ? score : undefined)
  }
  await reloaded.resolve(reloaded.pending.value[0])
  await reloaded.enqueue([file(row.file_name)])
  assert.equal(stages, 1)
  assert.equal(reloaded.pending.value.length, 1)
  reloaded.completePending(row.id, 'saved')
  assert.equal(reloaded.pending.value.length, 0)
  reloaded.restorePending([row])
  reloaded.reset()
  assert.equal(reloaded.pending.value.length, 0)
})

test('staging failures retry only the pending write even when the candidate changes', async () => {
  let attempts = 0
  const q = createDocumentUploadQueue({
    check: async () => ({ data: attempts ? [] : [candidate] }),
    latest: async () => 1,
    stage: async f => {
      if (!attempts++) throw new Error('offline')
      return { id: 'p', folder_path: '', file_name: f.name, file_hash: 'a', file_size: f.size }
    },
    save: async () => assert.fail('staging failed open'),
  })
  await q.enqueue([file('recheck')])
  assert.equal(q.failed.value.length, 1)
  assert.equal(q.unfinished.value, true)
  await q.retry(q.failed.value)
  assert.equal(q.pending.value[0].pendingId, 'p')
  assert.equal(q.saved.value, 0)
})
