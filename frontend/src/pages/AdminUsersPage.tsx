import { useConfirm } from '../components/Confirm'
import { FormEvent, useCallback, useEffect, useState } from 'react'
import { api, errMsg } from '../api'
import { useAuth } from '../auth'
import AccessTabs from '../components/AccessTabs'
import Drawer from '../components/Drawer'
import PageHeader from '../components/PageHeader'
import { csv, type App } from '../lib/gitops'

export type Role = { id: string; name: string; description: string; is_system: boolean; permissions: string[]; oidc_groups: string[] }
type AppGrant = { app: string; role: string }
type Person = {
  id: string; name: string; email: string; display_name: string; is_active: boolean
  roles: string[]; groups: string[]; app_grants: AppGrant[]; permissions: string[]; sso: boolean
}

export default function AdminUsersPage() {
  const { user } = useAuth()
  const [users, setUsers] = useState<Person[]>([])
  const [roles, setRoles] = useState<Role[]>([])
  const [apps, setApps] = useState<App[]>([])
  const [error, setError] = useState('')
  const [editing, setEditing] = useState<Person | 'new' | null>(null)

  const load = useCallback(() => {
    api<Person[]>('/api/v1/admin/users').then((d) => setUsers(Array.isArray(d) ? d : [])).catch((e) => setError(errMsg(e)))
  }, [])
  useEffect(() => {
    load()
    api<Role[]>('/api/v1/admin/roles').then((d) => setRoles(Array.isArray(d) ? d : [])).catch(() => setRoles([]))
    api<App[]>('/api/v1/apps').then((d) => setApps(Array.isArray(d) ? d : [])).catch(() => setApps([]))
  }, [load])

  return (
    <>
      <PageHeader
        title="Access"
        subtitle="Who can sign in and what they may do. Everything here is stored as Kubernetes resources (k8seditor.io) in the home cluster."
        actions={<button type="button" className="btn btn--primary" onClick={() => setEditing('new')}>Invite person</button>}
      />
      <AccessTabs />
      {error && <p className="error panel" role="alert">{error}</p>}
      <div className="panel panel--flush">
        <div className="table-wrap">
          <table className="data">
            <thead><tr><th>Person</th><th>Roles</th><th>Groups</th><th>Per-app access</th><th>Status</th></tr></thead>
            <tbody>
              {users.map((u) => (
                <tr key={u.id} className="clickable-row" onClick={() => setEditing(u)}>
                  <td><strong>{u.display_name}</strong><div className="muted">{u.email}{u.sso ? ' · SSO' : ''}</div></td>
                  <td><div className="role-chips">{u.roles.map((r) => <span key={r} className="chip">{r}</span>)}{!u.roles.length && '—'}</div></td>
                  <td>{u.groups.join(', ') || '—'}</td>
                  <td>{u.app_grants.length ? u.app_grants.map((g) => `${g.app}: ${g.role}`).join(', ') : '—'}</td>
                  <td><span className={u.is_active ? 'badge badge--running' : 'badge badge--failed'}>{u.is_active ? 'Active' : 'Disabled'}</span></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
      {editing && (
        <PersonDrawer
          person={editing === 'new' ? null : editing}
          roles={roles}
          apps={apps}
          isSelf={editing !== 'new' && editing.id === user?.id}
          onClose={() => setEditing(null)}
          onSaved={() => { setEditing(null); load() }}
        />
      )}
    </>
  )
}

function PersonDrawer({ person, roles, apps, isSelf, onClose, onSaved }: {
  person: Person | null; roles: Role[]; apps: App[]; isSelf: boolean; onClose: () => void; onSaved: () => void
}) {
  const confirmDialog = useConfirm()
  const [email, setEmail] = useState(person?.email ?? '')
  const [displayName, setDisplayName] = useState(person?.display_name ?? '')
  const [password, setPassword] = useState('')
  const [active, setActive] = useState(person?.is_active ?? true)
  const [sel, setSel] = useState<string[]>(person?.roles ?? ['viewer'])
  const [groups, setGroups] = useState((person?.groups ?? []).join(', '))
  const [grants, setGrants] = useState<AppGrant[]>(person?.app_grants ?? [])
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const toggle = (r: string) => setSel((s) => (s.includes(r) ? s.filter((x) => x !== r) : [...s, r]))
  const setGrant = (i: number, patch: Partial<AppGrant>) => setGrants((g) => g.map((x, j) => (j === i ? { ...x, ...patch } : x)))

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      if (!person) {
        await api('/api/v1/admin/users', { method: 'POST', body: JSON.stringify({ email, display_name: displayName, password, roles: sel }) })
      } else {
        await api(`/api/v1/admin/users/${person.id}`, {
          method: 'PUT',
          body: JSON.stringify({
            display_name: displayName, is_active: active, roles: sel, groups: csv(groups),
            app_grants: grants.filter((g) => g.app && g.role), ...(password ? { password } : {}),
          }),
        })
      }
      onSaved()
    } catch (err) {
      setError(errMsg(err))
    } finally {
      setBusy(false)
    }
  }

  async function remove() {
    if (!person || !(await confirmDialog({ title: 'Delete person?', body: <>Delete <strong>{person.email}</strong>? Their account and sign-in are removed. This cannot be undone.</>, confirmLabel: 'Delete person' }))) return
    try {
      await api(`/api/v1/admin/users/${person.id}`, { method: 'DELETE' })
      onSaved()
    } catch (err) {
      setError(errMsg(err))
    }
  }

  return (
    <Drawer title={person ? person.email : 'Invite person'} onClose={onClose}>
      <form onSubmit={save}>
        {!person && <label>Email<input type="email" value={email} onChange={(e) => setEmail(e.target.value)} required /></label>}
        <label>Display name<input value={displayName} onChange={(e) => setDisplayName(e.target.value)} required /></label>
        <label>{person ? 'Reset password' : 'Password'}<input type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} required={!person} placeholder={person ? 'leave blank to keep' : ''} /></label>

        <fieldset>
          <legend>Roles</legend>
          {roles.map((r) => (
            <label key={r.id} className="checkbox">
              <input type="checkbox" checked={sel.includes(r.name)} onChange={() => toggle(r.name)} />
              <span><strong>{r.name}</strong> <span className="muted">{r.description}</span></span>
            </label>
          ))}
        </fieldset>

        {person && (
          <>
            <label>Groups <span className="muted">comma-separated; roles can be mapped to groups (SSO fills this in)</span><input value={groups} onChange={(e) => setGroups(e.target.value)} placeholder="sre, platform" /></label>
            <fieldset>
              <legend>Per-application access</legend>
              <p className="hint">Grant a role on one application only — it applies to apps:* permissions on that app and nothing else.</p>
              {grants.map((g, i) => (
                <div key={i} className="grid-form" style={{ marginBottom: 8 }}>
                  <select aria-label="Application" value={g.app} onChange={(e) => setGrant(i, { app: e.target.value })}>
                    <option value="">Application…</option>
                    <option value="*">All applications</option>
                    {apps.map((a) => <option key={a.id} value={a.name}>{a.name}</option>)}
                  </select>
                  <div style={{ display: 'flex', gap: 8 }}>
                    <select aria-label="Role" value={g.role} onChange={(e) => setGrant(i, { role: e.target.value })} style={{ flex: 1 }}>
                      <option value="">Role…</option>
                      {roles.map((r) => <option key={r.id} value={r.name}>{r.name}</option>)}
                    </select>
                    <button type="button" className="btn btn--danger-ghost" onClick={() => setGrants((x) => x.filter((_, j) => j !== i))}>Remove</button>
                  </div>
                </div>
              ))}
              <button type="button" className="btn" onClick={() => setGrants((x) => [...x, { app: '', role: '' }])}>Add app access</button>
            </fieldset>
            <label className="checkbox">
              <input type="checkbox" checked={active} disabled={isSelf} onChange={(e) => setActive(e.target.checked)} /> Account active {isSelf && <span className="muted">(you cannot disable yourself)</span>}
            </label>
          </>
        )}
        {error && <p className="error" role="alert">{error}</p>}
        <div className="drawer-actions">
          {person && !isSelf && <button type="button" className="btn btn--danger-ghost" onClick={remove}>Delete</button>}
          <button type="submit" className="btn btn--primary" disabled={busy}>{busy ? 'Saving…' : person ? 'Save' : 'Create'}</button>
        </div>
      </form>
    </Drawer>
  )
}
