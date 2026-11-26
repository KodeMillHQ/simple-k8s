import { useEffect, useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { api } from '../api'
import Drawer from './Drawer'
import { kindResource, runMutate } from '../lib/mutate'
import { workloadStatusBadge } from '../lib/ui'

type WorkloadDetail = {
  namespace: string
  kind: string
  name: string
  ready: string
  status: string
  age: string
  replicas_desired: number
  replicas_ready: number
  replicas_updated: number
  replicas_available: number
  replicas_unavailable: number
  strategy: string
  selector_labels: Record<string, string>
  containers: { name: string; image: string }[]
  conditions: { type: string; status: string; reason: string; message: string }[]
  pods: { name: string; phase: string; ready: string; node: string }[]
  events: { type: string; reason: string; message: string; count: number; last_seen: string }[]
  related: { kind: string; name: string; note?: string; ready_endpoints?: number; endpoint_pods?: string[] }[]
  rollout?: {
    state: string
    summary: string
    revisions: { name: string; revision?: string; replicas: number; ready: number; current: boolean }[]
  }
}

type Tab = 'overview' | 'pods' | 'events'

function rolloutBanner(state: string) {
  if (state === 'Stuck') return 'banner banner--danger'
  if (state === 'Progressing') return 'banner banner--warning'
  return 'banner banner--ok'
}

function WorkloadSheet({ onClose, children }: { onClose: () => void; children: ReactNode }) {
  return (
    <div className="detail-overlay">
      <button type="button" className="drawer-backdrop" aria-label="Close workload details" onClick={onClose} />
      <aside className="detail-panel detail-panel--sheet" role="dialog" aria-modal="true" aria-label="Workload details">
        {children}
      </aside>
    </div>
  )
}

export default function WorkloadDetailPanel({
  clusterId,
  kind,
  namespace,
  name,
  onClose,
}: {
  clusterId: string
  kind: string
  namespace: string
  name: string
  onClose: () => void
}) {
  const [wl, setWl] = useState<WorkloadDetail | null>(null)
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState('')
  const [tab, setTab] = useState<Tab>('overview')
  const [scaleOpen, setScaleOpen] = useState(false)
  const [replicas, setReplicas] = useState('1')
  const [actionError, setActionError] = useState('')
  const [actionMessage, setActionMessage] = useState('')

  useEffect(() => {
    setLoading(true)
    setLoadError('')
    setWl(null)
    setTab('overview')
    const path = `/api/v1/clusters/${clusterId}/workloads/${encodeURIComponent(kind)}/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}`
    api<WorkloadDetail>(path)
      .then((raw) => {
        setWl({
          ...raw,
          containers: raw.containers ?? [],
          conditions: raw.conditions ?? [],
          pods: raw.pods ?? [],
          events: raw.events ?? [],
          related: raw.related ?? [],
          selector_labels: raw.selector_labels ?? {},
          rollout: raw.rollout
            ? { ...raw.rollout, revisions: raw.rollout.revisions ?? [] }
            : undefined,
        })
        setReplicas(String(raw.replicas_desired ?? 1))
      })
      .catch((e) => setLoadError(e instanceof Error ? e.message : 'Failed to load workload'))
      .finally(() => setLoading(false))
  }, [clusterId, kind, namespace, name])

  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.key !== 'Escape' || scaleOpen) return
      onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose, scaleOpen])

  if (loading) {
    return (
      <WorkloadSheet onClose={onClose}>
        <p className="muted" style={{ padding: '1rem' }}>
          Loading…
        </p>
      </WorkloadSheet>
    )
  }

  if (loadError || !wl) {
    return (
      <WorkloadSheet onClose={onClose}>
        <p className="banner banner--danger" style={{ margin: '1rem' }}>
          {loadError || 'Workload not found'}
        </p>
      </WorkloadSheet>
    )
  }

  const events = wl.events
  const pods = wl.pods
  const containers = wl.containers
  const selectorEntries = Object.entries(wl.selector_labels)
  const lastEvent = events[0]

  return (
    <WorkloadSheet onClose={onClose}>
      <header className="detail-panel-header">
        <div>
          <h2 className="mono">{wl.name}</h2>
          <p className="subtitle" style={{ margin: '0.25rem 0 0', fontSize: '0.78rem' }}>
            {wl.kind} · {wl.namespace} ·{' '}
            <span className={workloadStatusBadge(wl.status)} style={{ padding: '0.1rem 0.35rem', fontSize: '0.72rem' }}>
              {wl.status}
            </span>
          </p>
        </div>
        <button type="button" className="btn btn--ghost" onClick={onClose}>
          Close
        </button>
      </header>

      <nav className="detail-tabs" aria-label="Detail sections">
        {(['overview', 'pods', 'events'] as Tab[]).map((t) => (
          <button
            key={t}
            type="button"
            className={`detail-tab-btn${tab === t ? ' active' : ''}`}
            onClick={() => setTab(t)}
          >
            {t.charAt(0).toUpperCase() + t.slice(1)}
          </button>
        ))}
      </nav>

      <div className="detail-body">
        {tab === 'overview' && (
          <>
            {wl.rollout && (
              <>
                <p className={rolloutBanner(wl.rollout.state)}>
                  <strong>{wl.rollout.state}.</strong> {wl.rollout.summary}
                </p>
                {wl.rollout.revisions.length > 0 && (
                  <table className="data" style={{ fontSize: '0.8rem', marginBottom: 12 }}>
                    <thead>
                      <tr>
                        <th>Revision</th>
                        <th>Replicas</th>
                        <th>Ready</th>
                      </tr>
                    </thead>
                    <tbody>
                      {wl.rollout.revisions.map((rev) => (
                        <tr key={`${rev.name}-${rev.revision ?? ''}`}>
                          <td className="mono">
                            {rev.revision ? `${rev.revision} · ` : ''}
                            {rev.name}
                            {rev.current ? ' · current' : ''}
                          </td>
                          <td>{rev.replicas}</td>
                          <td>{rev.ready < 0 ? '—' : rev.ready}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                )}
              </>
            )}
            <dl className="dl-grid">
              <dt>Ready</dt>
              <dd>{wl.ready}</dd>
              <dt>Replicas</dt>
              <dd>
                {wl.replicas_ready} ready / {wl.replicas_desired} desired
                {wl.kind === 'Deployment' && (
                  <>
                    {' '}
                    · {wl.replicas_updated} updated · {wl.replicas_available} available
                    {wl.replicas_unavailable > 0 && <> · {wl.replicas_unavailable} unavailable</>}
                  </>
                )}
              </dd>
              <dt>Strategy</dt>
              <dd>{wl.strategy || '—'}</dd>
              <dt>Age</dt>
              <dd>{wl.age}</dd>
              {lastEvent && (
                <>
                  <dt>Last event</dt>
                  <dd>
                    {lastEvent.reason} — {lastEvent.message}
                  </dd>
                </>
              )}
            </dl>
            {selectorEntries.length > 0 && (
              <>
                <p className="muted" style={{ margin: '1rem 0 0.35rem', fontSize: '0.75rem' }}>
                  Selector
                </p>
                <dl className="selector-list">
                  {selectorEntries.map(([k, v]) => (
                    <div key={k}>
                      <dt className="mono">{k}</dt>
                      <dd className="mono">{v}</dd>
                    </div>
                  ))}
                </dl>
              </>
            )}
            {wl.conditions.length > 0 && (
              <>
                <p className="muted" style={{ margin: '1rem 0 0.35rem', fontSize: '0.75rem' }}>
                  Conditions
                </p>
                <ul style={{ margin: 0, paddingLeft: '1rem', fontSize: '0.82rem' }}>
                  {wl.conditions.map((c) => (
                    <li key={c.type} style={{ marginBottom: '0.35rem' }}>
                      <strong>{c.type}</strong> — {c.status}
                      {c.reason && <> ({c.reason})</>}
                      {c.message && <> — {c.message}</>}
                    </li>
                  ))}
                </ul>
              </>
            )}
            {(wl.related ?? []).length > 0 && (
              <>
                <p className="muted" style={{ margin: '1rem 0 0.35rem', fontSize: '0.75rem' }}>
                  Traffic and config
                </p>
                <ul style={{ margin: 0, paddingLeft: '1rem', fontSize: '0.82rem' }}>
                  {wl.related.map((item) => (
                    <li key={`${item.kind}/${item.name}`}>
                      <strong>{item.kind}</strong> <span className="mono">{item.name}</span>
                      {item.note ? ` — ${item.note}` : ''}
                      {item.kind === 'Service' && item.ready_endpoints != null && (
                        <>
                          {' — '}
                          <span className={item.ready_endpoints === 0 ? 'error' : undefined}>
                            {item.ready_endpoints === 0
                              ? '0 ready endpoints'
                              : `${item.ready_endpoints} ready`}
                          </span>
                          {item.endpoint_pods && item.endpoint_pods.length > 0 && (
                            <span className="mono"> · {item.endpoint_pods.join(', ')}</span>
                          )}
                        </>
                      )}
                    </li>
                  ))}
                </ul>
              </>
            )}
            {containers.length > 0 && (
              <>
                <p className="muted" style={{ margin: '1rem 0 0.35rem', fontSize: '0.75rem' }}>
                  Pod template containers
                </p>
                <table className="data" style={{ fontSize: '0.8rem' }}>
                  <thead>
                    <tr>
                      <th>Name</th>
                      <th>Image</th>
                    </tr>
                  </thead>
                  <tbody>
                    {containers.map((c) => (
                      <tr key={c.name}>
                        <td className="mono">{c.name}</td>
                        <td className="mono">{c.image}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </>
            )}
          </>
        )}
        {tab === 'pods' &&
          (pods.length === 0 ? (
            <p className="muted">No pods match this workload&apos;s selector.</p>
          ) : (
            <table className="data" style={{ fontSize: '0.8rem' }}>
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Phase</th>
                  <th>Ready</th>
                  <th>Node</th>
                </tr>
              </thead>
              <tbody>
                {pods.map((p) => (
                  <tr key={p.name}>
                    <td className="mono">
                      <Link to={`/pods/${encodeURIComponent(namespace)}/${encodeURIComponent(p.name)}`}>{p.name}</Link>
                    </td>
                    <td>{p.phase}</td>
                    <td>{p.ready}</td>
                    <td className="mono">{p.node || '—'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          ))}
        {tab === 'events' &&
          (events.length === 0 ? (
            <p className="muted">No recent events.</p>
          ) : (
            <ul style={{ margin: 0, paddingLeft: '1rem' }}>
              {events.map((e, i) => (
                <li key={i} style={{ marginBottom: '0.5rem' }}>
                  <strong>{e.reason}</strong> ({e.type}) — {e.message}
                </li>
              ))}
            </ul>
          ))}
      </div>

      <footer className="detail-actions">
        {['Deployment', 'StatefulSet', 'DaemonSet'].includes(wl.kind) && (
          <button
            type="button"
            className="btn"
            onClick={() => {
              setActionError('')
              setActionMessage('')
              runMutate(clusterId, {
                verb: 'update',
                resource: kindResource(wl.kind),
                namespace,
                kind: wl.kind,
                name: wl.name,
                restart: true,
              })
                .then(() => setActionMessage('Rollout restart sent.'))
                .catch((e) => setActionError(e instanceof Error ? e.message : 'Restart failed'))
            }}
          >
            Restart rollout
          </button>
        )}
        {['Deployment', 'StatefulSet'].includes(wl.kind) && (
          <button type="button" className="btn btn--primary" onClick={() => setScaleOpen(true)}>
            Scale
          </button>
        )}
        <button type="button" className="btn btn--ghost" onClick={() => navigator.clipboard.writeText(wl.name)}>
          Copy name
        </button>
        {actionMessage && <p className="ok">{actionMessage}</p>}
        {actionError && <p className="error">{actionError}</p>}
      </footer>
      {scaleOpen && (
        <Drawer title={`Scale ${wl.kind}`} onClose={() => setScaleOpen(false)}>
          <form
            onSubmit={(e) => {
              e.preventDefault()
              setActionError('')
              runMutate(clusterId, {
                verb: 'update',
                resource: kindResource(wl.kind),
                namespace,
                kind: wl.kind,
                name: wl.name,
                replicas: Number(replicas),
              })
                .then(() => {
                  setActionMessage(`Scaled to ${replicas}.`)
                  setScaleOpen(false)
                })
                .catch((err) => setActionError(err instanceof Error ? err.message : 'Scale failed'))
            }}
          >
            <label>
              Replicas
              <input type="number" min={0} max={1000} value={replicas} onChange={(e) => setReplicas(e.target.value)} />
            </label>
            <p className="hint">Policy may require confirmation before the scale is sent.</p>
            {actionError && <p className="error">{actionError}</p>}
            <div className="drawer-actions">
              <button type="submit" className="btn btn--primary">
                Scale
              </button>
            </div>
          </form>
        </Drawer>
      )}
    </WorkloadSheet>
  )
}