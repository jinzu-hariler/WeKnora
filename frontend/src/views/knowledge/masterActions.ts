import type { KnowledgeFolderNode } from '@/api/knowledge-base'
import { permissionCanEditKB } from '../../utils/kbPermission'
import { buildUploadFileName, normalizeFolderPath } from './folderTree'
import type { MasterBase, MasterFile } from './masterLibrary'

export type MasterAction = 'upload' | 'move' | 'tags' | 'metadata' | 'details'
export type MetadataType = 'text' | 'number' | 'boolean' | 'null'
export interface MetadataField { key: string; value: string; type: MetadataType }

export function canManageFiles(base: MasterBase | null, user: string | undefined, contributor: boolean, admin: boolean) {
  if (!base || !user || !contributor) return false
  if (base.my_permission) return permissionCanEditKB(base.my_permission)
  return !base.sharedBy && (admin || base.creator_id === user)
}

export function folderOptions(nodes: KnowledgeFolderNode[], depth = 0): Array<{ path: string; name: string; depth: number }> {
  return nodes.flatMap(node => [
    { path: node.path, name: node.name, depth },
    ...folderOptions(node.children || [], depth + 1),
  ])
}

export function planUpload(files: File[], folder: string) {
  return files.map(file => {
    const fileName = buildUploadFileName(file, folder)
    const path = fileName?.slice(0, -file.name.length - 1) || ''
    if (!file.name || /[\\/]/.test(file.name) || normalizeFolderPath(path) !== path) {
      throw new Error(file.webkitRelativePath || file.name)
    }
    return { file, fileName }
  })
}

export function metadataFields(data: Record<string, unknown>): MetadataField[] {
  return Object.entries(data).map(([key, value]) => {
    if (value !== null && !['number', 'boolean', 'string'].includes(typeof value)) throw new Error(key)
    return {
      key, value: value === null ? '' : String(value),
      type: value === null ? 'null' : typeof value === 'boolean' ? 'boolean' : typeof value === 'number' ? 'number' : 'text',
    }
  })
}

export function parseMetadata(fields: MetadataField[], t: (key: string, data: { key: string }) => string) {
  const values: Record<string, unknown> = Object.create(null)
  for (const row of fields) {
    const key = row.key.trim()
    if (!key) throw new Error(t('knowledgeBase.metadataKeyRequired', { key }))
    if (Object.hasOwn(values, key)) throw new Error(t('knowledgeBase.metadataKeyDuplicate', { key }))
    if (row.type === 'number' && (!row.value.trim() || !Number.isFinite(Number(row.value)))) {
      throw new Error(t('knowledgeBase.metadataNumberRequired', { key }))
    }
    values[key] = row.type === 'null' ? null : row.type === 'number' ? Number(row.value)
      : row.type === 'boolean' ? row.value === 'true' : row.value
  }
  return values
}

// The API replaces every tag. Apply only the user's changes to a fresh snapshot
// so labels added by the processing queue while the dialog was open survive.
export function mergeTags(latest: MasterFile, original: string[], selected: string[]) {
  const ids = new Set(latest.tags?.map(tag => String(tag.id)) || [])
  for (const id of original) if (!selected.includes(id)) ids.delete(id)
  for (const id of selected) if (!original.includes(id)) ids.add(id)
  return [...ids]
}

export function metadataUnchanged(original: MasterFile, latest: MasterFile) {
  const before = original.custom_metadata || {}
  const after = latest.custom_metadata || {}
  return Object.keys(before).length === Object.keys(after).length &&
    Object.keys(before).every(key => Object.hasOwn(after, key) && before[key] === after[key])
}
