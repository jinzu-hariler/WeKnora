import type { LibraryDocument } from '@/api/document-library'

export function tagsFor(doc: LibraryDocument): string[] {
  try {
    const tags = Array.isArray(doc.tags) ? doc.tags : JSON.parse(doc.tags || '[]')
    return Array.isArray(tags) ? tags.filter(tag => typeof tag === 'string' && tag.trim()) : []
  } catch { return [] }
}

export function extension(doc: LibraryDocument) {
  return (doc.file_type || doc.file_name.match(/\.([^./]+)$/)?.[1] || 'file').replace(/^\./, '').toUpperCase()
}

export function folderTree(rows: LibraryDocument[]) {
  const counts = new Map<string, number>()
  for (const row of rows) {
    let path = ''
    for (const part of (row.folder_path || '').split('/').filter(Boolean)) {
      path = path ? path + '/' + part : part
      counts.set(path, (counts.get(path) || 0) + 1)
    }
  }
  return [...counts].sort(([a], [b]) => a.localeCompare(b))
}

export function csv(rows: (string | number)[][]) {
  return '\uFEFF' + rows.map(row => row.map(cell => {
    const value = String(cell)
    const prefix = /^\s*[=+@-]/.test(value) ? "'" : ''
    return '"' + prefix + value.replace(/"/g, '""') + '"'
  }).join(',')).join('\r\n')
}

// Pair equal occurrences and retain their longest increasing subsequence.
// This catches reordered paragraphs without a quadratic comparison matrix.
export function compareParagraphs(source: string, other: string, matches?: Map<number, number>) {
  const lines = source.split('\n')
  const positions = new Map<string, number[]>()
  const reference = other.split('\n')
  for (let i = reference.length - 1; i >= 0; i--) {
    const key = reference[i].trim()
    if (!key) continue
    const indices = positions.get(key) ?? []
    indices.push(i)
    positions.set(key, indices)
  }
  const tails: number[] = []
  const endLines: number[] = []
  const previous: number[] = []
  const targets: number[] = []
  const rows = lines.map((text, i) => {
    const key = text.trim()
    const index = positions.get(key)?.pop()
    if (index !== undefined) {
      let lo = 0, hi = tails.length
      while (lo < hi) {
        const mid = (lo + hi) >>> 1
        if (tails[mid] < index) lo = mid + 1
        else hi = mid
      }
      targets[i] = index
      tails[lo] = index
      previous[i] = lo ? endLines[lo - 1] : -1
      endLines[lo] = i
    }
    return { text, changed: !!key }
  })
  for (let i = endLines.at(-1) ?? -1; i >= 0; i = previous[i]) {
    rows[i].changed = false
    matches?.set(i, targets[i])
  }
  return rows
}

// Use one set of anchors so repeated and moved paragraphs align on both sides.
export function reviewRows(before: string, after: string) {
  const clean = (s: string) => s.split(/\r?\n/).map(line => line.trim()).filter(Boolean)
  const left = clean(before)
  const right = clean(after)
  const anchors = new Map<number, number>()
  compareParagraphs(left.join('\n'), right.join('\n'), anchors)
  anchors.set(left.length, right.length)
  const rows = []
  let a = 0, b = 0
  for (let i = 0; i <= left.length; i++) {
    const j = anchors.get(i)
    if (j === undefined) continue
    while (a < i || b < j) {
      const oldLine = a < i ? left[a++] : ''
      const newLine = b < j ? right[b++] : ''
      const x = Array.from(oldLine), y = Array.from(newLine)
      let start = 0, end = 0
      const limit = Math.min(x.length, y.length)
      while (start < limit && x[start] === y[start]) start++
      while (end < limit - start && x[x.length-1-end] === y[y.length-1-end]) end++
      const split = (line: string[]) => ({
        prefix: line.slice(0,start).join(''),
        change: line.slice(start,line.length-end).join(''),
        suffix: line.slice(line.length-end).join(''),
      })
      rows.push({ changed: true, sides: [split(x), split(y)] })
    }
    if (i < left.length) {
      const line = {prefix:left[i], change:'', suffix:''}
      rows.push({changed:false, sides:[line,line]})
    }
    a = i + 1
    b = j + 1
  }
  return rows
}
