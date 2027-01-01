import { api } from '../api'

/** One change to one object: delete (by verb), restart, replicas, revision or unschedulable. */
export type MutateBody = {
  verb: 'delete' | 'update'
  resource: string
  namespace: string
  kind: string
  name: string
  replicas?: number
  restart?: boolean
  revision?: number
  unschedulable?: boolean
}

export type Impact = { level: 'info' | 'warning' | 'danger'; text: string }

export type Evaluation = {
  decision: { allowed: boolean; require_confirm: boolean; reason?: string; confirmation_msg?: string }
  impact: Impact[]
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
    case 'Node':
      return 'nodes'
    default:
      return kind.toLowerCase()
  }
}

export const canRollBack = (kind: string) => ['Deployment', 'StatefulSet', 'DaemonSet'].includes(kind)

/** Asks the server whether the action is allowed and what it would do. Changes nothing. */
export async function evaluateAction(clusterId: string, body: MutateBody): Promise<Evaluation> {
  const res = await api<Evaluation>(`/api/v1/clusters/${clusterId}/actions/evaluate`, {
    method: 'POST',
    body: JSON.stringify(body),
  })
  return { ...res, impact: res.impact ?? [] }
}

/** Runs an action the user has just seen the evaluation of. */
export async function runAction(clusterId: string, body: MutateBody, evaluated: Evaluation) {
  if (evaluated.confirmation_token) {
    await api(`/api/v1/clusters/${clusterId}/actions/confirm`, {
      method: 'POST',
      body: JSON.stringify({ confirmation_token: evaluated.confirmation_token }),
    })
    return
  }
  await api(`/api/v1/clusters/${clusterId}/actions/execute`, { method: 'POST', body: JSON.stringify(body) })
}
