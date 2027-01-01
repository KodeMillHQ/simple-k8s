import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, errMsg } from '../api'

type Item = {
  severity: 'critical' | 'warning'
  code: string
  kind: string
  namespace: string
  name: string
  title: string
  detail: string
  pods?: number
  pod?: string
}
type Report = { items: Item[]; skipped: string[]; truncated: boolean }

const shownAtFirst = 8

function linkFor(it: Item) {
  const path = (...parts: string[]) => '/' + parts.map(encodeURIComponent).join('/')
  if (it.kind === 'Node') return path('nodes', it.name)
  if (['Deployment', 'StatefulSet', 'DaemonSet', 'Job', 'CronJob'].includes(it.kind)) return path('workloads', it.kind, it.namespace, it.name)
  if (it.pod) return path('pods', it.namespace, it.pod)
  return null
}

/** The start of the day: everything that is broken in the chosen cluster, worst first. */
export default function AttentionPanel({ clusterId, clusterName }: { clusterId: string; clusterName: string }) {
  const [report, setReport] = useState<Report | null>(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const [all, setAll] = useState(false)

  const load = useCallback(() => {
    let current = true
    setLoading(true)
    setError('')
    api<Report>(`/api/v1/clusters/${clusterId}/attention`)
      .then((r) => current && setReport(r))
      .catch((e) => {
        if (!current) return
        setReport(null)
        setError(errMsg(e))
      })
      .finally(() => current && setLoading(false))
    return () => {
      current = false
    }
  }, [clusterId])

  useEffect(() => {
    setReport(null)
    setAll(false)
    return load()
  }, [load])

  const items = report?.items ?? []
  const broken = items.filter((it) => it.severity === 'critical').length

  return (
    <section className="panel panel--flush attention" aria-labelledby="attention-title" aria-busy={loading}>
      <header className="panel-header">
        <span id="attention-title">
          Needs attention in {clusterName}
          {items.length > 0 && (
            <span className="muted"> · {broken} broken, {items.length - broken} to check</span>
          )}
        </span>
        <button type="button" className="btn btn--ghost" onClick={load} disabled={loading}>
          {loading ? 'Checking…' : 'Check again'}
        </button>
      </header>
      {loading && !report && <p className="attention-note muted">Checking pods, workloads, volumes and nodes…</p>}
      {error && <p className="attention-note error" role="alert">The cluster could not be checked: {error}</p>}
      {report && items.length === 0 && (
        <p className="attention-note">
          <span className="badge badge--running">All good</span> Nothing {report.skipped.length > 0 ? 'we could read ' : ''}needs attention right now.
        </p>
      )}
      {items.length > 0 && (
        <ul className="attention-list">
          {(all ? items : items.slice(0, shownAtFirst)).map((it) => {
            const to = linkFor(it)
            const body = (
              <>
                <span className={it.severity === 'critical' ? 'badge badge--failed' : 'badge badge--pending'}>
                  {it.severity === 'critical' ? 'Broken' : 'Check'}
                </span>
                <span className="attention-text">
                  <strong>{it.title}</strong>
                  <span>{it.detail}</span>
                </span>
                <span className="attention-where">
                  <span className="mono">{it.name}</span>
                  <span className="muted">
                    {it.kind}
                    {it.namespace && ` · ${it.namespace}`}
                    {(it.pods ?? 0) > 1 && ` · ${it.pods} pods`}
                  </span>
                </span>
              </>
            )
            return (
              <li key={`${it.kind}/${it.namespace}/${it.name}/${it.code}/${it.title}`}>
                {to ? <Link className="attention-row" to={to}>{body}</Link> : <div className="attention-row">{body}</div>}
              </li>
            )
          })}
        </ul>
      )}
      {!all && items.length > shownAtFirst && (
        <button type="button" className="btn btn--ghost attention-more" onClick={() => setAll(true)}>
          Show all {items.length}
        </button>
      )}
      {report?.truncated && all && <p className="attention-note muted">Only the first {items.length} are listed.</p>}
      {report && report.skipped.length > 0 && (
        <p className="attention-note muted">Not checked, because you may not read it: {report.skipped.join(', ')}.</p>
      )}
    </section>
  )
}
