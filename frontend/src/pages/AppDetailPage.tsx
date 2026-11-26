import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { api, errMsg, streamLines, type Cluster } from '../api'
import AppForm from '../components/AppForm'
import Drawer from '../components/Drawer'
import EmptyState from '../components/EmptyState'
import PageHeader from '../components/PageHeader'
import {
  ago, healthBadge, shortRev, syncBadge, syncLabel,
  type App, type AppEvent, type AppSpec, type ResourceDetail, type TreeNode,
} from '../lib/gitops'

type Tab = 'resources' | 'diff' | 'events' | 'logs' | 'history' | 'settings'
const TABS: { id: Tab; label: string }[] = [
  { id: 'resources', label: 'Resources' },
  { id: 'diff', label: 'Diff' },
  { id: 'events', label: 'Events' },
  { id: 'logs', label: 'Logs' },
  { id: 'history', label: 'History' },
  { id: 'settings', label: 'Settings' },
]

type Diff = { kind: string; namespace: string; name: string; operation: string; diff: string }
type Confirm = { token: string; msg: string; action: () => Promise<void> }

export default function AppDetailPage() {
  const { name = '' } = useParams()
  const nav = useNavigate()
  const [params, setParams] = useSearchParams()
  const tab = (params.get('tab') as Tab) || 'resources'
  const [app, setApp] = useState<App | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const [notice, setNotice] = useState('')
  const [confirm, setConfirm] = useState<Confirm | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [clusterName, setClusterName] = useState('')

  const load = useCallback(() => {
    api<App>(`/api/v1/apps/${name}`)
      .then((a) => {
        setApp(a)
        setError('')
      })
      .catch((e) => setError(errMsg(e)))
  }, [name])

  useEffect(() => {
    load()
    const t = setInterval(load, 5000)
    return () => clearInterval(t)
  }, [load])

  useEffect(() => {
    if (!app) return
    api<Cluster[]>('/api/v1/clusters').then((cs) => setClusterName((Array.isArray(cs) ? cs : []).find((c) => c.slug === app.spec.cluster)?.name ?? '')).catch(() => undefined)
  }, [app?.spec.cluster]) // eslint-disable-line react-hooks/exhaustive-deps

  async function act(label: string, path: string, body: object = {}) {
    setBusy(label)
    setError('')
    setNotice('')
    try {
      const res = await api<any>(path, { method: 'POST', body: JSON.stringify(body) })
      if (res?.require_confirm) {
        setConfirm({
          token: res.confirmation_token,
          msg: res.confirmation_msg,
          action: () => act(label, path, { ...body, confirmation_token: res.confirmation_token }),
        })
      } else {
        if (res?.error) setError(res.error)
        else setNotice(`${label} finished`)
        load()
      }
    } catch (e) {
      setError(errMsg(e))
    } finally {
      setBusy('')
    }
  }

  if (!app) {
    return error ? (
      <>
        <p className="error panel" role="alert">{error}</p>
        <Link to="/apps">← Applications</Link>
      </>
    ) : (
      <p className="muted">Loading…</p>
    )
  }

  const s = app.status
  const canSync = app.can['apps:sync']
  const canManage = app.can['apps:manage']
  const setTab = (t: Tab) => setParams({ tab: t }, { replace: true })

  return (
    <>
      <PageHeader
        title={app.name}
        subtitle={app.spec.description || `${app.spec.repo} · ${app.spec.path || '/'} → ${clusterName || app.spec.cluster}/${app.spec.namespace}`}
        actions={
          <>
            <Link to="/apps" className="btn btn--ghost">← All apps</Link>
            {canSync && <button type="button" className="btn" disabled={!!busy} onClick={() => act('Refresh', `/api/v1/apps/${name}/refresh`)}>{busy === 'Refresh' ? 'Refreshing…' : 'Refresh'}</button>}
            {canSync && <button type="button" className="btn btn--primary" disabled={!!busy} onClick={() => act('Sync', `/api/v1/apps/${name}/sync`, {})}>{busy === 'Sync' ? 'Syncing…' : 'Sync'}</button>}
            {canManage && <button type="button" className="btn btn--danger-ghost" onClick={() => setDeleting(true)}>Delete</button>}
          </>
        }
      />

      <div className="app-stats">
        <div className="stat-card"><div className="label">Sync</div><div className="value"><span className={syncBadge(s.sync)}>{syncLabel(s.sync)}</span></div>
          <p className="meta">{s.revision && s.synced_revision !== s.revision ? `HEAD ${shortRev(s.revision)} · synced ${shortRev(s.synced_revision)}` : `at ${shortRev(s.synced_revision)}`}</p></div>
        <div className="stat-card"><div className="label">Health</div><div className="value"><span className={healthBadge(s.health)}>{s.health}</span></div>
          <p className="meta">checked {ago(s.last_checked)}</p></div>
        <div className="stat-card"><div className="label">Mode</div><div className="value" style={{ fontSize: '1rem' }}>
          {app.spec.sync.automated ? 'Automated' : 'Manual'}{app.spec.sync.automated && app.spec.sync.self_heal ? ' + self-heal' : ''}{app.spec.sync.prune ? ' + prune' : ''}</div>
          <p className="meta">{app.spec.source.type} · every {app.spec.sync.interval_seconds || 180}s</p></div>
      </div>

      {s.message && <div className={`banner ${s.sync === 'Error' ? 'banner--danger' : 'banner--warning'}`} role="status">{s.message}</div>}
      {error && <p className="error panel" role="alert">{error}</p>}
      {notice && <p className="hint" role="status">{notice}</p>}

      <div className="panel">
        <div className="detail-tabs" role="tablist">
          {TABS.map((t) => (
            <button key={t.id} type="button" role="tab" aria-selected={tab === t.id} className={tab === t.id ? 'active' : ''} onClick={() => setTab(t.id)}>{t.label}</button>
          ))}
        </div>
        <div className="detail-body">
          {tab === 'resources' && <Resources name={name} onLogs={(pod) => setParams({ tab: 'logs', pod }, { replace: true })} />}
          {tab === 'diff' && <DiffTab name={name} status={s.sync} />}
          {tab === 'events' && <Events name={name} />}
          {tab === 'logs' && <Logs name={name} initialPod={params.get('pod') ?? undefined} />}
          {tab === 'history' && (
            <History app={app} canRollback={canSync} onRollback={(rev) => act('Rollback', `/api/v1/apps/${name}/rollback`, { revision: rev })} busy={!!busy} />
          )}
          {tab === 'settings' && (
            canManage ? (
              <AppForm
                initial={{ name: app.name, spec: app.spec }}
                submitLabel="Save changes"
                onSubmit={async (_n: string, spec: AppSpec) => {
                  await api(`/api/v1/apps/${name}`, { method: 'PUT', body: JSON.stringify({ spec }) })
                  setNotice('Settings saved — refreshing')
                  load()
                }}
              />
            ) : <p className="muted">You do not have permission to change this application.</p>
          )}
        </div>
      </div>

      {confirm && (
        <div className="modal-backdrop">
          <div className="modal" role="dialog" aria-modal="true" aria-label="Confirm">
            <h2>Confirm change</h2>
            <p>{confirm.msg}</p>
            <div className="drawer-actions">
              <button type="button" className="btn" onClick={() => setConfirm(null)}>Cancel</button>
              <button type="button" className="btn btn--primary" onClick={() => { const c = confirm; setConfirm(null); void c.action() }}>Confirm</button>
            </div>
          </div>
        </div>
      )}
      {deleting && <DeleteDialog name={name} onClose={() => setDeleting(false)} onDone={() => nav('/apps')} />}
    </>
  )
}

function DeleteDialog({ name, onClose, onDone }: { name: string; onClose: () => void; onDone: () => void }) {
  const [cascade, setCascade] = useState(false)
  const [typed, setTyped] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  async function go() {
    setBusy(true)
    setError('')
    try {
      const q = cascade ? `?cascade=true&confirm=${encodeURIComponent(typed)}` : ''
      const r = await api<{ deleted_resources: number; errors?: string[] }>(`/api/v1/apps/${name}${q}`, { method: 'DELETE' })
      if (r?.errors?.length) setError(r.errors.join('; '))
      else onDone()
    } catch (e) {
      setError(errMsg(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="modal-backdrop">
      <div className="modal" role="dialog" aria-modal="true" aria-label="Delete application">
        <h2>Delete {name}</h2>
        <label className="checkbox"><input type="checkbox" checked={cascade} onChange={(e) => setCascade(e.target.checked)} /> Also delete the resources it deployed to the cluster</label>
        {!cascade && <p className="hint">The deployed resources stay in the cluster, unmanaged.</p>}
        {cascade && (
          <label>Type <strong>{name}</strong> to confirm<input className="confirm-input" value={typed} onChange={(e) => setTyped(e.target.value)} /></label>
        )}
        {error && <p className="error" role="alert">{error}</p>}
        <div className="drawer-actions">
          <button type="button" className="btn" onClick={onClose}>Cancel</button>
          <button type="button" className="btn btn--danger-ghost" disabled={busy || (cascade && typed !== name)} onClick={go}>{busy ? 'Deleting…' : 'Delete'}</button>
        </div>
      </div>
    </div>
  )
}

function Resources({ name, onLogs }: { name: string; onLogs: (pod: string) => void }) {
  const [nodes, setNodes] = useState<TreeNode[] | null>(null)
  const [open, setOpen] = useState<TreeNode | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    let live = true
    const load = () =>
      api<TreeNode[]>(`/api/v1/apps/${name}/tree`)
        .then((d) => live && (setNodes(d), setError('')))
        .catch((e) => live && setError(errMsg(e)))
    load()
    const t = setInterval(load, 5000)
    return () => {
      live = false
      clearInterval(t)
    }
  }, [name])

  const rows = useMemo(() => {
    if (!nodes) return []
    const byParent = new Map<string, TreeNode[]>()
    const roots: TreeNode[] = []
    const ids = new Set(nodes.map((n) => n.uid).filter(Boolean))
    for (const n of nodes) {
      if (n.parent && ids.has(n.parent)) byParent.set(n.parent, [...(byParent.get(n.parent) ?? []), n])
      else roots.push(n)
    }
    const out: { n: TreeNode; depth: number }[] = []
    const walk = (n: TreeNode, depth: number) => {
      out.push({ n, depth })
      for (const c of byParent.get(n.uid) ?? []) walk(c, depth + 1)
    }
    roots.forEach((r) => walk(r, 0))
    return out
  }, [nodes])

  if (error) return <p className="error" role="alert">{error}</p>
  if (!nodes) return <p className="muted">Loading resources…</p>
  if (!nodes.length) return <EmptyState title="No resources yet" body="Sync the application to deploy its resources." />
  return (
    <div className="table-wrap">
      <table className="data">
        <thead><tr><th>Resource</th><th>Namespace</th><th>Sync</th><th>Health</th><th>Detail</th></tr></thead>
        <tbody>
          {rows.map(({ n, depth }) => (
            <tr key={n.uid || `${n.kind}/${n.namespace}/${n.name}`} className="clickable-row" tabIndex={0} onClick={() => setOpen(n)} onKeyDown={(e) => e.key === 'Enter' && setOpen(n)}>
              <td style={{ paddingLeft: 12 + depth * 22 }}>
                <span className="muted">{depth ? '└ ' : ''}{n.kind}</span> <strong>{n.name}</strong>
              </td>
              <td className="mono">{n.namespace || '—'}</td>
              <td>{n.sync ? <span className={syncBadge(n.sync)}>{syncLabel(n.sync)}</span> : <span className="muted">—</span>}</td>
              <td><span className={healthBadge(n.health)}>{n.health}</span></td>
              <td className="muted">{n.phase ? `${n.phase}${n.restarts ? ` · ${n.restarts} restarts` : ''}` : ''} {n.message}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {open && <ResourceDrawer app={name} node={open} onClose={() => setOpen(null)} onLogs={(p) => { setOpen(null); onLogs(p) }} />}
    </div>
  )
}

function ResourceDrawer({ app, node, onClose, onLogs }: { app: string; node: TreeNode; onClose: () => void; onLogs: (pod: string) => void }) {
  const [d, setD] = useState<ResourceDetail | null>(null)
  const [error, setError] = useState('')
  const [view, setView] = useState<'manifest' | 'events' | 'diff'>('manifest')
  const [copied, setCopied] = useState(false)

  useEffect(() => {
    setD(null)
    setError('')
    const qs = new URLSearchParams({ kind: node.kind, namespace: node.namespace, name: node.name })
    api<ResourceDetail>(`/api/v1/apps/${app}/resource?${qs}`).then(setD).catch((e) => setError(errMsg(e)))
  }, [app, node.kind, node.namespace, node.name])

  return (
    <Drawer title={`${node.kind} · ${node.name}`} onClose={onClose}>
      <div className="role-chips" style={{ marginBottom: 12 }}>
        <span className={healthBadge(node.health)}>{node.health}</span>
        {node.sync && <span className={syncBadge(node.sync)}>{syncLabel(node.sync)}</span>}
        {node.namespace && <span className="chip mono">{node.namespace}</span>}
      </div>
      {node.message && <p className="hint">{node.message}</p>}
      {error && <p className="error" role="alert">{error}</p>}
      {!d && !error && <p className="muted">Loading…</p>}
      {d && (
        <>
          <dl className="detail-dl" style={{ marginBottom: 12 }}>
            <dt>Created</dt><dd>{d.created ? `${ago(d.created)} (${new Date(d.created).toLocaleString()})` : '—'}</dd>
            <dt>UID</dt><dd className="mono">{d.uid}</dd>
            {Object.keys(d.labels).length > 0 && (<><dt>Labels</dt><dd><div className="label-chips">{Object.entries(d.labels).map(([k, v]) => <span key={k} className="chip mono">{k}={v}</span>)}</div></dd></>)}
          </dl>
          {d.kind === 'Pod' && (
            <p><button type="button" className="btn" onClick={() => onLogs(d.name)}>View logs</button></p>
          )}
          <div className="detail-tabs" role="tablist" style={{ padding: 0, marginBottom: 12 }}>
            <button type="button" role="tab" aria-selected={view === 'manifest'} className={view === 'manifest' ? 'active' : ''} onClick={() => setView('manifest')}>Manifest</button>
            <button type="button" role="tab" aria-selected={view === 'events'} className={view === 'events' ? 'active' : ''} onClick={() => setView('events')}>Events ({d.events.length})</button>
            {d.diff && <button type="button" role="tab" aria-selected={view === 'diff'} className={view === 'diff' ? 'active' : ''} onClick={() => setView('diff')}>Diff</button>}
          </div>
          {view === 'manifest' && (
            <>
              <p style={{ margin: '0 0 8px' }}>
                <button type="button" className="btn" onClick={() => { void navigator.clipboard?.writeText(d.yaml); setCopied(true); setTimeout(() => setCopied(false), 1500) }}>{copied ? 'Copied' : 'Copy YAML'}</button>
                {d.kind === 'Secret' && <span className="muted"> · secret values are hidden</span>}
              </p>
              <pre className="mono" style={{ background: '#0a0f15', color: '#d6e2f0', padding: 12, borderRadius: 8, maxHeight: '55vh', overflow: 'auto', fontSize: '0.75rem', margin: 0 }}>{d.yaml}</pre>
            </>
          )}
          {view === 'events' && (
            d.events.length === 0 ? <p className="muted">No events for this object.</p> : (
              <div className="table-wrap">
                <table className="data">
                  <thead><tr><th>Seen</th><th>Reason</th><th>Message</th></tr></thead>
                  <tbody>
                    {d.events.map((e, i) => (
                      <tr key={i}>
                        <td className="mono">{ago(e.last_seen)}{e.count > 1 ? ` ×${e.count}` : ''}</td>
                        <td><span className={e.type === 'Warning' ? 'badge badge--pending' : 'badge'}>{e.reason}</span></td>
                        <td>{e.message}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )
          )}
          {view === 'diff' && d.diff && (
            <pre className="diff" style={{ maxHeight: '55vh' }}>
              {d.diff.split('\n').map((l, i) => <div key={i} className={l.startsWith('+') ? 'diff-add' : l.startsWith('-') ? 'diff-del' : undefined}>{l || ' '}</div>)}
            </pre>
          )}
        </>
      )}
    </Drawer>
  )
}

function DiffTab({ name, status }: { name: string; status: string }) {
  const [diffs, setDiffs] = useState<Diff[] | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    api<Diff[]>(`/api/v1/apps/${name}/diff`).then(setDiffs).catch((e) => setError(errMsg(e)))
  }, [name, status])
  if (error) return <p className="error" role="alert">{error}</p>
  if (!diffs) return <p className="muted">Loading…</p>
  if (!diffs.length) return <EmptyState title="Nothing to apply" body={status === 'Synced' ? 'The cluster matches Git.' : 'Press Refresh to compute the difference against Git.'} />
  return (
    <>
      {diffs.map((d) => (
        <div key={`${d.kind}/${d.namespace}/${d.name}`} style={{ marginBottom: 16 }}>
          <h4 style={{ margin: '0 0 6px' }}><span className="chip">{d.operation}</span> {d.kind} <span className="mono">{d.namespace ? `${d.namespace}/` : ''}{d.name}</span></h4>
          <pre className="diff" style={{ maxHeight: 320 }}>
            {d.diff.split('\n').map((l, i) => (
              <div key={i} className={l.startsWith('+') ? 'diff-add' : l.startsWith('-') ? 'diff-del' : undefined}>{l || ' '}</div>
            ))}
          </pre>
        </div>
      ))}
    </>
  )
}

function Events({ name }: { name: string }) {
  const [events, setEvents] = useState<AppEvent[]>([])
  const [live, setLive] = useState(true)
  const [onlyWarn, setOnlyWarn] = useState(false)
  const [error, setError] = useState('')
  const [streaming, setStreaming] = useState(false)

  useEffect(() => {
    api<AppEvent[]>(`/api/v1/apps/${name}/events`).then((d) => setEvents(Array.isArray(d) ? d : [])).catch((e) => setError(errMsg(e)))
  }, [name])

  useEffect(() => {
    if (!live) return
    const ctl = new AbortController()
    setStreaming(true)
    streamLines(
      `/api/v1/apps/${name}/events/stream`,
      (line) => {
        if (!line.trim()) return
        try {
          const { event } = JSON.parse(line) as { event: AppEvent }
          setEvents((prev) => {
            const key = (e: AppEvent) => `${e.kind}/${e.namespace}/${e.name}/${e.reason}/${e.message}`
            const rest = prev.filter((p) => key(p) !== key(event))
            return [event, ...rest].slice(0, 300)
          })
        } catch {
          /* keepalive */
        }
      },
      ctl.signal,
    )
      .catch((e) => !ctl.signal.aborted && setError(errMsg(e)))
      .finally(() => setStreaming(false))
    return () => ctl.abort()
  }, [name, live])

  const rows = events.filter((e) => !onlyWarn || e.type === 'Warning').sort((a, b) => b.last_seen.localeCompare(a.last_seen))
  return (
    <>
      <div className="page-actions" style={{ marginBottom: 12 }}>
        <label className="checkbox"><input type="checkbox" checked={live} onChange={(e) => setLive(e.target.checked)} /> Live {live && streaming && <span className="dot dot--ok" aria-label="streaming" />}</label>
        <label className="checkbox"><input type="checkbox" checked={onlyWarn} onChange={(e) => setOnlyWarn(e.target.checked)} /> Warnings only</label>
      </div>
      {error && <p className="error" role="alert">{error}</p>}
      {!rows.length ? <EmptyState title="No events" body="Kubernetes keeps events for about an hour." /> : (
        <div className="table-wrap">
          <table className="data">
            <thead><tr><th>Last seen</th><th>Type</th><th>Object</th><th>Reason</th><th>Message</th></tr></thead>
            <tbody>
              {rows.map((e, i) => (
                <tr key={i}>
                  <td className="mono">{ago(e.last_seen)}{e.count > 1 ? ` ×${e.count}` : ''}</td>
                  <td><span className={e.type === 'Warning' ? 'badge badge--pending' : 'badge'}>{e.type}</span></td>
                  <td className="mono">{e.kind}/{e.name}</td>
                  <td>{e.reason}</td>
                  <td>{e.message}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  )
}

function Loading({ label }: { label: string }) {
  return (
    <div className="loading-center" role="status" aria-live="polite">
      <span className="spinner" aria-hidden />
      <span>{label}</span>
    </div>
  )
}

function Logs({ name, initialPod }: { name: string; initialPod?: string }) {
  const [pods, setPods] = useState<TreeNode[]>([])
  const [podsLoaded, setPodsLoaded] = useState(false)
  const [pod, setPod] = useState(initialPod ?? '')
  const [container, setContainer] = useState('')
  const [follow, setFollow] = useState(true)
  const [previous, setPrevious] = useState(false)
  const [tail, setTail] = useState(300)
  const [lines, setLines] = useState<string[]>([])
  const [error, setError] = useState('')
  const [running, setRunning] = useState(false)
  const box = useRef<HTMLPreElement>(null)
  const stick = useRef(true)

  useEffect(() => {
    api<TreeNode[]>(`/api/v1/apps/${name}/pods`)
      .then((d) => {
        const list = Array.isArray(d) ? d : []
        setPods(list)
        if (list.length) {
          const sel = list.find((p) => p.name === pod) ?? list[0]
          setPod(sel.name)
          setContainer(sel.containers?.[sel.containers.length - 1] ?? '')
        }
      })
      .catch((e) => setError(errMsg(e)))
      .finally(() => setPodsLoaded(true))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [name])

  const current = pods.find((p) => p.name === pod)

  useEffect(() => {
    if (!pod) return
    const ctl = new AbortController()
    setLines([])
    setError('')
    setRunning(true)
    let buf: string[] = []
    let timer: ReturnType<typeof setTimeout> | null = null
    const flush = () => {
      timer = null
      const chunk = buf
      buf = []
      setLines((prev) => [...prev, ...chunk].slice(-5000))
    }
    const qs = new URLSearchParams({ pod, tail: String(tail), follow: String(follow), previous: String(previous) })
    if (container) qs.set('container', container)
    if (current?.namespace) qs.set('namespace', current.namespace)
    streamLines(
      `/api/v1/apps/${name}/logs?${qs}`,
      (l) => {
        buf.push(l)
        if (!timer) timer = setTimeout(flush, 100)
      },
      ctl.signal,
    )
      .catch((e) => !ctl.signal.aborted && setError(errMsg(e)))
      .finally(() => {
        setRunning(false)
        if (timer) clearTimeout(timer)
        if (buf.length) flush()
      })
    return () => {
      ctl.abort()
      if (timer) clearTimeout(timer)
    }
  }, [name, pod, container, follow, previous, tail, current?.namespace])

  useEffect(() => {
    const el = box.current
    if (el && stick.current) el.scrollTop = el.scrollHeight
  }, [lines])

  if (!podsLoaded) return <Loading label="Loading pods…" />
  if (!pods.length && !error) return <EmptyState title="No pods" body="This application has no running pods (yet)." />
  return (
    <>
      <div className="page-actions" style={{ marginBottom: 12, flexWrap: 'wrap' }}>
        <select aria-label="Pod" value={pod} onChange={(e) => { setPod(e.target.value); const p = pods.find((x) => x.name === e.target.value); setContainer(p?.containers?.[p.containers.length - 1] ?? '') }}>
          {pods.map((p) => <option key={p.uid} value={p.name}>{p.name} ({p.phase})</option>)}
        </select>
        <select aria-label="Container" value={container} onChange={(e) => setContainer(e.target.value)}>
          {(current?.containers ?? []).map((c) => <option key={c} value={c}>{c}</option>)}
        </select>
        <select aria-label="Lines" value={tail} onChange={(e) => setTail(Number(e.target.value))}>
          {[100, 300, 1000, 5000].map((n) => <option key={n} value={n}>last {n}</option>)}
        </select>
        <label className="checkbox"><input type="checkbox" checked={follow} onChange={(e) => setFollow(e.target.checked)} /> Follow {follow && running && <span className="dot dot--ok" aria-label="streaming" />}</label>
        <label className="checkbox"><input type="checkbox" checked={previous} onChange={(e) => setPrevious(e.target.checked)} /> Previous container</label>
        <button type="button" className="btn" onClick={() => setLines([])}>Clear</button>
      </div>
      {error && <p className="error" role="alert">{error}</p>}
      <pre
        ref={box}
        className="mono"
        aria-live="off"
        onScroll={(e) => {
          const el = e.currentTarget
          stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40
        }}
        style={{ background: '#0a0f15', color: '#d6e2f0', padding: 12, borderRadius: 8, height: 460, overflow: 'auto', fontSize: '0.78rem', margin: 0, whiteSpace: 'pre-wrap', wordBreak: 'break-all' }}
      >
        {lines.length ? lines.join('\n') : running ? 'Waiting for output…' : 'No log output.'}
      </pre>
    </>
  )
}

function History({ app, canRollback, onRollback, busy }: { app: App; canRollback: boolean; onRollback: (rev: string) => void; busy: boolean }) {
  const h = app.status.history ?? []
  const [target, setTarget] = useState<string | null>(null)
  if (!h.length) return <EmptyState title="No syncs yet" body="Each sync is recorded here with its revision, trigger and result." />
  return (
    <>
      <div className="table-wrap">
        <table className="data">
          <thead><tr><th>When</th><th>Revision</th><th>Trigger</th><th>By</th><th>Result</th><th /></tr></thead>
          <tbody>
            {h.map((x, i) => (
              <tr key={i}>
                <td title={x.at}>{ago(x.at)}</td>
                <td className="mono">{shortRev(x.revision)}</td>
                <td>{x.trigger}</td>
                <td>{x.actor}</td>
                <td><span className={x.result === 'Succeeded' ? 'badge badge--running' : 'badge badge--failed'}>{x.result}</span><div className="muted">{x.message}</div></td>
                <td>
                  {canRollback && x.result === 'Succeeded' && x.revision !== app.status.synced_revision && (
                    <button type="button" className="btn" disabled={busy} onClick={() => setTarget(x.revision)}>Roll back to this</button>
                  )}
                  {x.revision === app.status.synced_revision && x.result === 'Succeeded' && <span className="muted">current</span>}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {target && (
        <div className="modal-backdrop">
          <div className="modal" role="dialog" aria-modal="true" aria-label="Roll back">
            <h2>Roll back to {shortRev(target)}?</h2>
            <p>The cluster is synced to that commit and <strong>automated sync is turned off</strong>, so Git's newer commits are not re-applied until you enable it again.</p>
            <div className="drawer-actions">
              <button type="button" className="btn" onClick={() => setTarget(null)}>Cancel</button>
              <button type="button" className="btn btn--primary" onClick={() => { const r = target; setTarget(null); onRollback(r) }}>Roll back</button>
            </div>
          </div>
        </div>
      )}
    </>
  )
}
