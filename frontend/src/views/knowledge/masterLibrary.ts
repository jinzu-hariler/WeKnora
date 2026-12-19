import type { SharedKnowledgeBase } from '@/api/organization'
import type { ListKnowledgeFilesParams } from '@/api/knowledge-base'
import { getDocumentSortParams, type DocumentSortValue } from './documentSorting'

export interface MasterBase {
  id: string
  name: string
  type: string
  tenant_id: number | string
  is_temporary?: boolean
  creator_id?: string
  my_permission?: string
  sharedBy?: string
}

export interface LibraryTag {
  id: string
  name: string
  knowledge_count?: number
}

export interface MasterFile {
  id: string
  title: string
  type: string
  file_name: string
  file_size: number
  file_type: string
  knowledge_base_id?: string
  custom_metadata?: Record<string, unknown>
  channel?: string
  file_path?: string
  folder_path?: string
  tags?: LibraryTag[]
  created_at: string
  updated_at: string
  parse_status: string
}

// Prefer the active workspace. Only use direct, authorized shares if the
// workspace has no matching master. Never choose between different shared IDs.
export function resolveMaster(
  bases: MasterBase[], tenant: number | string | null, pinnedId = '',
  shares: SharedKnowledgeBase[] = [],
): MasterBase | null {
  if (!tenant) return null
  const matches = (b: MasterBase) => b.id && b.type === 'document' && !b.is_temporary
    && (pinnedId ? b.id === pinnedId : b.name === '总库')
  const local = bases.filter(b => String(b.tenant_id) === String(tenant) && matches(b))
  if (local.length) return local.length === 1 ? local[0] : null

  const shared = new Map<string, MasterBase>()
  for (const share of shares) {
    if (!share.knowledge_base || !share.share_id || !share.permission) continue
    const item = {
      ...share.knowledge_base, tenant_id: share.source_tenant_id,
      my_permission: share.permission, sharedBy: share.org_name,
    }
    if (matches(item) && !shared.has(item.id)) shared.set(item.id, item)
  }
  return shared.size === 1 ? [...shared.values()][0] : null
}

export function masterFileQuery(filters: {
  path: string; keyword: string; fileType: string; tag: string; sort: DocumentSortValue
}, page: number, size: number): ListKnowledgeFilesParams {
  return {
    page, page_size: size, keyword: filters.keyword.trim(), file_type: filters.fileType,
    tag_ids: filters.tag, ...getDocumentSortParams(filters.sort),
    // The root shows the entire collection. Each subtree includes its descendants.
    ...(filters.path ? { folder_path: filters.path, folder_recursive: true } : {}),
  }
}
