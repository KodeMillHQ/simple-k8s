import { useConfirm } from '../components/Confirm'
import { FormEvent, useCallback, useEffect, useMemo, useState } from 'react'
import { api, errMsg } from '../api'
import { useAuth } from '../auth'
import AccessTabs from '../components/AccessTabs'
import Drawer from '../components/Drawer'
import PageHeader from '../components/PageHeader'
import { csv } from '../lib/gitops'
import type { Role } from './AdminUsersPage'

type Perm = { code: string; description: string; category: string }

export default function AdminRolesPage() {
  const { can } = useAuth()
  const [roles, setRoles] = useState<Role[]>([])
  const [perms, setPerms] = useState<Perm[]>([])
  const [editing, setEditing] = useState<Role | 'new' | null>(null)
  const [error, setError] = useState('')

  const load = useCallback(() => {
    api<Role[]>('/api/v1/admin/roles').then((d) => setRoles(Array.isArray(d) ? d : [])).catch((e) => setError(errMsg(e)))
  }, [])
  useEffect(() => {
    load()
    api<Perm[]>('/api/v1/admin/permissions').then((d) => setPerms(Array.isArray(d) ? d : [])).catch(() => setPerms([]))
  }, [load])

  return (
    <>
      <PageHeader
        title="Access"
        subtitle="Roles bundle permissions. Built-in roles are fixed; create your own for finer control."
        actions={can('users:manage') && <button type="button" className="btn btn--primary" onClick={() => setEditing('new')}>New role</button>}
      />
      <AccessTabs />
      {error && <p className="error panel" role="alert">{error}</p>}
      <div className="panel panel--flush">
        <div className="table-wrap">
          <table className="data">
            <thead><tr><th>Role</th><th>Permissions</th><th>SSO groups</th></tr></thead>
            <tbody>
              {roles.map((r) => (
                <tr key={r.id} className="clickable-row" onClick={() => setEditing(r)}>
                  <td><strong>{r.name}</strong>{r.is_system && <span className="chip" style={{ marginLeft: 8 }}>built-in</span>}<div className="muted">{r.description}</div></td>
                  <td>{r.permissions.includes('*') ? <span className="chip">all permissions</span> : <span className="muted">{r.permissions.length} permissions</span>}</td>
                  <td>{r.oidc_groups.join(', ') || '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
      {editing && <RoleDrawer role={editing === 'new' ? null : editing} perms={perms} onClose={() => setEditing(null)} onSaved={() => { setEditing(null); load() }} />}
    </>
  )
}

function RoleDrawer({ role, perms, onClose, onSaved }: { role: Role | null; perms: Perm[]; onClose: () => void; onSaved: () => void }) {
  const confirmDialog = useConfirm()
  const locked = role?.name === 'platform-admin'
  const [name, setName] = useState(role?.name ?? '')
  const [desc, setDesc] = useState(role?.description ?? '')
  const [sel, setSel] = useState<string[]>(role?.permissions ?? [])
  const [groups, setGroups] = useState((role?.oidc_groups ?? []).join(', '))
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const byCat = useMemo(() => {
    const m = new Map<string, Perm[]>()
    perms.forEach((p) => m.set(p.category, [...(m.get(p.category) ?? []), p]))
    return [...m.entries()]
  }, [perms])
  const all = sel.includes('*')
  const toggle = (c: string) => setSel((s) => (s.includes(c) ? s.filter((x) => x !== c) : [...s.filter((x) => x !== '*'), c]))

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const body = JSON.stringify({ name, description: desc, permissions: sel, oidc_groups: csv(groups) })
      if (role) await api(`/api/v1/admin/roles/${role.id}`, { method: 'PUT', body })
      else await api('/api/v1/admin/roles', { method: 'POST', body })
      onSaved()
    } catch (err) {
      setError(errMsg(err))
    } finally {
      setBusy(false)
    }
  }

  async function remove() {
    if (!role || !(await confirmDialog({ title: 'Delete role?', body: <>Delete the role <strong>{role.name}</strong>? Its access bindings are removed too.</>, confirmLabel: 'Delete role' }))) return
    try {
      await api(`/api/v1/admin/roles/${role.id}`, { method: 'DELETE' })
      onSaved()
    } catch (err) {
      setError(errMsg(err))
    }
  }

  return (
    <Drawer title={role ? role.name : 'New role'} onClose={onClose}>
      <form onSubmit={save}>
        {!role && <label>Name<input value={name} onChange={(e) => setName(e.target.value)} required pattern="[a-z0-9]([-a-z0-9.]*[a-z0-9])?" placeholder="app-deployer" title="lowercase letters, digits, '-' or '.'" /></label>}
        <label>Description<input value={desc} onChange={(e) => setDesc(e.target.value)} disabled={locked} /></label>
        <label>SSO groups <span className="muted">members of these OIDC groups get this role automatically</span><input value={groups} onChange={(e) => setGroups(e.target.value)} placeholder="sre, platform-team" disabled={locked} /></label>
        <fieldset disabled={locked}>
          <legend>Permissions</legend>
          {all && <p className="hint">This role holds every permission, including ones added in the future.</p>}
          {byCat.map(([cat, list]) => (
            <div key={cat} style={{ marginBottom: 12 }}>
              <div className="eyebrow">{cat}</div>
              {list.map((p) => (
                <label key={p.code} className="checkbox">
                  <input type="checkbox" checked={all || sel.includes(p.code)} disabled={all} onChange={() => toggle(p.code)} />
                  <span><span className="mono">{p.code}</span> <span className="muted">{p.description}</span></span>
                </label>
              ))}
            </div>
          ))}
        </fieldset>
        {error && <p className="error" role="alert">{error}</p>}
        <div className="drawer-actions">
          {role && !role.is_system && <button type="button" className="btn btn--danger-ghost" onClick={remove}>Delete</button>}
          {!locked && <button type="submit" className="btn btn--primary" disabled={busy}>{busy ? 'Saving…' : 'Save'}</button>}
        </div>
      </form>
    </Drawer>
  )
}
