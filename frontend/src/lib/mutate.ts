import { api } from '../api'

export type MutateBody = {
  verb: string
  resource: string
  namespace: string
  kind: string
  name: string
  replicas?: number
  restart?: boolean
}

type Decision = {
  decision: { allowed: boolean; require_confirm: boolean; reason?: string; confirmation_msg?: string }
  confirmation_token?: string
}

export function kindResource(kind: string) {
  switch (kind) {
    case 'Deployment':
      return 'deployments'
    case 'StatefulSet':
      return 'statefulsets'
    case 'DaemonSet':
      return 'daemonsets'
    case 'Job':
      return 'jobs'
    case 'CronJob':
      return 'cronjobs'
    case 'Pod':
      return 'pods'
    default:
      return kind.toLowerCase()
  }
}

export async function runMutate(clusterId: string, body: MutateBody) {
  const evaluated = await api<Decision>(`/api/v1/clusters/${clusterId}/actions/evaluate`, {
    method: 'POST',
    body: JSON.stringify(body),
  })
  if (!evaluated.decision.allowed) {
    throw new Error(evaluated.decision.reason || 'Blocked by policy')
  }
  if (evaluated.decision.require_confirm && evaluated.confirmation_token) {
    await api(`/api/v1/clusters/${clusterId}/actions/confirm`, {
      method: 'POST',
      body: JSON.stringify({ confirmation_token: evaluated.confirmation_token }),
    })
    return
  }
  await api(`/api/v1/clusters/${clusterId}/actions/execute`, {
    method: 'POST',
    body: JSON.stringify(body),
  })
}
