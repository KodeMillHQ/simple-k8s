import { FormEvent, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, errMsg, type Cluster } from '../api'
import { useAuth } from '../auth'
import { csv, type AppSpec, type Repo } from '../lib/gitops'

const blank: AppSpec = {
  description: '', repo: '', revision: 'main', path: '', source: { type: 'yaml' },
  cluster: '', namespace: '', create_namespace: true,
  sync: { automated: false, prune: false, self_heal: false, interval_seconds: 180 },
  sync_identity: { username: '', groups: [] }, allow_cluster_scoped: false, allowed_namespaces: [],
}

export default function AppForm({
  initial,
  onSubmit,
  submitLabel,
}: {
  initial?: { name: string; spec: AppSpec }
  onSubmit: (name: string, spec: AppSpec) => Promise<void>
  submitLabel: string
}) {
  const { can } = useAuth()
  const admin = can('clusters:manage')
  const [name, setName] = useState(initial?.name ?? '')
  const [spec, setSpec] = useState<AppSpec>(initial?.spec ?? blank)
  const [repos, setRepos] = useState<Repo[]>([])
  const [clusters, setClusters] = useState<Cluster[]>([])
  const [clustersLoaded, setClustersLoaded] = useState(false)
  const [groups, setGroups] = useState((initial?.spec.sync_identity?.groups ?? []).join(', '))
  const [allowed, setAllowed] = useState((initial?.spec.allowed_namespaces ?? []).join(', '))
  const [valueFiles, setValueFiles] = useState((initial?.spec.source.value_files ?? []).join(', '))
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    api<Repo[]>('/api/v1/repos').then((r) => setRepos(Array.isArray(r) ? r : [])).catch(() => setRepos([]))
    api<Cluster[]>('/api/v1/clusters').then((c) => setClusters(Array.isArray(c) ? c : [])).catch(() => setClusters([])).finally(() => setClustersLoaded(true))
  }, [])

  const up = (patch: Partial<AppSpec>) => setSpec((s) => ({ ...s, ...patch }))
  const upSrc = (patch: Partial<AppSpec['source']>) => setSpec((s) => ({ ...s, source: { ...s.source, ...patch } }))
  const upSync = (patch: Partial<AppSpec['sync']>) => setSpec((s) => ({ ...s, sync: { ...s.sync, ...patch } }))

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await onSubmit(name, {
        ...spec,
        path: spec.path.replace(/^\/+/, ''),
        sync_identity: { username: spec.sync_identity?.username ?? '', groups: csv(groups) },
        allowed_namespaces: csv(allowed),
        source: { ...spec.source, value_files: csv(valueFiles) },
        sync: { ...spec.sync, interval_seconds: Number(spec.sync.interval_seconds) || 0 },
      })
    } catch (err) {
      setError(errMsg(err))
    } finally {
      setBusy(false)
    }
  }

  const src = spec.source.type
  return (
    <form onSubmit={submit}>
      {!initial && (
        <label>Application name<input value={name} onChange={(e) => setName(e.target.value)} required placeholder="shop-frontend" pattern="[a-z0-9]([-a-z0-9]*[a-z0-9])?" title="lowercase letters, digits and '-'" /></label>
      )}
      <label>Description<input value={spec.description ?? ''} onChange={(e) => up({ description: e.target.value })} /></label>

      <h3>Source</h3>
      <label>
        Repository
        <select value={spec.repo} onChange={(e) => up({ repo: e.target.value })} required>
          <option value="">Select…</option>
          {repos.map((r) => <option key={r.id} value={r.name}>{r.name}</option>)}
        </select>
      </label>
      <div className="grid-form">
        <label>Revision <span className="muted">branch, tag or commit</span><input value={spec.revision} onChange={(e) => up({ revision: e.target.value })} placeholder="main" /></label>
        <label>Path in repo<input value={spec.path} onChange={(e) => up({ path: e.target.value })} placeholder="deploy/overlays/prod" /></label>
        <label>
          Manifest type
          <select value={src} onChange={(e) => upSrc({ type: e.target.value as AppSpec['source']['type'] })}>
            <option value="yaml">Plain YAML</option>
            <option value="kustomize">Kustomize</option>
            <option value="helm">Helm chart</option>
          </select>
        </label>
        {src === 'yaml' && (
          <label className="checkbox"><input type="checkbox" checked={!!spec.source.recurse} onChange={(e) => upSrc({ recurse: e.target.checked })} /> Include subdirectories</label>
        )}
        {src === 'helm' && (
          <>
            <label>Release name<input value={spec.source.release_name ?? ''} onChange={(e) => upSrc({ release_name: e.target.value })} placeholder="defaults to the chart directory" /></label>
            <label className="full">Values files <span className="muted">relative to the chart, comma-separated</span><input value={valueFiles} onChange={(e) => setValueFiles(e.target.value)} placeholder="values-prod.yaml" /></label>
            <label className="full">Inline values (YAML)<textarea rows={4} className="mono" value={spec.source.values ?? ''} onChange={(e) => upSrc({ values: e.target.value })} /></label>
          </>
        )}
      </div>

      <h3>Destination</h3>
      <div className="grid-form">
        <label>
          Cluster
          <select value={spec.cluster} onChange={(e) => up({ cluster: e.target.value })} required>
            <option value="">Select…</option>
            {clusters.map((c) => <option key={c.id} value={c.slug}>{c.name}</option>)}
          </select>
          {clustersLoaded && clusters.length === 0 && (
            <span className="hint">
              No clusters are registered yet. {can('clusters:manage') ? <>Register one in <Link to="/settings">Settings → Cluster access</Link>.</> : 'Ask an administrator to register one.'}
            </span>
          )}
        </label>
        <label>Namespace<input value={spec.namespace} onChange={(e) => up({ namespace: e.target.value })} required placeholder="shop" /></label>
        <label className="checkbox full"><input type="checkbox" checked={!!spec.create_namespace} onChange={(e) => up({ create_namespace: e.target.checked })} /> Create the namespace if missing</label>
      </div>

      <h3>Sync</h3>
      <label className="checkbox"><input type="checkbox" checked={spec.sync.automated} onChange={(e) => upSync({ automated: e.target.checked, ...(e.target.checked ? {} : { self_heal: false }) })} /> Automated sync — apply new commits without asking</label>
      <label className="checkbox"><input type="checkbox" checked={spec.sync.prune} onChange={(e) => upSync({ prune: e.target.checked })} /> Prune — delete resources removed from Git</label>
      <label className="checkbox"><input type="checkbox" disabled={!spec.sync.automated} checked={spec.sync.self_heal} onChange={(e) => upSync({ self_heal: e.target.checked })} /> Self-heal — revert manual changes in the cluster</label>
      <label>Poll interval (seconds, min 30)<input type="number" min={30} value={spec.sync.interval_seconds ?? 180} onChange={(e) => upSync({ interval_seconds: Number(e.target.value) })} /></label>

      <h3>Permissions</h3>
      <p className="hint">The application is applied as this Kubernetes identity (impersonation), so the cluster's own RBAC bounds what Git can change.{admin ? ' Leave both empty to use the API\'s own credentials.' : ''}</p>
      <div className="grid-form">
        <label>Kubernetes user<input value={spec.sync_identity?.username ?? ''} onChange={(e) => up({ sync_identity: { ...spec.sync_identity, username: e.target.value } })} placeholder="system:serviceaccount:shop:deployer" /></label>
        <label>Kubernetes groups<input value={groups} onChange={(e) => setGroups(e.target.value)} placeholder="deployers" /></label>
        {admin && (
          <>
            <label className="full">Extra namespaces this app may write to<input value={allowed} onChange={(e) => setAllowed(e.target.value)} placeholder="monitoring, shared" /></label>
            <label className="checkbox full"><input type="checkbox" checked={!!spec.allow_cluster_scoped} onChange={(e) => up({ allow_cluster_scoped: e.target.checked })} /> Allow cluster-scoped resources (CRDs, ClusterRoles, …)</label>
          </>
        )}
      </div>

      {error && <p className="error" role="alert">{error}</p>}
      <div className="drawer-actions">
        <button type="submit" className="btn btn--primary" disabled={busy}>{busy ? 'Saving…' : submitLabel}</button>
      </div>
    </form>
  )
}
