import { api } from '../api'
import type { MutateBody } from './mutate'

export type ChangeState = 'Pending' | 'Running' | 'Applied' | 'Failed' | 'Rejected' | 'Cancelled' | 'Expired'

export type ChangeRequest = {
  id: string
  requester: string
  cluster: string
  cluster_id: string
  type: 'action' | 'apply'
  title: string
  reason: string
  yaml?: string
  created_at: string
  status: { state: ChangeState; decided_by?: string; decided_at?: string; comment?: string; result?: string }
  digest: string
  mine: boolean
  can_approve: boolean
}

export type ChangePayload =
  | { action: MutateBody }
  | { apply: { yaml: string; indexes: number[]; default_namespace: string } }

/** Fired after a request was made or decided, so the menu count is up to date at once. */
export const changesEvent = 'simple-k8s:changes'

export async function askForApproval(clusterId: string, payload: ChangePayload, reason: string) {
  const res = await api<ChangeRequest>(`/api/v1/clusters/${clusterId}/changes`, {
    method: 'POST',
    body: JSON.stringify({ ...payload, reason }),
  })
  window.dispatchEvent(new Event(changesEvent))
  return res
}

export function changeBadge(state: ChangeState) {
  if (state === 'Applied') return 'badge badge--running'
  if (state === 'Pending' || state === 'Running') return 'badge badge--pending'
  if (state === 'Failed' || state === 'Rejected') return 'badge badge--failed'
  return 'badge'
}
