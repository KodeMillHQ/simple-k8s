import { useCallback, useEffect, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { api, errMsg, type Cluster } from '../api'
import { useAuth } from '../auth'
import AppForm from '../components/AppForm'
import Drawer from '../components/Drawer'
import EmptyState from '../components/EmptyState'
import PageHeader from '../components/PageHeader'
import { ago, healthBadge, shortRev, syncBadge, syncLabel, type App, type AppSpec } from '../lib/gitops'

export default function AppsPage() {
  const { can } = useAuth()
  const nav = useNavigate()
  const [apps, setApps] = useState<App[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [creating, setCreating] = useState(false)
  const [q, setQ] = useState('')
  const [clusterNames, setClusterNames] = useState<Record<string, string>>({})

  const load = useCallback(() => {
    api<App[]>('/api/v1/apps')
      .then((d) => {
        setApps(Array.isArray(d) ? d : [])
        setError('')
      })
      .catch((e) => setError(errMsg(e)))
      .finally(() => setLoading(false))
  }, [])

  useEffect(() => {
    load()
    const t = setInterval(load, 8000)
    return () => clearInterval(t)
  }, [load])

  useEffect(() => {
    api<Cluster[]>('/api/v1/clusters').then((cs) => setClusterNames(Object.fromEntries((Array.isArray(cs) ? cs : []).map((c) => [c.slug, c.name])))).catch(() => undefined)
  }, [])

  async function create(name: string, spec: AppSpec) {
    await api('/api/v1/apps', { method: 'POST', body: JSON.stringify({ name, spec }) })
    setCreating(false)
    nav(`/apps/${name}`)
  }

  const shown = apps.filter((a) => !q || a.name.includes(q.toLowerCase()) || a.spec.namespace.includes(q.toLowerCase()))
  const counts = {
    synced: apps.filter((a) => a.status.sync === 'Synced').length,
    out: apps.filter((a) => a.status.sync === 'OutOfSync').length,
    bad: apps.filter((a) => a.status.health === 'Degraded' || a.status.sync === 'Error').length,
  }

  return (
    <>
      <PageHeader
        title="Applications"
        subtitle="Git-driven deployments. Each app tracks a path in a repository and keeps the cluster in line with it."
        actions={
          <>
            <input className="search-field" value={q} onChange={(e) => setQ(e.target.value)} placeholder="Filter apps" aria-label="Filter applications" />
            {can('apps:manage') && <button type="button" className="btn btn--primary" onClick={() => setCreating(true)}>New application</button>}
          </>
        }
      />
      {error && <p className="error panel" role="alert">{error}</p>}
      {apps.length > 0 && (
        <div className="app-stats">
          <div className="stat-card stat-card--ok"><div className="label">Synced</div><div className="value">{counts.synced}</div></div>
          <div className="stat-card"><div className="label">Out of sync</div><div className="value">{counts.out}</div></div>
          <div className="stat-card"><div className="label">Needs attention</div><div className="value">{counts.bad}</div></div>
        </div>
      )}
      <div className="panel panel--flush">
        <div className="table-wrap">
          <table className="data">
            <thead>
              <tr><th>Application</th><th>Sync</th><th>Health</th><th>Source</th><th>Destination</th><th>Last sync</th></tr>
            </thead>
            <tbody>
              {!loading && shown.length === 0 && (
                <tr><td colSpan={6}>
                  <EmptyState
                    title={apps.length ? 'No matches' : 'No applications yet'}
                    body={apps.length ? 'Try a different filter.' : 'Connect a repository, then create an application that deploys from it.'}
                    action={!apps.length && can('repos:read') ? <Link className="btn" to="/repos">Go to repositories</Link> : undefined}
                  />
                </td></tr>
              )}
              {shown.map((a) => (
                <tr key={a.id} className="clickable-row" onClick={() => nav(`/apps/${a.name}`)}>
                  <td>
                    <Link to={`/apps/${a.name}`} onClick={(e) => e.stopPropagation()}><strong>{a.name}</strong></Link>
                    {a.spec.sync.automated && <span className="chip" style={{ marginLeft: 8 }}>auto</span>}
                    {a.status.message && <div className="muted" title={a.status.message}>{a.status.message.slice(0, 90)}</div>}
                  </td>
                  <td><span className={syncBadge(a.status.sync)}>{syncLabel(a.status.sync)}</span></td>
                  <td><span className={healthBadge(a.status.health)}>{a.status.health}</span></td>
                  <td className="mono">{a.spec.repo}<div className="muted">{a.spec.path || '/'} @ {a.spec.revision || 'HEAD'} · {shortRev(a.status.synced_revision)}</div></td>
                  <td className="mono">{clusterNames[a.spec.cluster] ?? a.spec.cluster}<div className="muted">{a.spec.namespace}</div></td>
                  <td>{ago(a.status.last_synced)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
      {creating && (
        <Drawer title="New application" onClose={() => setCreating(false)}>
          <AppForm onSubmit={create} submitLabel="Create application" />
        </Drawer>
      )}
    </>
  )
}
