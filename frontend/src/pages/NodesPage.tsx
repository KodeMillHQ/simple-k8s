import { useEffect, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { api } from '../api'
import EmptyState from '../components/EmptyState'
import NodeDetailPanel from '../components/NodeDetailPanel'
import PageHeader from '../components/PageHeader'
import { useClusters } from '../hooks/useCluster'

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

export default function NodesPage() {
  const params = useParams()
  const navigate = useNavigate()
  const { selectedId } = useClusters()
  const [nodes, setNodes] = useState<NodeRow[]>([])
  const [error, setError] = useState('')
  const [selected, setSelected] = useState<string | null>(null)

  useEffect(() => {
    if (params.name) setSelected(decodeURIComponent(params.name))
  }, [params.name])

  function loadNodes() {
    if (!selectedId) return
    setError('')
    api<NodeRow[]>(`/api/v1/clusters/${selectedId}/nodes`)
      .then((d) => setNodes(Array.isArray(d) ? d : []))
      .catch((e) => {
        setNodes([])
        setError(e instanceof Error ? e.message : 'Could not load nodes')
      })
  }
  useEffect(loadNodes, [selectedId])

  return (
    <>
      <PageHeader
        title="Nodes"
        subtitle="Open a node for capacity, conditions, taints, and the pods scheduled on it."
      />

      {error && <p className="alert alert--danger" role="alert">{error}</p>}
      {!selectedId && (
        <EmptyState title="Choose a cluster" body="The cluster switcher in the top bar decides which nodes are listed." />
      )}
      {selectedId && (
      <div className="panel panel--flush">
        <div className="table-wrap">
          <table className="data">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Ready</th>
                <th scope="col">Roles</th>
                <th scope="col">Version</th>
                <th scope="col">CPU</th>
                <th scope="col">Memory</th>
                <th scope="col">Pods</th>
                <th scope="col">Schedulable</th>
              </tr>
            </thead>
            <tbody>
              {nodes.length === 0 && (
                <tr>
                  <td colSpan={8}>
                    <EmptyState title="No nodes returned" body="The cluster responded without node records, or the current identity cannot list them." />
                  </td>
                </tr>
              )}
              {nodes.map((n) => (
                <tr
                  key={n.name}
                  className={selected === n.name ? 'selected' : ''}
                  onClick={() => {
                    setSelected(n.name)
                    navigate(`/nodes/${encodeURIComponent(n.name)}`, { replace: true })
                  }}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' || e.key === ' ') {
                      e.preventDefault()
                      setSelected(n.name)
                      navigate(`/nodes/${encodeURIComponent(n.name)}`, { replace: true })
                    }
                  }}
                  tabIndex={0}
                  aria-selected={selected === n.name}
                  style={{ cursor: 'pointer' }}
                >
                  <td className="mono">{n.name}</td>
                  <td>
                    <span className={n.ready ? 'badge badge--running' : 'badge badge--failed'}>{n.ready ? 'Yes' : 'No'}</span>
                  </td>
                  <td>{n.roles}</td>
                  <td className="mono">{n.version}</td>
                  <td>{n.cpu}</td>
                  <td>{n.memory}</td>
                  <td>{n.pods}</td>
                  <td>{n.schedulable ? 'yes' : 'cordoned'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
      )}
      {selected && selectedId && (
        <NodeDetailPanel
          clusterId={selectedId}
          name={selected}
          onChanged={loadNodes}
          onClose={() => {
            setSelected(null)
            navigate('/nodes', { replace: true })
          }}
        />
      )}
    </>
  )
}