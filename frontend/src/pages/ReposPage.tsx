import { useConfirm } from '../components/Confirm'
import { FormEvent, useCallback, useEffect, useState } from 'react'
import { api, errMsg } from '../api'
import { useAuth } from '../auth'
import Drawer from '../components/Drawer'
import EmptyState from '../components/EmptyState'
import PageHeader from '../components/PageHeader'
import SettingsTabs from '../components/SettingsTabs'
import { useToast } from '../components/Toast'
import { ago, type Credential, type Repo } from '../lib/gitops'

type Form = {
  credential: string
  name: string
  url: string
  type: 'none' | 'https' | 'ssh'
  username: string
  token: string
  ssh_private_key: string
  ssh_passphrase: string
  known_hosts: string
  insecure_skip_host_key: boolean
  description: string
  clear_credentials: boolean
  rotate_webhook_secret: boolean
}

const empty: Form = {
  credential: '', name: '', url: '', type: 'https', username: '', token: '', ssh_private_key: '', ssh_passphrase: '',
  known_hosts: '', insecure_skip_host_key: false, description: '', clear_credentials: false, rotate_webhook_secret: false,
}

export default function ReposPage({ inSettings = false }: { inSettings?: boolean }) {
  const confirmDialog = useConfirm()
  const { can } = useAuth()
  const toast = useToast()
  const manage = can('repos:manage')
  const [repos, setRepos] = useState<Repo[]>([])
  const [creds, setCreds] = useState<Credential[]>([])
  const [loading, setLoading] = useState(true)
  const [editing, setEditing] = useState<Repo | 'new' | null>(null)
  const [form, setForm] = useState<Form>(empty)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [secret, setSecret] = useState<{ repo: string; path: string; secret: string } | null>(null)
  const [testing, setTesting] = useState<string | null>(null)

  const load = useCallback(() => {
    api<Repo[]>('/api/v1/repos')
      .then((d) => setRepos(Array.isArray(d) ? d : []))
      .catch((e) => setError(errMsg(e)))
      .finally(() => setLoading(false))
  }, [])
  useEffect(load, [load])
  useEffect(() => {
    api<Credential[]>('/api/v1/credentials').then((d) => setCreds(Array.isArray(d) ? d : [])).catch(() => setCreds([]))
  }, [])

  function openNew() {
    setForm(empty)
    setError('')
    setEditing('new')
  }

  function openEdit(r: Repo) {
    setForm({ ...empty, credential: r.credential ?? '', name: r.name, url: r.url, type: r.type, username: r.username, description: r.description, insecure_skip_host_key: r.insecure_skip_host_key })
    setError('')
    setEditing(r)
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const isNew = editing === 'new'
      const r = await api<Repo>(isNew ? '/api/v1/repos' : `/api/v1/repos/${(editing as Repo).id}`, {
        method: isNew ? 'POST' : 'PUT',
        body: JSON.stringify(form),
      })
      if (r.status?.connected) toast.success(`${isNew ? 'Connected' : 'Saved'} ${r.name}`, 'Repository is reachable')
      else toast.error(`${r.name} saved, but the connection failed`, r.status?.message || 'Could not reach the repository')
      if (r.webhook_secret) setSecret({ repo: r.name, path: r.webhook_path, secret: r.webhook_secret })
      setEditing(null)
      load()
    } catch (err) {
      setError(errMsg(err))
    } finally {
      setBusy(false)
    }
  }

  async function test(r: Repo) {
    setTesting(r.id)
    try {
      const res = await api<{ ok: boolean; message: string; branches: string[]; tags: string[] }>(`/api/v1/repos/${r.id}/test`, { method: 'POST' })
      if (res.ok) {
        const tags = res.tags.length ? `${res.tags.length} tag${res.tags.length === 1 ? '' : 's'}` : 'no tags'
        toast.success(`Connected to ${r.name}`, `Branches: ${res.branches.join(', ') || '—'} · ${tags}`)
      } else {
        toast.error(`Connection to ${r.name} failed`, res.message)
      }
      load()
    } catch (e) {
      toast.error(`Connection to ${r.name} failed`, errMsg(e))
    } finally {
      setTesting(null)
    }
  }

  async function remove(r: Repo) {
    if (!(await confirmDialog({ title: 'Remove repository?', body: <>Remove <strong>{r.name}</strong>? Its stored credentials and webhook secret are deleted. Applications that use it must be removed first.</>, confirmLabel: 'Remove repository' }))) return
    try {
      await api(`/api/v1/repos/${r.id}`, { method: 'DELETE' })
      load()
    } catch (e) {
      setError(errMsg(e))
    }
  }

  const set = <K extends keyof Form>(k: K, v: Form[K]) => setForm((f) => ({ ...f, [k]: v }))

  return (
    <>
      {inSettings && <SettingsTabs />}
      <PageHeader
        title="Repositories"
        subtitle="Git sources that applications deploy from. Connect one once and reuse it across applications; credentials are stored as Kubernetes Secrets and never shown again."
        actions={manage && <button type="button" className="btn btn--primary" onClick={openNew}>Connect repository</button>}
      />
      {error && !editing && <p className="error panel" role="alert">{error}</p>}
      {secret && (
        <div className="banner banner--warning" role="status">
          <strong>Webhook for {secret.repo}</strong> — shown once. Payload URL: <code className="mono">{window.location.origin}{secret.path}</code>, content type JSON, secret:{' '}
          <code className="mono">{secret.secret}</code> (GitHub/Gitea HMAC or GitLab secret token).{' '}
          <button type="button" className="btn btn--ghost" onClick={() => setSecret(null)}>Dismiss</button>
        </div>
      )}
      <div className="panel panel--flush">
        <div className="table-wrap">
          <table className="data">
            <thead>
              <tr>
                <th>Name</th><th>URL</th><th>Auth</th><th>Status</th><th>Apps</th>{manage && <th />}
              </tr>
            </thead>
            <tbody>
              {!loading && repos.length === 0 && (
                <tr><td colSpan={6}><EmptyState title="No repositories" body="Connect a Git repository to start deploying applications from it." /></td></tr>
              )}
              {repos.map((r) => (
                <tr key={r.id}>
                  <td><strong>{r.name}</strong>{r.description && <div className="muted">{r.description}</div>}</td>
                  <td className="mono">{r.url}</td>
                  <td>{r.credential ? <>saved: <strong>{r.credential}</strong></> : r.type === 'none' ? 'public' : `${r.type}${r.has_credentials ? '' : ' (no credentials!)'}`}</td>
                  <td>
                    <span className={r.status.connected ? 'badge badge--running' : 'badge badge--failed'}>
                      {r.status.connected ? 'Connected' : 'Unreachable'}
                    </span>
                    <div className="muted" title={r.status.message}>{r.status.connected ? ago(r.status.last_checked) : r.status.message}</div>
                  </td>
                  <td>{r.apps.length ? r.apps.join(', ') : '—'}</td>
                  {manage && (
                    <td className="actions-cell">
                      <button type="button" className="btn" disabled={testing === r.id} onClick={() => test(r)}>{testing === r.id ? 'Testing…' : 'Test'}</button>{' '}
                      <button type="button" className="btn" onClick={() => openEdit(r)}>Edit</button>{' '}
                      <button type="button" className="btn btn--danger-ghost" onClick={() => remove(r)}>Remove</button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>

      {editing && (
        <Drawer title={editing === 'new' ? 'Connect repository' : `Edit ${form.name}`} onClose={() => setEditing(null)}>
          <form onSubmit={submit}>
            {editing === 'new' && (
              <label>Name<input value={form.name} onChange={(e) => set('name', e.target.value)} required placeholder="platform-manifests" /></label>
            )}
            <label>
              Repository URL
              <input value={form.url} onChange={(e) => set('url', e.target.value)} required placeholder="https://github.com/org/repo.git  or  git@github.com:org/repo.git" />
            </label>
            <label>
              Authentication
              <select
                value={form.credential ? `saved:${form.credential}` : form.type}
                onChange={(e) => {
                  const v = e.target.value
                  if (v.startsWith('saved:')) setForm((f) => ({ ...f, credential: v.slice(6) }))
                  else setForm((f) => ({ ...f, credential: '', type: v as Form['type'] }))
                }}
              >
                <option value="none">None (public repository)</option>
                {creds.length > 0 && (
                  <optgroup label="Saved credentials (Settings → Credentials)">
                    {creds.map((c) => <option key={c.id} value={`saved:${c.name}`}>{c.name} — {c.type === 'ssh' ? 'SSH key' : 'username/password'}</option>)}
                  </optgroup>
                )}
                <option value="https">Enter HTTPS token / password…</option>
                <option value="ssh">Enter SSH deploy key…</option>
              </select>
            </label>
            {!form.credential && creds.length === 0 && form.type !== 'none' && <p className="hint">Tip: save this once under Settings → Credentials to reuse it for other repositories.</p>}
            {!form.credential && form.type === 'https' && (
              <>
                <label>Username <span className="muted">(optional for tokens)</span><input value={form.username} onChange={(e) => set('username', e.target.value)} /></label>
                <label>
                  Token {editing !== 'new' && <span className="muted">(leave blank to keep the current one)</span>}
                  <input type="password" autoComplete="off" value={form.token} onChange={(e) => set('token', e.target.value)} />
                </label>
              </>
            )}
            {!form.credential && form.type === 'ssh' && (
              <>
                <label>
                  Private key {editing !== 'new' && <span className="muted">(leave blank to keep)</span>}
                  <textarea rows={5} className="mono" value={form.ssh_private_key} onChange={(e) => set('ssh_private_key', e.target.value)} placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" />
                </label>
                <label>Key passphrase <span className="muted">(if any)</span><input type="password" autoComplete="off" value={form.ssh_passphrase} onChange={(e) => set('ssh_passphrase', e.target.value)} /></label>
                <label>
                  known_hosts entry
                  <textarea rows={2} className="mono" value={form.known_hosts} onChange={(e) => set('known_hosts', e.target.value)} placeholder="github.com ssh-ed25519 AAAA…   (ssh-keyscan -t ed25519 github.com)" />
                </label>
                <label className="checkbox">
                  <input type="checkbox" checked={form.insecure_skip_host_key} onChange={(e) => set('insecure_skip_host_key', e.target.checked)} />
                  Skip host key verification (insecure — only if you cannot provide known_hosts)
                </label>
              </>
            )}
            <label>Description<input value={form.description} onChange={(e) => set('description', e.target.value)} /></label>
            {editing !== 'new' && (
              <>
                {!form.credential && <label className="checkbox"><input type="checkbox" checked={form.clear_credentials} onChange={(e) => set('clear_credentials', e.target.checked)} /> Remove stored credentials</label>}
                <label className="checkbox"><input type="checkbox" checked={form.rotate_webhook_secret} onChange={(e) => set('rotate_webhook_secret', e.target.checked)} /> Generate a new webhook secret</label>
              </>
            )}
            {error && <p className="error" role="alert">{error}</p>}
            <div className="drawer-actions">
              <button type="submit" className="btn btn--primary" disabled={busy}>{busy ? 'Saving…' : editing === 'new' ? 'Connect' : 'Save'}</button>
            </div>
          </form>
        </Drawer>
      )}
    </>
  )
}
