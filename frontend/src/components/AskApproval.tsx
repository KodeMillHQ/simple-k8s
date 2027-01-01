import { FormEvent, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { errMsg } from '../api'
import { askForApproval, type ChangePayload } from '../lib/changes'
import { useToast } from './Toast'

/** The form that hands a change to someone who may approve it. */
export default function AskApproval({
  clusterId,
  payload,
  onSent,
  onCancel,
}: {
  clusterId: string
  payload: ChangePayload
  onSent: () => void
  onCancel: () => void
}) {
  const toast = useToast()
  const navigate = useNavigate()
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function send(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const change = await askForApproval(clusterId, payload, reason)
      toast.success('Request sent', 'Nothing changes until someone approves it.')
      onSent()
      navigate(`/approvals/${change.id}`)
    } catch (err) {
      setError(errMsg(err))
      setBusy(false)
    }
  }

  return (
    <form onSubmit={send}>
      <p>An approver sees exactly this change and decides. If they approve, it runs with their access.</p>
      <label>
        Why is this needed?
        <textarea value={reason} onChange={(e) => setReason(e.target.value)} rows={4} maxLength={1000} required autoFocus
          placeholder="What is wrong, and how does this help?" />
      </label>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="drawer-actions">
        <button type="submit" className="btn btn--primary" disabled={busy || !reason.trim()}>
          {busy ? 'Sending…' : 'Send request'}
        </button>
        <button type="button" className="btn btn--ghost" onClick={onCancel}>Back</button>
      </div>
    </form>
  )
}
