import { useConfirm } from '../components/Confirm'
import { FormEvent, useCallback, useEffect, useState } from 'react'
import { api, errMsg } from '../api'
import { useAuth } from '../auth'
import Drawer from '../components/Drawer'
import EmptyState from '../components/EmptyState'
import PageHeader from '../components/PageHeader'
import SettingsTabs from '../components/SettingsTabs'
import type { Credential } from '../lib/gitops'

type Form = {
  name: string
  type: 'https' | 'ssh'
  username: string
  password: string
  ssh_private_key: string
  ssh_passphrase: string
  known_hosts: string
  insecure_skip_host_key: boolean
  description: string
}
const empty: Form = { name: '', type: 'ssh', username: '', password: '', ssh_private_key: '', ssh_passphrase: '', known_hosts: '', insecure_skip_host_key: false, description: '' }

export default function CredentialsPage() {
  const confirmDialog = useConfirm()
  const { can } = useAuth()
  const manage = can('repos:manage')
  const [creds, setCreds] = useState<Credential[]>([])
  const [editing, setEditing] = useState<Credential | 'new' | null>(null)
  const [form, setForm] = useState<Form>(empty)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const load = useCallback(() => {
    api<Credential[]>('/api/v1/credentials').then((d) => setCreds(Array.isArray(d) ? d : [])).catch((e) => setError(errMsg(e)))
  }, [])
  useEffect(load, [load])

  const set = <K extends keyof Form>(k: K, v: Form[K]) => setForm((f) => ({ ...f, [k]: v }))

  function openNew() {
    setForm(empty)
    setError('')
    setEditing('new')
  }
  function openEdit(c: Credential) {
    setForm({ ...empty, name: c.name, type: c.type, username: c.username, description: c.description, insecure_skip_host_key: c.insecure_skip_host_key })
    setError('')
    setEditing(c)
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const isNew = editing === 'new'
      await api(isNew ? '/api/v1/credentials' : `/api/v1/credentials/${(editing as Credential).id}`, { method: isNew ? 'POST' : 'PUT', body: JSON.stringify(form) })
      setEditing(null)
      load()
    } catch (err) {
      setError(errMsg(err))
    } finally {
      setBusy(false)
    }
  }

  async function remove(c: Credential) {
    if (!(await confirmDialog({ title: 'Delete credential?', body: <>Delete the saved credential <strong>{c.name}</strong>? Repositories can no longer use it.</>, confirmLabel: 'Delete credential' }))) return
    try {
      await api(`/api/v1/credentials/${c.id}`, { method: 'DELETE' })
      load()
    } catch (e) {
      setError(errMsg(e))
    }
  }

  const isEdit = editing !== 'new' && editing !== null
  return (
    <>
      <SettingsTabs />
      <PageHeader
        title="Credentials"
        subtitle="Save SSH keys and usernames/passwords once, then pick them whenever you connect a repository. Secrets are write-only."
        actions={manage && <button type="button" className="btn btn--primary" onClick={openNew}>Add credential</button>}
      />
      {error && !editing && <p className="error panel" role="alert">{error}</p>}
      <div className="panel panel--flush">
        <div className="table-wrap">
          <table className="data">
            <thead><tr><th>Name</th><th>Type</th><th>Username</th><th>Used by</th>{manage && <th />}</tr></thead>
            <tbody>
              {!creds.length && (
                <tr><td colSpan={5}><EmptyState title="No saved credentials" body="Add an SSH deploy key or a username/token, then select it when connecting a repository." /></td></tr>
              )}
              {creds.map((c) => (
                <tr key={c.id}>
                  <td><strong>{c.name}</strong>{c.description && <div className="muted">{c.description}</div>}</td>
                  <td>{c.type === 'ssh' ? 'SSH key' : 'Username & password / token'}{c.type === 'ssh' && c.insecure_skip_host_key && <div className="muted">host key not verified</div>}</td>
                  <td>{c.username || '—'}</td>
                  <td>{c.used_by.length ? c.used_by.join(', ') : '—'}</td>
                  {manage && (
                    <td className="actions-cell">
                      <button type="button" className="btn" onClick={() => openEdit(c)}>Edit</button>{' '}
                      <button type="button" className="btn btn--danger-ghost" onClick={() => remove(c)}>Delete</button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>

      {editing && (
        <Drawer title={isEdit ? `Edit ${form.name}` : 'Add credential'} onClose={() => setEditing(null)}>
          <form onSubmit={submit}>
            {!isEdit && <label>Name<input value={form.name} onChange={(e) => set('name', e.target.value)} required placeholder="github-deploy-key" /></label>}
            <label>
              Type
              <select value={form.type} onChange={(e) => set('type', e.target.value as Form['type'])}>
                <option value="ssh">SSH key</option>
                <option value="https">Username &amp; password / access token</option>
              </select>
            </label>
            {form.type === 'https' ? (
              <>
                <label>Username <span className="muted">(optional for access tokens)</span><input value={form.username} onChange={(e) => set('username', e.target.value)} /></label>
                <label>
                  Password or token {isEdit && <span className="muted">(leave blank to keep the current one)</span>}
                  <input type="password" autoComplete="new-password" value={form.password} onChange={(e) => set('password', e.target.value)} required={!isEdit} />
                </label>
              </>
            ) : (
              <>
                <label>SSH user <span className="muted">(default git)</span><input value={form.username} onChange={(e) => set('username', e.target.value)} placeholder="git" /></label>
                <label>
                  Private key {isEdit && <span className="muted">(leave blank to keep the current one)</span>}
                  <textarea rows={6} className="mono" value={form.ssh_private_key} onChange={(e) => set('ssh_private_key', e.target.value)} required={!isEdit} placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" />
                </label>
                <label>Key passphrase <span className="muted">(if the key has one)</span><input type="password" autoComplete="new-password" value={form.ssh_passphrase} onChange={(e) => set('ssh_passphrase', e.target.value)} /></label>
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
            {error && <p className="error" role="alert">{error}</p>}
            <div className="drawer-actions"><button type="submit" className="btn btn--primary" disabled={busy}>{busy ? 'Saving…' : 'Save'}</button></div>
          </form>
        </Drawer>
      )}
    </>
  )
}
