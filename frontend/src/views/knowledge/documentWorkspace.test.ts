import test from 'node:test'
import assert from 'node:assert/strict'
import { reviewRows, compareParagraphs, csv, extension, folderTree, tagsFor } from './documentWorkspace'
import type { LibraryDocument } from '@/api/document-library'

test('nested directory counts exclude similarly named siblings', () => {
  const docs = ['A/B', 'A/C', 'AA', ''].map(folder_path => ({ folder_path } as LibraryDocument))
  assert.deepEqual(Object.fromEntries(folderTree(docs)), { A: 2, 'A/B': 1, 'A/C': 1, AA: 1 })
})
test('stringified tags, null values and missing file types', () => {
  assert.deepEqual(tagsFor({ tags: '["tag",null]' } as LibraryDocument), ['tag'])
  assert.deepEqual(tagsFor({ tags: 'null' } as LibraryDocument), [])
  assert.equal(extension({ file_name: 'file.Docx' } as LibraryDocument), 'DOCX')
})
test('export quotes cells and neutralizes spreadsheet formulas', () => {
  assert.equal(csv([['=a', 'X,"Y"']]), '\uFEFF"\'=a","X,""Y"""')
})
test('paragraph comparison counts repeated and edited lines separately', () => {
  assert.deepEqual(compareParagraphs('A\nA\nB', 'A\nC').map(row => row.changed), [false, true, true])
})

test('moved paragraphs are visible, and an inserted line does not flag the whole document', () => {
  assert.equal(compareParagraphs('B\nA', 'A\nB').filter(row => row.changed).length, 1)
  assert.deepEqual(compareParagraphs('A\nB\nC', 'A\nC').map(r => r.changed), [false, true, false])
})

test('review aligns insertions, changed prices and deletions', () => {
  const rows = reviewRows('标题\n单价 100 元\n原文\n删除', '新增\n标题\n单价 120 元\n原文')
  assert.deepEqual(rows.filter(row => row.changed).map(row => row.sides.map(s => s.change)),
    [['','新增'],['0','2'],['删除','']])
  assert.equal(reviewRows('相同\r\n\r\n内容','相同\n内容').some(r => r.changed),false)
})
