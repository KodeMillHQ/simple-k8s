import { FormEvent, useEffect, useState } from 'react'
import Drawer from '../components/Drawer'
import { api } from '../api'
import { useClusters } from '../hooks/useCluster'

type DashboardRole = { id: string; name: string; description: string }

type Binding = {
  id: string
  cluster_id: string
  dashboard_role_id: string
  dashboard_role_name: string
  k8s_username: string
  k8s_groups: string[]
  allowed_namespaces: string[]
  deny_cluster_scoped: boolean
}

type BindingForm = {
  k8s_username: string
  k8s_groups: string
  allowed_namespaces: string
  deny_cluster_scoped: boolean
}

function formFromBinding(b: Binding): BindingForm {
  return {
    k8s_username: b.k8s_username,
    k8s_groups: b.k8s_groups.join(', '),
    allowed_namespaces: b.allowed_namespaces.join(', '),
    deny_cluster_scoped: b.deny_cluster_scoped,
  }
}

function payloadFromForm(f: BindingForm) {
  return {
    k8s_username: f.k8s_username,
    k8s_groups: f.k8s_groups.split(',').map((s) => s.trim()).filter(Boolean),
    allowed_namespaces: f.allowed_namespaces.split(',').map((s) => s.trim()).filter(Boolean),
    deny_cluster_scoped: f.deny_cluster_scoped,
  }
}

const USERNAME_HINT = 'Needed when you enter groups. If both are empty, people act with the dashboard’s own access.'

export default function RoleBindingsPage() {
  const { selectedId, clusters, select } = useClusters()
  const [roles, setRoles] = useState<DashboardRole[]>([])
  const [bindings, setBindings] = useState<Binding[]>([])
  const [creating, setCreating] = useState(false)
  const [editingId, setEditingId] = useState<string | null>(null)
  const [editForm, setEditForm] = useState<BindingForm | null>(null)
  const [error, setError] = useState('')
  const [form, setForm] = useState({
    dashboard_role_id: '',
    k8s_username: '',
    k8s_groups: 'operator',
    allowed_namespaces: 'staging,dev',
    deny_cluster_scoped: true,
  })

  useEffect(() => {
    api<DashboardRole[]>('/api/v1/admin/dashboard-roles').then(setRoles).catch(() => [])
  }, [])

  function loadBindings() {
    if (!selectedId) return
    api<Binding[]>(`/api/v1/clusters/${selectedId}/bindings`).then(setBindings).catch(() => setBindings([]))
  }

  useEffect(() => {
    loadBindings()
    setEditingId(null)
    setEditForm(null)
  }, [selectedId])

  async function onSubmit(e: FormEvent) {
    e.preventDefault()
    if (!selectedId) return
    setError('')
    try {
      await api(`/api/v1/clusters/${selectedId}/bindings`, {
        method: 'POST',
        body: JSON.stringify({
          dashboard_role_id: form.dashboard_role_id,
          ...payloadFromForm(form),
        }),
      })
      setCreating(false)
      loadBindings()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Create failed')
    }
  }

  function startEdit(b: Binding) {
    setEditingId(b.id)
    setEditForm(formFromBinding(b))
    setError('')
  }

  function cancelEdit() {
    setEditingId(null)
    setEditForm(null)
  }

  async function saveEdit(id: string) {
    if (!editForm) return
    setError('')
    try {
      await api(`/api/v1/bindings/${id}`, {
        method: 'PUT',
        body: JSON.stringify(payloadFromForm(editForm)),
      })
      setEditingId(null)
      setEditForm(null)
      loadBindings()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Update failed')
    }
  }

  async function removeBinding(id: string) {
    await api(`/api/v1/bindings/${id}`, { method: 'DELETE' })
    if (editingId === id) cancelEdit()
    loadBindings()
  }

  return (
    <>
      <header className="page-header">
        <div>
          <h1>Cluster role bindings</h1>
          <p className="subtitle">Map a dashboard role to the Kubernetes user this product impersonates.</p>
        </div>
        <div className="page-actions page-actions--end">
          <label className="compact-field">
            Cluster
            <select value={selectedId ?? ''} onChange={(e) => select(e.target.value)} aria-label="Cluster for these bindings">
              {clusters.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </label>
          <button type="button" className="btn btn--primary" onClick={() => setCreating(true)} disabled={!selectedId}>
            Add binding
          </button>
        </div>
      </header>

      {error && <p className="error panel">{error}</p>}

      <div className="panel panel--flush">
        <div className="table-wrap">
        <table className="data bindings-table">
          <thead>
            <tr>
              <th>Dashboard role</th>
              <th>K8s user</th>
              <th>Groups</th>
              <th>Namespaces</th>
              <th>Cluster-scoped</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {bindings.map((b) => (
              <tr key={b.id}>
                <td>{b.dashboard_role_name}</td>
                <td>
                  {b.k8s_username ? (
                    <span className="mono">{b.k8s_username}</span>
                  ) : (
                    <span className="error">No username: acts with the dashboard’s own access</span>
                  )}
                </td>
                <td>{b.k8s_groups.join(', ')}</td>
                <td>{b.allowed_namespaces.length ? b.allowed_namespaces.join(', ') : 'any'}</td>
                <td>{b.deny_cluster_scoped ? 'denied' : 'allowed'}</td>
                <td className="actions-cell">
                  <button type="button" className="btn small" onClick={() => startEdit(b)}>
                    Edit
                  </button>
                  <button type="button" className="btn btn--danger small" onClick={() => removeBinding(b.id)}>
                    Remove
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        </div>
      </div>

      {creating && (
        <Drawer title="Add binding" onClose={() => setCreating(false)}>
          <form onSubmit={onSubmit}>
            <label>
              Dashboard role
              <select
                value={form.dashboard_role_id}
                onChange={(e) => setForm({ ...form, dashboard_role_id: e.target.value })}
                required
              >
                <option value="">Select…</option>
                {roles.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.name}
                  </option>
                ))}
              </select>
            </label>
            <label>
              K8s username
              <input
                value={form.k8s_username}
                onChange={(e) => setForm({ ...form, k8s_username: e.target.value })}
                required={!!form.k8s_groups.trim()}
              />
              <span className="muted">{USERNAME_HINT}</span>
            </label>
            <label>
              K8s groups
              <input value={form.k8s_groups} onChange={(e) => setForm({ ...form, k8s_groups: e.target.value })} />
            </label>
            <label>
              Allowed namespaces
              <input
                value={form.allowed_namespaces}
                onChange={(e) => setForm({ ...form, allowed_namespaces: e.target.value })}
                placeholder="Empty means all namespaces"
              />
            </label>
            <label className="checkbox">
              <input
                type="checkbox"
                checked={form.deny_cluster_scoped}
                onChange={(e) => setForm({ ...form, deny_cluster_scoped: e.target.checked })}
              />
              Deny cluster-scoped operations
            </label>
            {error && <p className="error">{error}</p>}
            <div className="drawer-actions">
              <button type="submit" className="btn btn--primary">
                Save binding
              </button>
            </div>
          </form>
        </Drawer>
      )}

      {editingId && editForm && (
        <Drawer title="Edit binding" onClose={cancelEdit}>
          <form
            onSubmit={(e) => {
              e.preventDefault()
              saveEdit(editingId)
            }}
          >
            <label>
              K8s username
              <input
                value={editForm.k8s_username}
                onChange={(e) => setEditForm({ ...editForm, k8s_username: e.target.value })}
                required={!!editForm.k8s_groups.trim()}
              />
              <span className="muted">{USERNAME_HINT}</span>
            </label>
            <label>
              K8s groups
              <input value={editForm.k8s_groups} onChange={(e) => setEditForm({ ...editForm, k8s_groups: e.target.value })} />
            </label>
            <label>
              Allowed namespaces
              <input
                value={editForm.allowed_namespaces}
                onChange={(e) => setEditForm({ ...editForm, allowed_namespaces: e.target.value })}
              />
            </label>
            <label className="checkbox">
              <input
                type="checkbox"
                checked={editForm.deny_cluster_scoped}
                onChange={(e) => setEditForm({ ...editForm, deny_cluster_scoped: e.target.checked })}
              />
              Deny cluster-scoped operations
            </label>
            {error && <p className="error">{error}</p>}
            <div className="drawer-actions">
              <button type="submit" className="btn btn--primary">
                Save
              </button>
            </div>
          </form>
        </Drawer>
      )}
    </>
  )
}