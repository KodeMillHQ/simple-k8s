import { FormEvent, useEffect, useState, type ReactNode } from 'react'
import { errMsg } from '../api'
import { useAuth } from '../auth'
import { useClusters } from '../hooks/useCluster'
import { evaluateAction, runAction, type Evaluation, type MutateBody } from '../lib/mutate'
import AskApproval from './AskApproval'
import Drawer from './Drawer'
import ImpactList from './ImpactList'
import { useToast } from './Toast'

/**
 * The one way to change something in the cluster: shows what the action will do,
 * then runs it, or hands it to an approver when it is not allowed.
 */
export default function ActionDrawer({
  clusterId,
  action,
  title,
  confirmLabel,
  doneMessage,
  typeName = false,
  children,
  onClose,
  onDone,
}: {
  clusterId: string
  action: MutateBody | null // null while the form in children is not valid yet
  title: string
  confirmLabel: string
  doneMessage: string
  typeName?: boolean // ask for the object name before a delete
  children?: ReactNode
  onClose: () => void
  onDone: () => void
}) {
  const { can } = useAuth()
  const toast = useToast()
  const [evaluated, setEvaluated] = useState<{ key: string; result?: Evaluation; error?: string } | null>(null)
  const [typed, setTyped] = useState('')
  const [asking, setAsking] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [round, setRound] = useState(0)

  const cluster = useClusters().clusters.find((c) => c.id === clusterId)
  // the evaluation belongs to this action on this cluster, and to nothing else
  const key = action ? JSON.stringify({ clusterId, action }) : ''
  useEffect(() => setError(''), [key])
  useEffect(() => {
    if (!key) return
    let current = true
    // wait for a pause in typing: every check is one request and one audit entry
    const timer = setTimeout(() => {
      const asked = JSON.parse(key) as { clusterId: string; action: MutateBody }
      evaluateAction(asked.clusterId, asked.action)
        .then((result) => current && setEvaluated({ key, result }))
        .catch((e) => current && setEvaluated({ key, error: errMsg(e) }))
    }, 300)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [key, round])

  const fresh = evaluated?.key === key ? evaluated : null
  const result = fresh?.result
  const refusal = fresh?.error ?? (result && !result.decision.allowed ? result.decision.reason || 'Blocked by a safety policy' : '')
  const ready = Boolean(action && result?.decision.allowed) && (!typeName || typed === action?.name)
  const mayAsk = can('workloads:write') && action !== null && fresh !== null

  async function run(e: FormEvent) {
    e.preventDefault()
    if (!action || !result || !ready) return
    setBusy(true)
    setError('')
    try {
      await runAction(clusterId, action, result)
      toast.success(doneMessage)
      onDone()
    } catch (err) {
      setError(errMsg(err))
      setEvaluated(null) // the confirmation is used up: check again before a retry
      setRound((n) => n + 1)
      setBusy(false)
    }
  }

  if (asking && action) {
    return (
      <Drawer title="Ask for approval" onClose={onClose}>
        <p><strong>{title}</strong></p>
        <AskApproval clusterId={clusterId} payload={{ action }} onSent={onClose} onCancel={() => setAsking(false)} />
      </Drawer>
    )
  }

  return (
    <Drawer title={title} onClose={onClose}>
      <form onSubmit={run}>
        {action && (
          <p className="mono">
            {action.kind} {action.namespace ? `${action.namespace}/` : ''}
            {action.name}
            {cluster && <span className="muted"> on {cluster.name}</span>}
          </p>
        )}
        {children}
        <div aria-live="polite">
          {action && !fresh && <p className="muted">Checking what this would do…</p>}
          {result && <ImpactList items={result.impact} />}
          {refusal && (
            <p className="banner banner--danger">
              <strong>Not allowed for you.</strong> {refusal}
            </p>
          )}
        </div>
        {typeName && result?.decision.allowed && action && (
          <label>
            Type {action.name} to confirm
            <input value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" spellCheck={false} />
          </label>
        )}
        {error && <p className="error" role="alert">{error}</p>}
        <div className="drawer-actions">
          {!refusal && (
            <button
              type="submit"
              className={`btn ${action?.verb === 'delete' ? 'btn--danger-solid' : 'btn--primary'}`}
              disabled={!ready || busy}
            >
              {busy ? 'Working…' : confirmLabel}
            </button>
          )}
          {mayAsk && (
            <button type="button" className={`btn ${refusal ? 'btn--primary' : 'btn--ghost'}`} onClick={() => setAsking(true)}>
              Ask for approval
            </button>
          )}
        </div>
      </form>
    </Drawer>
  )
}
