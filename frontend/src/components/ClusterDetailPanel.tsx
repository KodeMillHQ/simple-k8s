import { useEffect, useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { api, type Cluster, type ClusterHealth } from '../api'
import { envBadgeForName } from '../lib/ui'

type NodeRow = {
  name: string
  ready: boolean
  roles: string
  version: string
  cpu: string
  memory: string
  pods: string
  schedulable: boolean
}

function ClusterSheet({ onClose, children }: { onClose: () => void; children: ReactNode }) {
  return (
    <div className="detail-overlay">
      <button type="button" className="drawer-backdrop" aria-label="Close cluster details" onClick={onClose} />
      <aside className="detail-panel detail-panel--sheet" role="dialog" aria-modal="true" aria-label="Cluster details">
        {children}
      </aside>
    </div>
  )
}

function roleLabel(roles: string) {
  return roles
    .split(',')
    .map((role) => role.trim())
    .filter(Boolean)
    .map((role) => role.split('/').pop() ?? role)
    .join(', ')
}

function explain(err: unknown) {
  const raw = err instanceof Error ? err.message : 'Request failed'
  try {
    const parsed = JSON.parse(raw) as { error?: string }
    if (parsed.error) return parsed.error
  } catch {
    /* response was plain text */
  }
  return raw
}

export default function ClusterDetailPanel({
  cluster,
  active,
  onClose,
  onUse,
}: {
  cluster: Cluster
  active: boolean
  onClose: () => void
  onUse: () => void
}) {
  const [health, setHealth] = useState<ClusterHealth | null>(null)
  const [nodes, setNodes] = useState<NodeRow[]>([])
  const [namespaces, setNamespaces] = useState<string[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  useEffect(() => {
    setLoading(true)
    setError('')
    setHealth(null)
    setNodes([])
    setNamespaces([])
    let cancelled = false
    Promise.all([
      api<ClusterHealth>(`/api/v1/clusters/${cluster.id}/health`),
      api<NodeRow[]>(`/api/v1/clusters/${cluster.id}/nodes`).catch(() => []),
      api<string[]>(`/api/v1/clusters/${cluster.id}/namespaces`).catch(() => []),
    ])
      .then(([h, n, ns]) => {
        if (cancelled) return
        setHealth(h)
        setNodes(Array.isArray(n) ? n : [])
        setNamespaces(Array.isArray(ns) ? ns : [])
      })
      .catch((err) => {
        if (!cancelled) setError(explain(err))
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [cluster.id])

  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.key === 'Escape') onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  const env = envBadgeForName(cluster.name)

  return (
    <ClusterSheet onClose={onClose}>
      <header className="detail-panel-header">
        <div>
          <h2 className="mono">{cluster.name}</h2>
          <p className="subtitle" style={{ margin: '0.25rem 0 0', fontSize: '0.78rem' }}>
            <span className={env.className}>{env.label}</span>
            {active ? ' · In use' : ''}
          </p>
        </div>
        <button type="button" className="btn btn--ghost" onClick={onClose}>
          Close
        </button>
      </header>
      <div className="detail-body">
        {loading && <p className="muted">Loading cluster…</p>}
        {!loading && error && <p className="banner banner--danger">{error}</p>}
        {!loading && health && (
          <p className="banner banner--ok">
            <strong>Reachable.</strong>{' '}
            {health.node_count !== undefined && `${health.ready_nodes}/${health.node_count} nodes ready · `}
            {health.version}
          </p>
        )}
        <dl className="dl-grid">
          <dt>Context</dt>
          <dd className="mono">{cluster.context_name}</dd>
          <dt>Description</dt>
          <dd>{cluster.description || '—'}</dd>
          <dt>Version</dt>
          <dd className="mono">{health?.version ?? '—'}</dd>
          <dt>Nodes</dt>
          <dd>{health?.node_count !== undefined ? `${health.ready_nodes} ready / ${health.node_count}` : '—'}</dd>
          <dt>Namespaces</dt>
          <dd>{health?.namespace_count ?? '—'}</dd>
        </dl>
        {nodes.length > 0 && (
          <>
            <h3 style={{ margin: '16px 0 8px', fontSize: 'var(--text-sm)' }}>Nodes</h3>
            <table className="data" style={{ fontSize: '0.8rem' }}>
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Ready</th>
                  <th>Role</th>
                  <th>CPU</th>
                  <th>Memory</th>
                  <th>Pods</th>
                </tr>
              </thead>
              <tbody>
                {nodes.map((node) => (
                  <tr key={node.name}>
                    <td className="mono">{node.name}</td>
                    <td>{node.ready ? (node.schedulable ? 'Ready' : 'Ready, cordoned') : 'Not ready'}</td>
                    <td>{roleLabel(node.roles)}</td>
                    <td className="mono">{node.cpu}</td>
                    <td className="mono">{node.memory}</td>
                    <td className="mono">{node.pods}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </>
        )}
        {namespaces.length > 0 && (
          <>
            <h3 style={{ margin: '16px 0 8px', fontSize: 'var(--text-sm)' }}>Namespaces</h3>
            <div className="role-chips">
              {namespaces.map((ns) => (
                <span key={ns} className="apply-chip">
                  {ns}
                </span>
              ))}
            </div>
          </>
        )}
      </div>
      <footer className="detail-actions">
        {active ? (
          <span className="badge badge--running">In use</span>
        ) : (
          <button type="button" className="btn btn--primary" onClick={onUse}>
            Use this cluster
          </button>
        )}
        <Link className="btn" to="/workloads" onClick={onUse}>
          Workloads
        </Link>
        <Link className="btn" to="/pods" onClick={onUse}>
          Pods
        </Link>
        <Link className="btn" to="/nodes" onClick={onUse}>
          Nodes
        </Link>
      </footer>
    </ClusterSheet>
  )
}
