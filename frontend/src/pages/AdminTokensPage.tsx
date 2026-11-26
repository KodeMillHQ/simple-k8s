import { useConfirm } from '../components/Confirm'
import { FormEvent, useCallback, useEffect, useState } from 'react'
import { api, errMsg } from '../api'
import AccessTabs from '../components/AccessTabs'
import Drawer from '../components/Drawer'
import EmptyState from '../components/EmptyState'
import PageHeader from '../components/PageHeader'
import type { Role } from './AdminUsersPage'

type Token = { id: string; name: string; owner: string; roles: string[]; expires_at: string; created_at: string }

export default function AdminTokensPage() {
  const confirmDialog = useConfirm()
  const [tokens, setTokens] = useState<Token[]>([])
  const [roles, setRoles] = useState<Role[]>([])
  const [creating, setCreating] = useState(false)
  const [name, setName] = useState('')
  const [sel, setSel] = useState<string[]>([])
  const [days, setDays] = useState(90)
  const [error, setError] = useState('')
  const [fresh, setFresh] = useState<{ name: string; token: string } | null>(null)

  const load = useCallback(() => {
    api<Token[]>('/api/v1/admin/tokens').then((d) => setTokens(Array.isArray(d) ? d : [])).catch((e) => setError(errMsg(e)))
  }, [])
  useEffect(() => {
    load()
    api<Role[]>('/api/v1/admin/roles').then((d) => setRoles(Array.isArray(d) ? d : [])).catch(() => setRoles([]))
  }, [load])

  async function create(e: FormEvent) {
    e.preventDefault()
    setError('')
    try {
      const r = await api<{ token: string; info: Token }>('/api/v1/admin/tokens', { method: 'POST', body: JSON.stringify({ name, roles: sel, expires_days: days }) })
      setFresh({ name: r.info.name, token: r.token })
      setCreating(false)
      setName('')
      setSel([])
      load()
    } catch (err) {
      setError(errMsg(err))
    }
  }

  async function revoke(t: Token) {
    if (!(await confirmDialog({ title: 'Revoke token?', body: <>Revoke <strong>{t.name}</strong>? Anything using it stops working immediately.</>, confirmLabel: 'Revoke token' }))) return
    try {
      await api(`/api/v1/admin/tokens/${t.id}`, { method: 'DELETE' })
      load()
    } catch (err) {
      setError(errMsg(err))
    }
  }

  return (
    <>
      <PageHeader
        title="Access"
        subtitle="Tokens let CI or scripts call this API with a limited role. Use as: Authorization: Bearer <token>."
        actions={<button type="button" className="btn btn--primary" onClick={() => setCreating(true)}>New token</button>}
      />
      <AccessTabs />
      {error && <p className="error panel" role="alert">{error}</p>}
      {fresh && (
        <div className="banner banner--warning" role="status">
          <strong>Token “{fresh.name}”</strong> — copy it now, it is not shown again:<br />
          <code className="mono" style={{ wordBreak: 'break-all' }}>{fresh.token}</code>{' '}
          <button type="button" className="btn" onClick={() => navigator.clipboard?.writeText(fresh.token)}>Copy</button>{' '}
          <button type="button" className="btn btn--ghost" onClick={() => setFresh(null)}>Dismiss</button>
        </div>
      )}
      <div className="panel panel--flush">
        <div className="table-wrap">
          <table className="data">
            <thead><tr><th>Name</th><th>Roles</th><th>Created by</th><th>Expires</th><th /></tr></thead>
            <tbody>
              {!tokens.length && <tr><td colSpan={5}><EmptyState title="No tokens" body="Create one for CI pipelines or automation." /></td></tr>}
              {tokens.map((t) => (
                <tr key={t.id}>
                  <td><strong>{t.name}</strong></td>
                  <td>{t.roles.join(', ')}</td>
                  <td>{t.owner}</td>
                  <td>{t.expires_at ? new Date(t.expires_at).toLocaleDateString() : 'never'}</td>
                  <td><button type="button" className="btn btn--danger-ghost" onClick={() => revoke(t)}>Revoke</button></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
      {creating && (
        <Drawer title="New API token" onClose={() => setCreating(false)}>
          <form onSubmit={create}>
            <label>Name<input value={name} onChange={(e) => setName(e.target.value)} required placeholder="ci-deployer" /></label>
            <fieldset>
              <legend>Roles <span className="muted">(you can only grant what you hold)</span></legend>
              {roles.map((r) => (
                <label key={r.id} className="checkbox">
                  <input type="checkbox" checked={sel.includes(r.name)} onChange={() => setSel((s) => (s.includes(r.name) ? s.filter((x) => x !== r.name) : [...s, r.name]))} />
                  <span><strong>{r.name}</strong> <span className="muted">{r.description}</span></span>
                </label>
              ))}
            </fieldset>
            <label>Expires after (days, 0 = never)<input type="number" min={0} value={days} onChange={(e) => setDays(Number(e.target.value))} /></label>
            {error && <p className="error" role="alert">{error}</p>}
            <div className="drawer-actions"><button type="submit" className="btn btn--primary" disabled={!sel.length}>Create token</button></div>
          </form>
        </Drawer>
      )}
    </>
  )
}
