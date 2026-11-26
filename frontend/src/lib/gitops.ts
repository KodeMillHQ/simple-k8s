export type SourceSpec = {
  type: 'yaml' | 'kustomize' | 'helm'
  recurse?: boolean
  release_name?: string
  value_files?: string[]
  values?: string
}

export type SyncPolicy = {
  automated: boolean
  prune: boolean
  self_heal: boolean
  interval_seconds?: number
}

export type AppSpec = {
  description?: string
  repo: string
  revision: string
  path: string
  source: SourceSpec
  cluster: string
  namespace: string
  create_namespace?: boolean
  sync: SyncPolicy
  sync_identity?: { username?: string; groups?: string[] }
  allow_cluster_scoped?: boolean
  allowed_namespaces?: string[]
}

export type ResourceStatus = {
  group: string
  version: string
  kind: string
  namespace: string
  name: string
  sync: string
  health: string
  message?: string
}

export type SyncHistory = {
  revision: string
  at: string
  trigger: string
  actor: string
  result: string
  message?: string
}

export type AppStatus = {
  sync: string
  health: string
  revision?: string
  synced_revision?: string
  last_checked?: string
  last_synced?: string
  message?: string
  resources?: ResourceStatus[]
  history?: SyncHistory[]
}

export type App = {
  id: string
  name: string
  spec: AppSpec
  status: AppStatus
  can: Record<string, boolean>
}

export type Credential = {
  id: string
  name: string
  type: 'https' | 'ssh'
  username: string
  description: string
  insecure_skip_host_key: boolean
  has_known_hosts: boolean
  used_by: string[]
}

export type Repo = {
  id: string
  credential: string
  name: string
  url: string
  type: 'none' | 'https' | 'ssh'
  username: string
  description: string
  insecure_skip_host_key: boolean
  has_credentials: boolean
  has_webhook_secret: boolean
  webhook_path: string
  apps: string[]
  status: { connected: boolean; message?: string; last_checked?: string; head_revision?: string }
  webhook_secret?: string
}

export type TreeNode = {
  uid: string
  parent?: string
  kind: string
  namespace: string
  name: string
  sync?: string
  health: string
  message?: string
  phase?: string
  restarts?: number
  containers?: string[]
}

export type AppEvent = {
  type: string
  reason: string
  message: string
  count: number
  kind: string
  name: string
  namespace: string
  first_seen: string
  last_seen: string
  source: string
}

export function syncBadge(s: string) {
  if (s === 'Synced') return 'badge badge--running'
  if (s === 'OutOfSync') return 'badge badge--pending'
  if (s === 'Error') return 'badge badge--failed'
  return 'badge'
}

export function healthBadge(h: string) {
  if (h === 'Healthy') return 'badge badge--running'
  if (h === 'Progressing' || h === 'Unknown') return 'badge badge--pending'
  return 'badge badge--failed'
}

export function shortRev(r?: string) {
  return r ? r.slice(0, 8) : '—'
}

export function ago(iso?: string) {
  if (!iso) return '—'
  const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000)
  if (s < 60) return `${Math.floor(s)}s ago`
  if (s < 3600) return `${Math.floor(s / 60)}m ago`
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`
  return `${Math.floor(s / 86400)}d ago`
}

export const csv = (s: string) =>
  s
    .split(',')
    .map((x) => x.trim())
    .filter(Boolean)

export const syncLabel = (s: string) => (s === 'OutOfSync' ? 'Out of sync' : s)

export type ResourceDetail = {
  kind: string
  group: string
  name: string
  namespace: string
  uid: string
  health: string
  message?: string
  sync?: string
  created?: string
  labels: Record<string, string>
  yaml: string
  events: AppEvent[]
  diff?: string
  containers?: string[]
}
