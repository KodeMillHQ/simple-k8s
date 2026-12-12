import { useEffect, useState } from 'react'
import { api, errMsg } from '../api'
import PageHeader from '../components/PageHeader'

type About = {
  name: string
  version: string
  revision?: string
  go_version: string
  started_at: string
  uptime_seconds: number
  oidc_enabled: boolean
  home_cluster?: string
  namespace?: string
  counts?: Record<string, number>
}

function uptime(s: number) {
  const d = Math.floor(s / 86400), h = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60)
  return d ? `${d}d ${h}h` : h ? `${h}h ${m}m` : `${m}m`
}

const links = [
  { label: 'KodeMill', url: 'https://kodemill.com' },
  { label: 'KodeMill Store', url: 'https://store.kodemill.com' },
  { label: 'Contact & support', url: 'https://kodemill.com/contact/' },
  { label: 'Privacy policy', url: 'https://kodemill.com/privacy.html' },
  { label: 'Terms & conditions', url: 'https://kodemill.com/terms.html' },
]

export default function AboutPage() {
  const [a, setA] = useState<About | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    api<About>('/api/v1/about').then(setA).catch((e) => setError(errMsg(e)))
  }, [])

  return (
    <>
      <PageHeader title="About" subtitle="Simple K8S is a safe Kubernetes operations dashboard with GitOps, built by KodeMill." />
      {error && <p className="error panel" role="alert">{error}</p>}
      <div className="settings-stack">
        <section className="panel" aria-labelledby="about-app">
          <h2 id="about-app">Simple K8S</h2>
          <p className="settings-lead">
            Dashboard roles on top of Kubernetes RBAC, safety guardrails for risky changes, and Git-driven applications that keep a cluster in line with a repository.
            Users, roles, repositories and applications are stored as Kubernetes resources; Postgres holds the audit log.
          </p>
          {!a && !error && <p className="muted">Loading…</p>}
          {a && (
            <div className="table-wrap">
              <table className="data about-table">
                <thead>
                  <tr><th scope="col">Detail</th><th scope="col">Value</th></tr>
                </thead>
                <tbody>
                  <tr><th scope="row">Version</th><td className="mono">{a.version}{a.revision ? ` · ${a.revision}` : ''}</td></tr>
                  <tr><th scope="row">Runtime</th><td className="mono">{a.go_version}</td></tr>
                  <tr><th scope="row">API uptime</th><td>{uptime(a.uptime_seconds)} <span className="muted">(since {new Date(a.started_at).toLocaleString()})</span></td></tr>
                  <tr><th scope="row">License</th><td>Apache-2.0 · created by <a href="https://kodemill.com" target="_blank" rel="noopener noreferrer">KodeMill</a></td></tr>
                  <tr><th scope="row">Single sign-on</th><td>{a.oidc_enabled ? 'Enabled' : 'Not configured'}</td></tr>
                  {a.home_cluster && <tr><th scope="row">Home cluster</th><td className="mono">{a.home_cluster}</td></tr>}
                  {a.namespace && <tr><th scope="row">Namespace</th><td className="mono">{a.namespace}</td></tr>}
                  {a.counts && (
                    <tr>
                      <th scope="row">In this install</th>
                      <td>{Object.entries(a.counts).map(([k, v]) => `${v} ${v === 1 ? k.replace(/ies$/, 'y').replace(/s$/, '') : k}`).join(' · ')}</td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          )}
        </section>

        <section className="panel" aria-labelledby="about-km">
          <h2 id="about-km">KodeMill</h2>
          <p className="settings-lead">
            KodeMill is an independent software studio in Beirut, Lebanon, building privacy-first apps with no ads and no selling of data.
            See the full list of apps at <a href="https://kodemill.com" target="_blank" rel="noopener noreferrer">kodemill.com</a>.
          </p>
          <div className="role-chips">
            {links.map((l) => (
              <a key={l.url} className="btn" href={l.url} target="_blank" rel="noopener noreferrer" style={{ textDecoration: 'none' }}>{l.label} ↗</a>
            ))}
          </div>
        </section>
      </div>
    </>
  )
}
