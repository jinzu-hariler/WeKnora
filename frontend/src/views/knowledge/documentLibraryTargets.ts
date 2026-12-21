export interface LinkTarget {
  id: string
  name: string
  tenant_id: number | string
  type: string
  is_temporary?: boolean
}

// Only narrow the server's list. A missing or renamed target must never
// cause a configured workspace to fall back to a similarly named KB.
export function documentLinkOptions(
  workspace: number | string | null,
  bases: LinkTarget[],
  linkedIds: string[],
  targets: Record<string, string[]> = {},
) {
  if (!workspace) return []
  const tenant = String(workspace)
  const configured = targets[tenant]
  const linked = new Set(linkedIds)
  return bases
    .filter(kb => String(kb.tenant_id) === tenant && !kb.is_temporary && !linked.has(kb.id))
    .filter(kb => configured === undefined ? kb.type !== 'faq'
      : kb.type === 'document' && Array.isArray(configured) && configured.includes(kb.id))
    .map(kb => ({ label: kb.name, value: kb.id }))
}
