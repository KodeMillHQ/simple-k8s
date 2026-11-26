export function envBadgeForName(name: string) {
  const n = name.toLowerCase()
  if (n.includes('prod') || n.includes('production') || n.includes('homelab-prod'))
    return { label: 'Prod', className: 'env-badge env-badge--prod' as const }
  return { label: 'Staging', className: 'env-badge env-badge--staging' as const }
}

export function workloadStatusBadge(status: string) {
  const s = status.toLowerCase()
  if (s === 'healthy' || s === 'running' || s === 'succeeded') return 'badge badge--running'
  if (s === 'progressing' || s === 'pending') return 'badge badge--pending'
  return 'badge badge--failed'
}

export function podStatusBadge(status: string) {
  const s = status.toLowerCase()
  if (s === 'running' || s === 'succeeded') return 'badge badge--running'
  if (s === 'pending') return 'badge badge--pending'
  return 'badge badge--failed'
}