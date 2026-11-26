import { useEffect, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { Link } from 'react-router-dom'
import { api } from '../api'
import PodDetailPanel from '../components/PodDetailPanel'
import PageHeader from '../components/PageHeader'
import { podStatusBadge } from '../lib/ui'
import { useClusters } from '../hooks/useCluster'

export type PodSummary = {
  namespace: string
  name: string
  status: string
  ready: string
  restarts: number
  node: string
  pod_ip: string
  owner: string
  age: string
}

export default function PodsPage() {
  const params = useParams()
  const navigate = useNavigate()
  const { selectedId } = useClusters()
  const [ns, setNs] = useState('')
  const [namespaces, setNamespaces] = useState<string[]>([])
  const [lockedNs, setLockedNs] = useState(false)
  const [rows, setRows] = useState<PodSummary[]>([])
  const [error, setError] = useState('')
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState<{ namespace: string; name: string } | null>(null)

  useEffect(() => {
    if (params.namespace && params.name) {
      setSelected({ namespace: decodeURIComponent(params.namespace), name: decodeURIComponent(params.name) })
    }
  }, [params.namespace, params.name])

  useEffect(() => {
    if (!selectedId) return
    api<{ allowed_namespaces: string[] }>(`/api/v1/clusters/${selectedId}/scope`)
      .then((scope) => {
        const allowed = scope.allowed_namespaces ?? []
        if (allowed.length) {
          setLockedNs(true)
          setNamespaces(allowed)
          setNs(allowed[0])
          return
        }
        setLockedNs(false)
        setNs('')
        return api<string[]>(`/api/v1/clusters/${selectedId}/namespaces`).then((d) => setNamespaces(Array.isArray(d) ? d : []))
      })
      .catch(() => setNamespaces([]))
  }, [selectedId])

  function loadPods() {
    if (!selectedId) return
    setError('')
    const q = ns ? `?namespace=${encodeURIComponent(ns)}` : ''
    api<PodSummary[]>(`/api/v1/clusters/${selectedId}/pods${q}`)
      .then((data) => setRows(Array.isArray(data) ? data : []))
      .catch((e) => {
        setRows([])
        setError(e instanceof Error ? e.message : 'Failed to list pods')
      })
  }

  useEffect(() => {
    loadPods()
  }, [selectedId, ns])

  function openPod(p: PodSummary) {
    setSelected({ namespace: p.namespace, name: p.name })
    navigate(`/pods/${encodeURIComponent(p.namespace)}/${encodeURIComponent(p.name)}`, { replace: true })
  }

  function closePanel() {
    setSelected(null)
    navigate('/pods', { replace: true })
  }

  return (
    <>
      <PageHeader
        title="Pods"
        subtitle="Open a row for containers, the previous exit reason, and logs."
        actions={
          <>
            <Link to="/yaml" className="btn">
              Apply YAML
            </Link>
            <select value={ns} onChange={(e) => setNs(e.target.value)} aria-label="Namespace filter">
              {!lockedNs && <option value="">All namespaces</option>}
              {namespaces.map((n) => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
            <input
              className="search-field"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Filter name or namespace"
              aria-label="Filter pods"
            />
            <button type="button" className="btn" onClick={loadPods}>
              Refresh
            </button>
          </>
        }
      />

      {error && <p className="error panel">{error}</p>}

      <div className="pods-layout pods-layout--list">
        <div className="pods-list">
          <div className="table-wrap">
            <table className="data" aria-label="Pods">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Namespace</th>
                  <th>Status</th>
                  <th>Ready</th>
                  <th>Restarts</th>
                  <th>Node</th>
                </tr>
              </thead>
              <tbody>
                {rows.filter((p) => `${p.namespace}/${p.name}`.toLowerCase().includes(query.toLowerCase())).map((p) => {
                  const sel = selected?.namespace === p.namespace && selected?.name === p.name
                  return (
                    <tr
                      key={`${p.namespace}/${p.name}`}
                      className={sel ? 'selected' : ''}
                      onClick={() => openPod(p)}
                      aria-selected={sel}
                    >
                      <td className="mono">{p.name}</td>
                      <td>{p.namespace}</td>
                      <td>
                        <span className={podStatusBadge(p.status)}>{p.status}</span>
                      </td>
                      <td>{p.ready}</td>
                      <td>{p.restarts}</td>
                      <td className="mono">{p.node || '—'}</td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        </div>

      </div>
      {selected && selectedId && (
        <PodDetailPanel
          clusterId={selectedId}
          namespace={selected.namespace}
          name={selected.name}
          onClose={closePanel}
        />
      )}
    </>
  )
}