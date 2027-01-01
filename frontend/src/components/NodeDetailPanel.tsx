import { useEffect, useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { api } from '../api'
import { useAuth } from '../auth'
import ActionDrawer from './ActionDrawer'
import { podStatusBadge } from '../lib/ui'

type NodeDetail = {
  name: string
  ready: boolean
  schedulable: boolean
  roles: string
  version: string
  os: string
  arch: string
  kernel: string
  runtime: string
  addresses: { type: string; address: string }[]
  capacity: { cpu: string; memory: string; pods: string; ephemeral_storage: string }
  allocatable: { cpu: string; memory: string; pods: string; ephemeral_storage: string }
  conditions: { type: string; status: string; reason: string; message: string }[]
  taints: { key: string; value: string; effect: string }[]
  labels: Record<string, string>
  pods: { namespace: string; name: string; phase: string; ready: string; age: string }[]
}

type Tab = 'overview' | 'pods' | 'conditions'

function NodeSheet({ onClose, children }: { onClose: () => void; children: ReactNode }) {
  return (
    <div className="detail-overlay">
      <button type="button" className="drawer-backdrop" aria-label="Close node details" onClick={onClose} />
      <aside className="detail-panel detail-panel--sheet" role="dialog" aria-modal="true" aria-label="Node details">
        {children}
      </aside>
    </div>
  )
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

export default function NodeDetailPanel({
  clusterId,
  name,
  onClose,
  onChanged,
}: {
  clusterId: string
  name: string
  onClose: () => void
  onChanged?: () => void
}) {
  const { can } = useAuth()
  const [cordonOpen, setCordonOpen] = useState(false)
  const [round, setRound] = useState(0)
  const [node, setNode] = useState<NodeDetail | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [tab, setTab] = useState<Tab>('overview')

  useEffect(() => {
    setLoading(true)
    setError('')
    setNode(null)
    setTab('overview')
    api<NodeDetail>(`/api/v1/clusters/${clusterId}/nodes/${encodeURIComponent(name)}`)
      .then((raw) =>
        setNode({
          ...raw,
          addresses: raw.addresses ?? [],
          conditions: raw.conditions ?? [],
          taints: raw.taints ?? [],
          labels: raw.labels ?? {},
          pods: raw.pods ?? [],
        }),
      )
      .catch((err) => setError(explain(err)))
      .finally(() => setLoading(false))
  }, [clusterId, name, round])

  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.key === 'Escape' && !cordonOpen) onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose, cordonOpen])

  if (loading) {
    return (
      <NodeSheet onClose={onClose}>
        <p className="muted" style={{ padding: '1rem' }}>
          Loading…
        </p>
      </NodeSheet>
    )
  }

  if (error || !node) {
    return (
      <NodeSheet onClose={onClose}>
        <p className="banner banner--danger" style={{ margin: '1rem' }}>
          {error || 'Node not found'}
        </p>
      </NodeSheet>
    )
  }

  const labels = Object.entries(node.labels).sort(([a], [b]) => a.localeCompare(b))
  const status = !node.ready ? 'Not ready' : node.schedulable ? 'Ready' : 'Ready, cordoned'

  return (
    <NodeSheet onClose={onClose}>
      <header className="detail-panel-header">
        <div>
          <h2 className="mono">{node.name}</h2>
          <p className="subtitle" style={{ margin: '0.25rem 0 0', fontSize: '0.78rem' }}>
            {node.roles} · {status}
          </p>
        </div>
        <button type="button" className="btn btn--ghost" onClick={onClose}>
          Close
        </button>
      </header>
      <nav className="detail-tabs" aria-label="Node sections">
        {(['overview', 'pods', 'conditions'] as Tab[]).map((item) => (
          <button
            key={item}
            type="button"
            className={`detail-tab-btn${tab === item ? ' active' : ''}`}
            onClick={() => setTab(item)}
          >
            {item === 'pods' ? `Pods (${node.pods.length})` : item.charAt(0).toUpperCase() + item.slice(1)}
          </button>
        ))}
      </nav>
      <div className="detail-body">
        {tab === 'overview' && (
          <>
            <p className={node.ready ? 'banner banner--ok' : 'banner banner--danger'}>
              <strong>{status}.</strong> {node.version}
              {node.schedulable ? '' : ' This node does not accept new pods.'}
            </p>
            <dl className="dl-grid">
              <dt>Kubelet</dt>
              <dd className="mono">{node.version}</dd>
              <dt>Runtime</dt>
              <dd className="mono">{node.runtime || '—'}</dd>
              <dt>OS</dt>
              <dd>
                {node.os || '—'} · {node.arch || '—'}
              </dd>
              <dt>Kernel</dt>
              <dd className="mono">{node.kernel || '—'}</dd>
              {node.addresses.map((addr) => (
                <span key={`${addr.type}-${addr.address}`} style={{ display: 'contents' }}>
                  <dt>{addr.type}</dt>
                  <dd className="mono">{addr.address}</dd>
                </span>
              ))}
            </dl>
            <h3 style={{ margin: '16px 0 8px', fontSize: 'var(--text-sm)' }}>Capacity</h3>
            <table className="data" style={{ fontSize: '0.8rem' }}>
              <thead>
                <tr>
                  <th>Resource</th>
                  <th>Allocatable</th>
                  <th>Capacity</th>
                </tr>
              </thead>
              <tbody>
                <tr>
                  <td>CPU</td>
                  <td className="mono">{node.allocatable.cpu}</td>
                  <td className="mono">{node.capacity.cpu}</td>
                </tr>
                <tr>
                  <td>Memory</td>
                  <td className="mono">{node.allocatable.memory}</td>
                  <td className="mono">{node.capacity.memory}</td>
                </tr>
                <tr>
                  <td>Pods</td>
                  <td className="mono">{node.allocatable.pods}</td>
                  <td className="mono">{node.capacity.pods}</td>
                </tr>
                <tr>
                  <td>Ephemeral storage</td>
                  <td className="mono">{node.allocatable.ephemeral_storage}</td>
                  <td className="mono">{node.capacity.ephemeral_storage}</td>
                </tr>
              </tbody>
            </table>
            {node.taints.length > 0 && (
              <>
                <p className="muted" style={{ margin: '1rem 0 0.35rem', fontSize: '0.75rem' }}>
                  Taints
                </p>
                <ul style={{ margin: 0, paddingLeft: '1rem', fontSize: '0.82rem' }}>
                  {node.taints.map((taint) => (
                    <li key={`${taint.key}-${taint.effect}`} className="mono">
                      {taint.key}
                      {taint.value ? `=${taint.value}` : ''}:{taint.effect}
                    </li>
                  ))}
                </ul>
              </>
            )}
            {labels.length > 0 && (
              <>
                <p className="muted" style={{ margin: '1rem 0 0.35rem', fontSize: '0.75rem' }}>
                  Labels
                </p>
                <dl className="selector-list">
                  {labels.map(([key, value]) => (
                    <div key={key}>
                      <dt className="mono">{key}</dt>
                      <dd className="mono">{value || '—'}</dd>
                    </div>
                  ))}
                </dl>
              </>
            )}
          </>
        )}
        {tab === 'pods' && (
          node.pods.length === 0 ? (
            <p className="muted">No pods are scheduled on this node.</p>
          ) : (
            <table className="data" style={{ fontSize: '0.8rem' }}>
              <thead>
                <tr>
                  <th>Namespace</th>
                  <th>Name</th>
                  <th>Ready</th>
                  <th>Status</th>
                  <th>Age</th>
                </tr>
              </thead>
              <tbody>
                {node.pods.map((pod) => (
                  <tr key={`${pod.namespace}/${pod.name}`}>
                    <td className="mono">{pod.namespace}</td>
                    <td className="mono">
                      <Link to={`/pods/${encodeURIComponent(pod.namespace)}/${encodeURIComponent(pod.name)}`}>{pod.name}</Link>
                    </td>
                    <td>{pod.ready}</td>
                    <td><span className={podStatusBadge(pod.phase)}>{pod.phase}</span></td>
                    <td>{pod.age}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )
        )}
        {tab === 'conditions' && (
          <ul style={{ margin: 0, paddingLeft: '1rem', fontSize: '0.82rem' }}>
            {node.conditions.map((condition) => (
              <li key={condition.type} style={{ marginBottom: '0.35rem' }}>
                <strong>{condition.type}</strong> — {condition.status}
                {condition.reason && <> ({condition.reason})</>}
                {condition.message && <> — {condition.message}</>}
              </li>
            ))}
          </ul>
        )}
      </div>
      {can('nodes:cordon') && (
        <footer className="detail-actions">
          <button type="button" className="btn" onClick={() => setCordonOpen(true)}>
            {node.schedulable ? 'Cordon' : 'Uncordon'}
          </button>
        </footer>
      )}
      {cordonOpen && (
        <ActionDrawer
          clusterId={clusterId}
          title={node.schedulable ? 'Cordon node' : 'Uncordon node'}
          confirmLabel={node.schedulable ? 'Cordon' : 'Uncordon'}
          doneMessage={node.schedulable ? `${node.name} accepts no new pods` : `${node.name} accepts pods again`}
          action={{ verb: 'update', resource: 'nodes', namespace: '', kind: 'Node', name: node.name, unschedulable: node.schedulable }}
          onClose={() => setCordonOpen(false)}
          onDone={() => {
            setCordonOpen(false)
            setRound((n) => n + 1)
            onChanged?.()
          }}
        />
      )}
    </NodeSheet>
  )
}
