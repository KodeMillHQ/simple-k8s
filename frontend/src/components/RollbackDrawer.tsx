import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, errMsg } from '../api'
import { kindResource } from '../lib/mutate'
import ActionDrawer from './ActionDrawer'
import DiffBlock from './DiffBlock'
import Drawer from './Drawer'

type Revision = { revision: number; name: string; age: string; images: string[]; change_cause?: string; current: boolean; diff: string }
type Revisions = { revisions: Revision[]; paused: boolean; managed_by?: { name: string } }

export default function RollbackDrawer({
  clusterId,
  kind,
  namespace,
  name,
  onClose,
  onDone,
}: {
  clusterId: string
  kind: string
  namespace: string
  name: string
  onClose: () => void
  onDone: () => void
}) {
  const [data, setData] = useState<Revisions | null>(null)
  const [picked, setPicked] = useState<number | null>(null)
  const [error, setError] = useState('')

  useEffect(() => {
    setData(null)
    api<Revisions>(`/api/v1/clusters/${clusterId}/workloads/${[kind, namespace, name].map(encodeURIComponent).join('/')}/revisions`)
      .then((d) => {
        setData(d)
        setPicked(d.revisions.find((r) => !r.current)?.revision ?? null)
      })
      .catch((e) => setError(errMsg(e)))
  }, [clusterId, kind, namespace, name])

  const title = `Roll back ${kind}`
  const older = data?.revisions.filter((r) => !r.current) ?? []
  if (!data || data.managed_by || data.paused || older.length === 0) {
    return (
      <Drawer title={title} onClose={onClose}>
        {error && <p className="error" role="alert">{error}</p>}
        {!error && !data && <p className="muted">Loading earlier versions…</p>}
        {data?.managed_by && (
          <>
            <p>
              The application <strong>{data.managed_by.name}</strong> deploys this from Git, so a rollback here would be
              overwritten. Roll back the application instead: open its history and choose an earlier version.
            </p>
            <div className="drawer-actions">
              <Link className="btn btn--primary" to={`/apps/${encodeURIComponent(data.managed_by.name)}`}>Open the application</Link>
            </div>
          </>
        )}
        {data && !data.managed_by && data.paused && <p>This rollout is paused. Resume it before rolling back.</p>}
        {data && !data.managed_by && !data.paused && older.length === 0 && (
          <p>There is no earlier version to go back to. One is kept each time the pod template changes.</p>
        )}
      </Drawer>
    )
  }

  const rev = older.find((r) => r.revision === picked)
  return (
    <ActionDrawer
      clusterId={clusterId}
      title={title}
      confirmLabel={`Roll back to revision ${picked}`}
      doneMessage={`Rolling ${name} back to revision ${picked}`}
      action={rev ? { verb: 'update', resource: kindResource(kind), namespace, kind, name, revision: rev.revision } : null}
      onClose={onClose}
      onDone={onDone}
    >
      <label>
        Go back to
        <select value={picked ?? ''} onChange={(e) => setPicked(Number(e.target.value))}>
          {older.map((r) => (
            <option key={r.revision} value={r.revision}>
              Revision {r.revision} · {r.age} old · {r.images.join(', ')}
            </option>
          ))}
        </select>
      </label>
      {rev?.change_cause && <p className="muted">Recorded reason: {rev.change_cause}</p>}
      {rev && (
        <section aria-label="Changes to the pod template">
          <h3 className="section-label">Changes to the pod template</h3>
          <DiffBlock diff={rev.diff} />
        </section>
      )}
    </ActionDrawer>
  )
}
