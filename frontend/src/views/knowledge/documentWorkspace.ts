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
export function compareParagraphs(source: string, other: string) {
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
      tails[lo] = index
      previous[i] = lo ? endLines[lo - 1] : -1
      endLines[lo] = i
    }
    return { text, changed: !!key }
  })
  for (let i = endLines.at(-1) ?? -1; i >= 0; i = previous[i]) rows[i].changed = false
  return rows
}
