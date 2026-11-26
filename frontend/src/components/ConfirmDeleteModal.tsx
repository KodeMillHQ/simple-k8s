import { FormEvent, useState } from 'react'
import { api, type Workload } from '../api'
import { kindResource } from '../lib/mutate'
import Drawer from './Drawer'

type Props = {
  clusterId: string
  workload: Workload
  onClose: () => void
  onDone: () => void
}

export default function ConfirmDeleteModal({ clusterId, workload, onClose, onDone }: Props) {
  const [step, setStep] = useState<'evaluate' | 'confirm' | 'done'>('evaluate')
  const [token, setToken] = useState('')
  const [message, setMessage] = useState('')
  const [error, setError] = useState('')
  const [typed, setTyped] = useState('')

  async function evaluate() {
    setError('')
    try {
      const res = await api<{
        decision: { allowed: boolean; require_confirm: boolean; reason?: string; confirmation_msg?: string }
        confirmation_token?: string
      }>(`/api/v1/clusters/${clusterId}/actions/evaluate`, {
        method: 'POST',
        body: JSON.stringify({
          verb: 'delete',
          resource: kindResource(workload.kind),
          namespace: workload.namespace,
          kind: workload.kind,
          name: workload.name,
        }),
      })
      if (!res.decision.allowed) {
        setError(res.decision.reason ?? 'Action blocked by policy')
        return
      }
      setMessage(res.decision.confirmation_msg ?? 'Confirm deletion')
      if (res.decision.require_confirm && res.confirmation_token) {
        setToken(res.confirmation_token)
        setStep('confirm')
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed')
    }
  }

  async function confirm() {
    if (typed !== workload.name) {
      setError('Type the workload name exactly to confirm')
      return
    }
    setError('')
    try {
      await api(`/api/v1/clusters/${clusterId}/actions/confirm`, {
        method: 'POST',
        body: JSON.stringify({ confirmation_token: token }),
      })
      setStep('done')
      onDone()
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed')
    }
  }

  function onConfirm(e: FormEvent) {
    e.preventDefault()
    confirm()
  }

  return (
    <Drawer title={`Delete ${workload.kind}`} onClose={onClose}>
      <p className="mono">
        {workload.namespace}/{workload.name}
      </p>
      {step === 'evaluate' && (
        <>
          <p>This checks dashboard safety policies and your cluster RBAC before anything runs.</p>
          <div className="drawer-actions">
            <button type="button" className="btn btn--primary" onClick={evaluate}>
              Check policy
            </button>
          </div>
        </>
      )}
      {step === 'confirm' && (
        <form onSubmit={onConfirm}>
          <p>{message}</p>
          <label>
            Type {workload.name} to confirm
            <input value={typed} onChange={(e) => setTyped(e.target.value)} />
          </label>
          <div className="drawer-actions">
            <button type="submit" className="btn btn--danger">
              Delete forever
            </button>
          </div>
        </form>
      )}
      {step === 'done' && <p className="ok">Deletion submitted.</p>}
      {error && <p className="error">{error}</p>}
    </Drawer>
  )
}