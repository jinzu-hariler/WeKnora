import type { LibraryDocument as Doc, RoutingSettings } from '@/api/document-library'

function eligible(d: Doc) {
  return !d.recycled_at && d.current_version === d.effective_version && d.parse_status === 'ready' && d.routing?.state !== 'running'
}

export function canClassify(d: Doc) {
  return eligible(d) && (!d.routing || d.routing.state === 'failed')
}

export function recommendations(d: Doc, config: RoutingSettings) {
  const route = d.routing
  if (!route || !eligible(d) || (route.advisor_id && route.advisor_id !== config.advisor_id) ||
    (route.media_id && route.media_id !== config.media_id) || !['ready', 'link_failed'].includes(route.state)) return []
  return [
    { id: config.advisor_id, name: 'Advisor', score: route.advisor },
    { id: config.media_id, name: 'media', score: route.media },
  ].filter(target => target.id && target.score >= 70)
}

export function missingTargets(d: Doc, config: RoutingSettings) {
  return recommendations(d, config).filter(target => !d.link_ids?.includes(target.id))
}

export function needsReview(d: Doc, config: RoutingSettings) {
  return !!d.routing && d.routing.state !== 'dismissed' && eligible(d) &&
    (!recommendations(d, config).length || !!missingTargets(d, config).length)
}
