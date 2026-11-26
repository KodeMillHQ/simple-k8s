import { useConfirm } from '../components/Confirm'
import { FormEvent, useCallback, useEffect, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { api, type Cluster } from '../api'
import AddClusterDrawer from '../components/AddClusterDrawer'
import IconButton from '../components/IconButton'
import { useAuth } from '../auth'
import Drawer from '../components/Drawer'
import PageHeader from '../components/PageHeader'
import SettingsTabs from '../components/SettingsTabs'
import { envBadgeForName } from '../lib/ui'
import { useClusters } from '../hooks/useCluster'

type Settings = {
  kubeconfig_path: string
  kubeconfig_exists: boolean
  context_count: number
  contexts: string[]
  load_error?: string
  registered_clusters: Cluster[]
}

function explain(err: unknown) {
  const raw = err instanceof Error ? err.message : 'Request failed'
  try {
    const parsed = JSON.parse(raw) as { error?: string }
    if (parsed.error) return parsed.error
  } catch {
    /* plain text */
  }
  return raw
}

export default function SettingsPage() {
  const confirmDialog = useConfirm()
  const { can } = useAuth()
  const { refresh: refreshHook } = useClusters()
  const [settings, setSettings] = useState<Settings | null>(null)
  const [pathInput, setPathInput] = useState('')
  const [message, setMessage] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [pathOpen, setPathOpen] = useState(false)
  const [params, setParams] = useSearchParams()
  const [adding, setAdding] = useState(false)
  const [updating, setUpdating] = useState<Cluster | null>(null)
  const [renaming, setRenaming] = useState<Cluster | null>(null)
  const [newName, setNewName] = useState('')

  const load = useCallback(() => {
    api<Settings>('/api/v1/settings/cluster-access')
      .then((s) => {
        setSettings({
          ...s,
          contexts: s.contexts ?? [],
          registered_clusters: s.registered_clusters ?? [],
        })
        setPathInput(s.kubeconfig_path || '~/.kube/config.yml')
      })
      .catch((e) => setError(explain(e)))
  }, [])

  useEffect(() => {
    load()
  }, [load])

  async function savePath(e: FormEvent) {
    e.preventDefault()
    if (!can('clusters:manage')) return
    setError('')
    setBusy(true)
    try {
      const s = await api<Settings>('/api/v1/settings/kubeconfig-path', {
        method: 'PUT',
        body: JSON.stringify({ path: pathInput }),
      })
      setSettings({ ...s, contexts: s.contexts ?? [], registered_clusters: s.registered_clusters ?? [] })
      setMessage(`Path saved. ${s.context_count} contexts found.`)
      setPathOpen(false)
      refreshHook()
    } catch (err) {
      setError(explain(err))
    } finally {
      setBusy(false)
    }
  }

  async function reloadKube() {
    setBusy(true)
    setError('')
    try {
      const s = await api<Settings>('/api/v1/settings/kubeconfig/reload', { method: 'POST' })
      setSettings({ ...s, contexts: s.contexts ?? [], registered_clusters: s.registered_clusters ?? [] })
      setMessage(`Reloaded. ${s.context_count} contexts found.`)
    } catch (err) {
      setError(explain(err))
    } finally {
      setBusy(false)
    }
  }

  useEffect(() => {
    if (params.get('add') === 'cluster' && can('clusters:manage')) {
      setAdding(true)
      setParams({}, { replace: true })
    }
  }, [params, can, setParams])

  async function removeCluster(c: Cluster) {
    const extra = c.source === 'stored' ? ' Its stored credentials and role bindings are deleted too.' : ''
    if (!(await confirmDialog({ title: 'Remove cluster?', body: <>Remove <strong>{c.name}</strong> from Simple K8S?{extra} The cluster itself is not touched.</>, confirmLabel: 'Remove cluster' }))) return
    setBusy(true)
    setError('')
    try {
      await api(`/api/v1/clusters/${c.id}`, { method: 'DELETE' })
      setMessage(`Removed ${c.name}.`)
      load()
      refreshHook()
    } catch (err) {
      setError(explain(err))
    } finally {
      setBusy(false)
    }
  }

  async function rename(e: FormEvent) {
    e.preventDefault()
    if (!renaming) return
    setBusy(true)
    setError('')
    try {
      await api(`/api/v1/clusters/${renaming.id}`, { method: 'PUT', body: JSON.stringify({ name: newName }) })
      setMessage(`Renamed to ${newName.trim()}. The kubeconfig context is unchanged.`)
      setRenaming(null)
      load()
      refreshHook()
    } catch (err) {
      setError(explain(err))
    } finally {
      setBusy(false)
    }
  }

  async function registerContext(contextName: string) {
    setBusy(true)
    setError('')
    try {
      await api('/api/v1/settings/contexts/register', {
        method: 'POST',
        body: JSON.stringify({ context_name: contextName }),
      })
      setMessage(`Added ${contextName} as a cluster.`)
      load()
      refreshHook()
    } catch (err) {
      setError(explain(err))
    } finally {
      setBusy(false)
    }
  }

  if (!settings && !error) {
    return <p className="muted">Loading settings…</p>
  }

  if (!settings) {
    return <p className="banner banner--danger">{error}</p>
  }

  const contexts = settings.contexts
  const registered = settings.registered_clusters
  const missing = registered.filter((cluster) => !contexts.includes(cluster.context_name))

  return (
    <>
      <SettingsTabs />
      <PageHeader title="Cluster access" subtitle="Where the API reads clusters, and which contexts are in use." />

      {settings.load_error && <p className="alert alert--info">{settings.load_error}</p>}
      {message && <p className="alert alert--success">{message}</p>}
      {error && <p className="banner banner--danger">{error}</p>}

      <div className="settings-stack">
        <section className="panel" aria-labelledby="clusters-heading">
          <header className="settings-card-head">
            <div>
              <h2 id="clusters-heading">Clusters</h2>
              <p>The clusters this dashboard can manage. Add as many as you need — from a kubeconfig on the API host, or by pasting credentials here.</p>
            </div>
            {can('clusters:manage') && (
              <div className="page-actions">
                <button type="button" className="btn btn--primary" onClick={() => setAdding(true)}>Add cluster</button>
              </div>
            )}
          </header>
          {registered.length === 0 ? (
            <p className="muted">No clusters yet. Add one to get started.</p>
          ) : (
            <table className="data">
              <thead>
                <tr><th>Name</th><th>Connection</th><th>Environment</th><th /></tr>
              </thead>
              <tbody>
                {registered.map((c) => {
                  const env = envBadgeForName(c.name)
                  return (
                    <tr key={c.id}>
                      <td><strong>{c.name}</strong>{c.description && <div className="muted">{c.description}</div>}</td>
                      <td>
                        {c.source === 'stored' ? <span className="chip">stored credentials</span> : <span className="chip">kubeconfig context</span>}
                        <div className="mono muted">{c.source === 'stored' ? c.server : c.context_name || 'in-cluster'}</div>
                      </td>
                      <td><span className={env.className}>{env.label}</span></td>
                      <td className="settings-action">
                        {can('clusters:manage') && (
                          <span className="icon-actions">
                            <IconButton icon="rename" label={`Rename ${c.name}`} onClick={() => { setRenaming(c); setNewName(c.name); setError('') }} />
                            {c.source === 'stored' && <IconButton icon="key" label={`Update credentials for ${c.name}`} onClick={() => setUpdating(c)} />}
                            <IconButton icon="remove" danger label={`Remove ${c.name}`} disabled={busy} onClick={() => void removeCluster(c)} />
                          </span>
                        )}
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          )}
        </section>

        <section className="panel" aria-labelledby="kubeconfig-heading">
          <header className="settings-card-head">
            <div>
              <h2 id="kubeconfig-heading">Kubeconfig</h2>
              <p>The API reads this file on its own machine. A context stays read-only until you add it as a cluster.</p>
            </div>
            {can('clusters:manage') && (
              <div className="page-actions">
                <button type="button" className="btn btn--primary" onClick={() => setPathOpen(true)}>
                  Change path
                </button>
                <button type="button" className="btn" onClick={() => void reloadKube()} disabled={busy}>
                  Reload
                </button>
              </div>
            )}
          </header>
          <dl className="settings-facts">
            <div>
              <dt>Path</dt>
              <dd className="mono">{settings.kubeconfig_path || 'No path set'}</dd>
            </div>
            <div>
              <dt>File</dt>
              <dd className={settings.kubeconfig_exists ? 'ok' : 'error'}>
                {settings.kubeconfig_exists ? 'Readable' : 'Not found'}
              </dd>
            </div>
            <div>
              <dt>Contexts</dt>
              <dd>{settings.context_count}</dd>
            </div>
          </dl>
        </section>

        <section className="panel" aria-labelledby="contexts-heading">
          <h2 id="contexts-heading">Contexts</h2>
          <p className="settings-lead">Add a context to put it in the cluster switcher. The environment badge follows the cluster name.</p>
          {contexts.length === 0 ? (
            <p className="muted">No contexts in this kubeconfig.</p>
          ) : (
            <table className="data">
              <thead>
                <tr>
                  <th>Context</th>
                  <th>Cluster</th>
                  <th>Environment</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {contexts.map((ctx) => {
                  const reg = registered.find((cluster) => cluster.context_name === ctx)
                  const env = reg ? envBadgeForName(reg.name) : null
                  return (
                    <tr key={ctx}>
                      <td className="mono">{ctx}</td>
                      <td>{reg ? reg.name : 'Not added'}</td>
                      <td>{env ? <span className={env.className}>{env.label}</span> : '—'}</td>
                      <td className="settings-action">
                        {can('clusters:manage') && !reg && (
                          <button type="button" className="btn" onClick={() => void registerContext(ctx)} disabled={busy}>
                            Add cluster
                          </button>
                        )}
                        {reg && can('clusters:manage') && (
                          <span className="icon-actions">
                            <IconButton icon="rename" label={`Rename ${reg.name}`} onClick={() => { setRenaming(reg); setNewName(reg.name); setError('') }} />
                            <IconButton icon="remove" danger label={`Remove ${reg.name}`} disabled={busy} onClick={() => void removeCluster(reg)} />
                          </span>
                        )}
                        {reg && !can('clusters:manage') && <span className="muted">In use</span>}
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          )}
          {missing.length > 0 && (
            <p className="banner banner--warning">
              {missing.map((cluster) => cluster.name).join(', ')} {missing.length === 1 ? 'points' : 'point'} at a context that is no longer in this file.
            </p>
          )}
        </section>
      </div>

      {adding && (
        <AddClusterDrawer
          onClose={() => setAdding(false)}
          onDone={() => {
            setAdding(false)
            load()
            refreshHook()
          }}
        />
      )}
      {updating && (
        <AddClusterDrawer
          existing={updating}
          onClose={() => setUpdating(null)}
          onDone={() => {
            setUpdating(null)
            load()
          }}
        />
      )}

      {renaming && (
        <Drawer title="Rename cluster" onClose={() => setRenaming(null)}>
          <form onSubmit={rename}>
            <label htmlFor="cluster-name">
              Name shown on this website
              <input id="cluster-name" value={newName} onChange={(e) => setNewName(e.target.value)} autoComplete="off" maxLength={64} required />
            </label>
            <p className="hint">
              Only the display name changes. The kubeconfig context stays <span className="mono">{renaming.context_name || 'in-cluster'}</span>, and
              applications and access bindings keep working. The environment badge follows the name (names containing “prod” show as Prod).
            </p>
            {error && <p className="error" role="alert">{error}</p>}
            <div className="drawer-actions">
              <button type="submit" className="btn btn--primary" disabled={busy || !newName.trim() || newName.trim() === renaming.name}>Save name</button>
            </div>
          </form>
        </Drawer>
      )}

      {pathOpen && (
        <Drawer title="Kubeconfig path" onClose={() => setPathOpen(false)}>
          <form onSubmit={savePath}>
            <label htmlFor="kubeconfig-path">
              Path on the API host
              <input id="kubeconfig-path" value={pathInput} onChange={(e) => setPathInput(e.target.value)} autoComplete="off" />
            </label>
            <p className="hint">The API process must be able to read this file. Saving reloads contexts.</p>
            {error && <p className="error">{error}</p>}
            <div className="drawer-actions">
              <button type="submit" className="btn btn--primary" disabled={busy || !pathInput.trim()}>
                Save path
              </button>
            </div>
          </form>
        </Drawer>
      )}
    </>
  )
}
