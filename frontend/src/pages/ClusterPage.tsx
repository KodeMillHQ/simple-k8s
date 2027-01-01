import { FormEvent, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, type Cluster, type ClusterHealth } from '../api'
import { useAuth } from '../auth'
import AttentionPanel from '../components/AttentionPanel'
import ClusterDetailPanel from '../components/ClusterDetailPanel'
import Drawer from '../components/Drawer'
import EmptyState from '../components/EmptyState'
import PageHeader from '../components/PageHeader'
import { envBadgeForName } from '../lib/ui'
import { useClusters } from '../hooks/useCluster'

type RowStatus = { connected: boolean; version: string }

export default function ClusterPage() {
  const { can } = useAuth()
  const { clusters, selectedId, select, setClusters, refresh } = useClusters()
  const [health, setHealth] = useState<ClusterHealth | null>(null)
  const [rowStatus, setRowStatus] = useState<Record<string, RowStatus>>({})
  const [showRegister, setShowRegister] = useState(false)
  const [openId, setOpenId] = useState<string | null>(null)
  const [contexts, setContexts] = useState<string[]>([])
  const [form, setForm] = useState({ name: '', context_name: '', description: '' })

  useEffect(() => {
    api<string[]>('/api/v1/kubecontexts').then((d) => setContexts(Array.isArray(d) ? d : [])).catch(() => [])
  }, [])

  useEffect(() => {
    if (!selectedId) return
    api<ClusterHealth>(`/api/v1/clusters/${selectedId}/health`).then(setHealth).catch(() => setHealth(null))
  }, [selectedId])

  useEffect(() => {
    clusters.forEach((c) => {
      api<ClusterHealth>(`/api/v1/clusters/${c.id}/health`)
        .then((h) => setRowStatus((prev) => ({ ...prev, [c.id]: { connected: true, version: h.version } })))
        .catch(() => setRowStatus((prev) => ({ ...prev, [c.id]: { connected: false, version: '—' } })))
    })
  }, [clusters])

  const activeCluster = clusters.find((c) => c.id === selectedId)
  const openCluster = clusters.find((c) => c.id === openId) ?? null
  const prodCount = clusters.filter((c) => envBadgeForName(c.name).label === 'Prod').length
  const stagingCount = clusters.length - prodCount

  async function register(e: FormEvent) {
    e.preventDefault()
    const c = await api<Cluster>('/api/v1/clusters', { method: 'POST', body: JSON.stringify(form) })
    setClusters([...clusters, c])
    select(c.id)
    setForm({ name: '', context_name: '', description: '' })
    setShowRegister(false)
    refresh()
  }

  return (
    <>
      <PageHeader
        title="Overview"
        subtitle="What needs attention in the cluster chosen in the top bar, then your clusters."
        actions={
          <>
            <Link to="/settings" className="btn">
              Reload contexts
            </Link>
            {can('clusters:manage') && (
              <button type="button" className="btn btn--primary" onClick={() => setShowRegister((v) => !v)}>
                Register cluster
              </button>
            )}
          </>
        }
      />

      {activeCluster && can('workloads:read') && <AttentionPanel clusterId={activeCluster.id} clusterName={activeCluster.name} />}

      <nav className="task-grid" aria-label="Common tasks">
        <Link className="task-card" to="/workloads">
          <strong>Check a workload</strong>
          <span>Deployments and StatefulSets, with replicas, pods, and events in the side panel.</span>
        </Link>
        <Link className="task-card" to="/pods">
          <strong>Inspect a pod</strong>
          <span>Ready state, containers, and the last event without leaving the list.</span>
        </Link>
        <Link className="task-card" to="/nodes">
          <strong>See node capacity</strong>
          <span>Ready, schedulable, CPU, memory, and how many pods each node can hold.</span>
        </Link>
        {can('workloads:write') && (
          <Link className="task-card" to="/yaml">
            <strong>Change the cluster</strong>
            <span>Preview the diff and the safety policy, then apply. Deletes stay behind a typed name.</span>
          </Link>
        )}
      </nav>

      <div className="card-grid" aria-label="Summary metrics">
        <article className="stat-card stat-card--ok">
          <span className="label">Registered</span>
          <div className="value">{clusters.length}</div>
          <p className="meta">
            {prodCount} prod · {stagingCount} staging
          </p>
        </article>
        <article className="stat-card">
          <span className="label">Nodes ready</span>
          <div className="value">{health?.node_count !== undefined ? `${health.ready_nodes}/${health.node_count}` : '—'}</div>
          <p className="meta">{health?.version ?? 'Select active cluster'}</p>
        </article>
        <article className="stat-card">
          <span className="label">Namespaces</span>
          <div className="value">{health?.namespace_count ?? '—'}</div>
          <p className="meta">Active cluster scope</p>
        </article>
        <article className="stat-card">
          <span className="label">Contexts in kubeconfig</span>
          <div className="value">{contexts.length}</div>
          <p className="meta">
            <Link to="/settings">Settings → Cluster access</Link>
          </p>
        </article>
      </div>

      <div className="panel panel--flush">
        <header className="panel-header">
          <span>Registered clusters</span>
          <span className="mono" style={{ fontSize: '0.75rem', color: 'var(--text-tertiary)' }}>
            Open a row for cluster details
          </span>
        </header>
        <div className="table-wrap">
          <table className="data">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Environment</th>
                <th scope="col">Context</th>
                <th scope="col">Status</th>
                <th scope="col">Version</th>
              </tr>
            </thead>
            <tbody>
              {clusters.length === 0 && (
                <tr>
                  <td colSpan={5}>
                    <EmptyState
                      title="No clusters yet"
                      body="Register a kubeconfig context so workloads, pods, and nodes have somewhere to load from."
                      action={
                        <Link to="/settings" className="btn btn--primary">
                          Open cluster access
                        </Link>
                      }
                    />
                  </td>
                </tr>
              )}
              {clusters.map((c) => {
                const env = envBadgeForName(c.name)
                const st = rowStatus[c.id]
                return (
                  <tr
                    key={c.id}
                    className={c.id === openId ? 'selected' : ''}
                    onClick={() => setOpenId(c.id)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' || e.key === ' ') {
                        e.preventDefault()
                        setOpenId(c.id)
                      }
                    }}
                    tabIndex={0}
                    aria-selected={c.id === openId}
                    style={{ cursor: 'pointer' }}
                  >
                    <td className="mono">
                      {c.name}
                      {c.id === selectedId && <span className="badge badge--running" style={{ marginLeft: 8 }}>In use</span>}
                    </td>
                    <td>
                      <span className={env.className}>{env.label}</span>
                    </td>
                    <td className="mono">{c.context_name}</td>
                    <td>
                      {st ? (
                        <span className={st.connected ? 'badge badge--running' : 'badge badge--pending'}>
                          {st.connected ? 'Connected' : 'Unreachable'}
                        </span>
                      ) : (
                        '…'
                      )}
                    </td>
                    <td className="mono">{st?.version ?? '—'}</td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      </div>

      {openCluster && (
        <ClusterDetailPanel
          cluster={openCluster}
          active={openCluster.id === selectedId}
          onClose={() => setOpenId(null)}
          onUse={() => select(openCluster.id)}
        />
      )}

      {showRegister && can('clusters:manage') && (
        <Drawer title="Register cluster" onClose={() => setShowRegister(false)}>
          <form onSubmit={register}>
            <label>
              Display name
              <input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} required />
            </label>
            <label>
              Kube context
              <select
                value={form.context_name}
                onChange={(e) => setForm({ ...form, context_name: e.target.value })}
                required
              >
                <option value="">Select…</option>
                {contexts.map((ctx) => (
                  <option key={ctx} value={ctx}>
                    {ctx}
                  </option>
                ))}
              </select>
            </label>
            <label>
              Description
              <input
                value={form.description}
                onChange={(e) => setForm({ ...form, description: e.target.value })}
              />
            </label>
            <div className="drawer-actions">
              <button type="submit" className="btn btn--primary">
                Save
              </button>
              <button type="button" className="btn" onClick={() => setShowRegister(false)}>
                Cancel
              </button>
            </div>
          </form>
        </Drawer>
      )}
    </>
  )
}