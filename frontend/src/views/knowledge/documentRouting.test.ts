import assert from 'node:assert/strict'
import test from 'node:test'
import type { LibraryDocument as Doc, RoutingSettings } from '@/api/document-library'
import { agentModelOptions, canClassify, recommendations, missingTargets, needsReview } from './documentRouting'

const settings: RoutingSettings = { mode: 'recommend', advisor_id: 'a', media_id: 'm' }
const doc = {
  current_version: 1, effective_version: 1, parse_status: 'ready', link_ids: ['a'],
  routing: { job: 'job', state: 'ready', advisor: 93, media: 70 },
} as Doc

test('dual recommendations only add the missing target', () => {
  assert.equal(recommendations(doc, settings).length, 2)
  assert.deepEqual(missingTargets(doc, settings).map(t => t.id), ['m'])
  assert.ok(needsReview(doc, settings))
  assert.ok(!needsReview({ ...doc, link_ids: ['a', 'm'] }, settings))
})

test('ambiguous or failed predictions are reviewable but cannot be applied', () => {
  for (const state of ['failed','ready'] as const) {
    const d = { ...doc, routing: { job:'job', state, advisor: 49, media: 69 } }
    assert.ok(needsReview(d, settings))
    assert.deepEqual(missingTargets(d, settings), [])
  }
})

test('recycled, inactive, unparsed and running documents cannot be classified or linked', () => {
  for (const d of [
    { ...doc, recycled_at:'now' }, { ...doc, effective_version:0 }, { ...doc, parse_status:'parse_failed' },
    { ...doc, routing: { ...doc.routing!, state:'running' as const } },
  ]) {
    assert.ok(!canClassify(d))
    assert.deepEqual(missingTargets(d,settings), [])
  }
})

test('only new and failed documents can invoke the model, including in batch and test mode', () => {
  assert.ok(canClassify({...doc, routing: undefined}))
  assert.ok(canClassify({...doc, routing: {...doc.routing!, state:'failed'}}))
  for (const state of ['ready','dismissed','link_failed','running'] as const) {
    assert.ok(!canClassify({...doc, routing: {...doc.routing!, state}}))
  }
  assert.ok(!needsReview({...doc, routing: {...doc.routing!, state:'dismissed'}}, settings))
  assert.deepEqual(missingTargets({...doc,routing:{...doc.routing!,media_id:'old'}},settings),[])
})

test('agent model selection keeps the workspace default separate from explicit IDs', () => {
  const agent = { fallback: 'qwen', models: [{ id: 'chat', name: 'GPT' }], config: { model_id: 'chat' } }
  assert.deepEqual(agentModelOptions(agent, 'Default'), [
    { label: 'Default · qwen', value: '' },
    { label: 'GPT', value: 'chat' },
  ])
})
