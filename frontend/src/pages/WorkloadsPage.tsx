import { useEffect, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { api, type Workload } from '../api'
import { useAuth } from '../auth'
import PageHeader from '../components/PageHeader'
import ActionDrawer from '../components/ActionDrawer'
import WorkloadDetailPanel from '../components/WorkloadDetailPanel'
import { kindResource } from '../lib/mutate'
import { workloadStatusBadge } from '../lib/ui'
import { useClusters } from '../hooks/useCluster'

type SelectedWorkload = { kind: string; namespace: string; name: string }

export default function WorkloadsPage() {
  const params = useParams()
  const navigate = useNavigate()
  const { can } = useAuth()
  const { selectedId } = useClusters()
  const [ns, setNs] = useState('')
  const [namespaces, setNamespaces] = useState<string[]>([])
  const [lockedNs, setLockedNs] = useState(false)
  const [rows, setRows] = useState<Workload[]>([])
  const [pending, setPending] = useState<Workload | null>(null)
  const [selected, setSelected] = useState<SelectedWorkload | null>(null)
  const [query, setQuery] = useState('')
  // someone who may edit but not delete can still open the dialog and ask for approval
  const mayDelete = can('workloads:delete') || can('workloads:write')

  useEffect(() => {
    if (params.kind && params.namespace && params.name) {
      setSelected({
        kind: decodeURIComponent(params.kind),
        namespace: decodeURIComponent(params.namespace),
        name: decodeURIComponent(params.name),
      })
    }
  }, [params.kind, params.namespace, params.name])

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

  function loadWorkloads() {
    if (!selectedId) return
    const q = ns ? `?namespace=${encodeURIComponent(ns)}` : ''
    api<Workload[]>(`/api/v1/clusters/${selectedId}/workloads${q}`)
      .then((d) => setRows(Array.isArray(d) ? d : []))
      .catch(() => setRows([]))
  }

  useEffect(() => {
    loadWorkloads()
  }, [selectedId, ns])

  function openWorkload(w: Workload) {
    setSelected({ kind: w.kind, namespace: w.namespace, name: w.name })
    navigate(
      `/workloads/${encodeURIComponent(w.kind)}/${encodeURIComponent(w.namespace)}/${encodeURIComponent(w.name)}`,
      { replace: true },
    )
  }

  function closePanel() {
    setSelected(null)
    navigate('/workloads', { replace: true })
  }

  return (
    <>
      <PageHeader
        title="Workloads"
        subtitle="Open a row for replicas, child pods, and events. Delete stays on the row and asks for the name."
        actions={
          <>
            <select value={ns} onChange={(e) => setNs(e.target.value)} aria-label="Namespace">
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
              placeholder="Filter name or kind"
              aria-label="Filter workloads"
            />
            <button type="button" className="btn" onClick={loadWorkloads}>
              Refresh
            </button>
          </>
        }
      />

      <div className="pods-layout pods-layout--list">
        <div className="pods-list">
          <div className="table-wrap">
            <table className="data" aria-label="Workloads">
              <thead>
                <tr>
                  <th scope="col">Namespace</th>
                  <th scope="col">Kind</th>
                  <th scope="col">Name</th>
                  <th scope="col">Ready</th>
                  <th scope="col">Status</th>
                  <th scope="col">Age</th>
                  {mayDelete && <th scope="col" />}
                </tr>
              </thead>
              <tbody>
                {rows
                  .filter((w) => `${w.kind} ${w.namespace} ${w.name}`.toLowerCase().includes(query.toLowerCase()))
                  .map((w) => {
                  const sel =
                    selected?.kind === w.kind && selected?.namespace === w.namespace && selected?.name === w.name
                  return (
                    <tr
                      key={`${w.namespace}/${w.kind}/${w.name}`}
                      className={sel ? 'selected' : ''}
                      onClick={() => openWorkload(w)}
                      aria-selected={sel}
                      style={{ cursor: 'pointer' }}
                    >
                      <td className="mono">{w.namespace}</td>
                      <td>{w.kind}</td>
                      <td className="mono">{w.name}</td>
                      <td>{w.ready}</td>
                      <td>
                        <span className={workloadStatusBadge(w.status)}>{w.status}</span>
                      </td>
                      <td>{w.age}</td>
                      {mayDelete && (
                        <td>
                          <button
                            type="button"
                            className="btn btn--danger-ghost"
                            style={{ fontSize: '0.72rem' }}
                            onClick={(e) => {
                              e.stopPropagation()
                              setPending(w)
                            }}
                          >
                            Delete
                          </button>
                        </td>
                      )}
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        </div>
      </div>

      {selected && selectedId && (
        <WorkloadDetailPanel
          clusterId={selectedId}
          kind={selected.kind}
          namespace={selected.namespace}
          name={selected.name}
          onClose={closePanel}
        />
      )}

      {pending && selectedId && (
        <ActionDrawer
          clusterId={selectedId}
          title={`Delete ${pending.kind}`}
          confirmLabel="Delete"
          doneMessage={`Deleting ${pending.name}`}
          typeName
          action={{ verb: 'delete', resource: kindResource(pending.kind), namespace: pending.namespace, kind: pending.kind, name: pending.name }}
          onClose={() => setPending(null)}
          onDone={() => {
            setPending(null)
            loadWorkloads()
            if (
              selected &&
              pending.namespace === selected.namespace &&
              pending.name === selected.name &&
              pending.kind === selected.kind
            ) {
              closePanel()
            }
          }}
        />
      )}
    </>
  )
}