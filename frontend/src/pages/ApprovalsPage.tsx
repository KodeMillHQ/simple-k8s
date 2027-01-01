import { useCallback, useEffect, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { api, errMsg } from '../api'
import DiffBlock from '../components/DiffBlock'
import Drawer from '../components/Drawer'
import EmptyState from '../components/EmptyState'
import ImpactList from '../components/ImpactList'
import PageHeader from '../components/PageHeader'
import PlannedDocument, { isBlocked, type PlannedDoc } from '../components/PlannedDocument'
import { useToast } from '../components/Toast'
import { changeBadge, changesEvent, type ChangeRequest } from '../lib/changes'
import type { Impact } from '../lib/mutate'

type Preview = {
  decision?: { allowed: boolean; reason?: string }
  impact?: Impact[]
  diff?: string
  documents?: PlannedDoc[]
}

export default function ApprovalsPage() {
  const { id } = useParams()
  const navigate = useNavigate()
  const [rows, setRows] = useState<ChangeRequest[] | null>(null)
  const [error, setError] = useState('')

  const load = useCallback(() => {
    setError('')
    api<ChangeRequest[]>('/api/v1/changes')
      .then((d) => setRows(d ?? []))
      .catch((e) => setError(errMsg(e)))
  }, [])
  useEffect(load, [load])

  const close = useCallback(() => navigate('/approvals', { replace: true }), [navigate])
  const open = (change: ChangeRequest) => navigate(`/approvals/${change.id}`)

  return (
    <>
      <PageHeader
        title="Approvals"
        subtitle="Changes someone asked another person to make. Nothing runs until it is approved."
        actions={<button type="button" className="btn" onClick={load}>Refresh</button>}
      />
      {error && <p className="alert alert--danger" role="alert">{error}</p>}
      <div className="panel panel--flush">
        <div className="table-wrap">
          <table className="data" aria-label="Change requests">
            <thead>
              <tr>
                <th scope="col">Change</th>
                <th scope="col">Cluster</th>
                <th scope="col">Asked by</th>
                <th scope="col">When</th>
                <th scope="col">Status</th>
              </tr>
            </thead>
            <tbody>
              {rows === null && !error && <tr><td colSpan={5} className="muted">Loading…</td></tr>}
              {rows?.length === 0 && (
                <tr>
                  <td colSpan={5}>
                    <EmptyState
                      title="No requests"
                      body="When a change is blocked for you, or you want a second pair of eyes, choose “Ask for approval” and it appears here."
                    />
                  </td>
                </tr>
              )}
              {rows?.map((c) => (
                <tr
                  key={c.id}
                  className={c.id === id ? 'selected' : ''}
                  style={{ cursor: 'pointer' }}
                  tabIndex={0}
                  aria-selected={c.id === id}
                  onClick={() => open(c)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' || e.key === ' ') {
                      e.preventDefault()
                      open(c)
                    }
                  }}
                >
                  <td>{c.title}</td>
                  <td>{c.cluster}</td>
                  <td>{c.mine ? 'You' : c.requester}</td>
                  <td>{new Date(c.created_at).toLocaleString()}</td>
                  <td>
                    <span className={changeBadge(c.status.state)}>{c.can_approve ? 'Needs your decision' : c.status.state}</span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
      {id && <ChangeDrawer key={id} id={id} onClose={close} onChanged={load} />}
    </>
  )
}

function ChangeDrawer({ id, onClose, onChanged }: { id: string; onClose: () => void; onChanged: () => void }) {
  const toast = useToast()
  const [change, setChange] = useState<ChangeRequest | null>(null)
  const [preview, setPreview] = useState<Preview | null>(null)
  const [previewError, setPreviewError] = useState('')
  const [comment, setComment] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    api<ChangeRequest>(`/api/v1/changes/${id}`)
      .then((c) => {
        setChange(c)
        if (!c.can_approve) return
        return api<Preview>(`/api/v1/changes/${id}/preview`)
          .then(setPreview)
          .catch((e) => setPreviewError(errMsg(e)))
      })
      .catch((e) => setError(errMsg(e)))
  }, [id])

  async function decide(action: 'approve' | 'reject' | 'cancel') {
    if (!change) return
    setBusy(true)
    setError('')
    try {
      const next = await api<ChangeRequest>(`/api/v1/changes/${id}/${action}`, {
        method: 'POST',
        body: JSON.stringify({ digest: change.digest, comment }),
      })
      setChange(next)
      onChanged()
      window.dispatchEvent(new Event(changesEvent))
      if (next.status.state === 'Failed') toast.error('The change failed', next.status.result)
      else toast.success({ approve: 'Approved and applied', reject: 'Request rejected', cancel: 'Request cancelled' }[action])
    } catch (e) {
      setError(errMsg(e))
    } finally {
      setBusy(false)
    }
  }

  const docs = preview?.documents ?? []
  const refused = preview?.decision?.allowed === false ? preview.decision.reason || 'Blocked by a safety policy' : ''
  const ready = Boolean(preview) && !refused && !docs.some(isBlocked)

  return (
    <Drawer title={change?.title ?? 'Request'} onClose={onClose}>
      {!change && !error && <p className="muted">Loading…</p>}
      {change && (
        <div className="stack">
          <p>
            <span className={changeBadge(change.status.state)}>{change.status.state}</span>{' '}
            <span className="muted">
              {change.mine ? 'You' : change.requester} asked on {new Date(change.created_at).toLocaleString()} · {change.cluster}
            </span>
          </p>
          <blockquote className="reason">{change.reason}</blockquote>
          {change.status.decided_by && (
            <p>
              {change.status.state} by {change.status.decided_by}
              {change.status.comment && <>: “{change.status.comment}”</>}
            </p>
          )}
          {change.status.result && change.status.state === 'Failed' && <p className="banner banner--danger">{change.status.result}</p>}
          {change.status.state === 'Pending' && !change.can_approve && (
            <p className="banner banner--warning">
              {change.mine ? 'Waiting for someone else to approve it.' : 'You cannot decide on this request.'} It expires 7 days after it was made.
            </p>
          )}

          {change.can_approve && (
            <div aria-live="polite" className="stack">
              {!preview && !previewError && <p className="muted">Checking what this would do now…</p>}
              {previewError && <p className="banner banner--danger"><strong>It cannot run now.</strong> {previewError}</p>}
              {refused && <p className="banner banner--danger"><strong>Not allowed for you either.</strong> {refused}</p>}
              {preview?.impact && <ImpactList items={preview.impact} />}
              {preview?.diff && <DiffBlock diff={preview.diff} />}
              {docs.map((d) => <PlannedDocument key={d.index} doc={d} />)}
            </div>
          )}
          {change.yaml && (
            <details>
              <summary>Manifest as sent</summary>
              <pre className="diff">{change.yaml}</pre>
            </details>
          )}

          {change.can_approve && (
            <>
              <label>
                Comment (needed to reject)
                <textarea rows={3} maxLength={1000} value={comment} onChange={(e) => setComment(e.target.value)} />
              </label>
              <p className="hint">Approving runs the change now, with your access. The audit log names you both.</p>
              <div className="drawer-actions">
                <button type="button" className="btn btn--primary" disabled={busy || !ready} onClick={() => decide('approve')}>
                  {busy ? 'Working…' : 'Approve and run'}
                </button>
                <button type="button" className="btn" disabled={busy || !comment.trim()} onClick={() => decide('reject')}>
                  Reject
                </button>
              </div>
            </>
          )}
          {change.mine && change.status.state === 'Pending' && (
            <div className="drawer-actions">
              <button type="button" className="btn" disabled={busy} onClick={() => decide('cancel')}>Cancel request</button>
            </div>
          )}
        </div>
      )}
      {error && <p className="error" role="alert">{error}</p>}
    </Drawer>
  )
}
