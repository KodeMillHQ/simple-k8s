import { useEffect, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useAuth } from '../auth'
import { api, type ClusterHealth } from '../api'
import Segmented from './Segmented'
import { useShell } from '../context/ShellContext'
import { envBadgeForName } from '../lib/ui'
import { useClusters } from '../hooks/useCluster'

export default function TopBar() {
  const { clusters, selectedId, select } = useClusters()
  const { can } = useAuth()
  const navigate = useNavigate()
  const canAdd = can('clusters:manage')
  const { theme, setTheme, setNavOpen, navOpen } = useShell()
  const [health, setHealth] = useState<ClusterHealth | null>(null)
  const [apiOk, setApiOk] = useState(true)

  const active = clusters.find((c) => c.id === selectedId)
  const badge = active ? envBadgeForName(active.name) : null

  useEffect(() => {
    if (!selectedId) {
      setHealth(null)
      return
    }
    api<ClusterHealth>(`/api/v1/clusters/${selectedId}/health`)
      .then((h) => {
        setHealth(h)
        setApiOk(true)
      })
      .catch(() => {
        setHealth(null)
        setApiOk(false)
      })
  }, [selectedId])

  return (
    <header className={`topbar${badge?.label === 'Prod' ? ' topbar--prod' : ''}`}>
      <button type="button" className="btn menu-btn" aria-expanded={navOpen} onClick={() => setNavOpen(!navOpen)}>
        Menu
      </button>
      <div className="cluster-switcher">
        <label htmlFor="global-cluster-select">Cluster</label>
        <div className="cluster-select" role="group" aria-label="Active cluster">
          <div className="cluster-select-label">
            {badge && <span className={badge.className}>{badge.label}</span>}
            <span className="mono">{active?.name ?? 'No cluster'}</span>
            <span aria-hidden>▾</span>
          </div>
          <select
            id="global-cluster-select"
            value={selectedId ?? ''}
            onChange={(e) => {
              if (e.target.value === '__add__') navigate('/settings?add=cluster')
              else select(e.target.value)
            }}
            disabled={clusters.length === 0 && !canAdd}
          >
            {clusters.length === 0 ? (
              <option value="">No cluster</option>
            ) : (
              clusters.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))
            )}
            {canAdd && <option value="__add__">＋ Add cluster…</option>}
          </select>
        </div>
      </div>

      <div className="topbar-health" aria-label="Cluster health summary">
        {badge?.label === 'Prod' && (
          <span className="health-pill health-pill--prod" role="status">
            Production. Changes affect live traffic.
          </span>
        )}
        <span className="health-pill">
          <span className={`dot ${apiOk ? 'dot--ok' : 'dot--bad'}`} aria-hidden />
          {apiOk ? 'Cluster reachable' : 'Cluster unreachable'}
        </span>
        {health?.node_count !== undefined && (
          <span className="health-pill">
            <span
              className={`dot ${health.ready_nodes === health.node_count ? 'dot--ok' : 'dot--warn'}`}
              aria-hidden
            />
            {health.ready_nodes}/{health.node_count} nodes ready
          </span>
        )}
        {health?.namespace_count !== undefined && (
          <span className="health-pill">
            <span className="dot dot--ok" aria-hidden />
            {health.namespace_count} namespaces
          </span>
        )}
        {!selectedId && (
          <Link to="/settings" className="health-pill" style={{ textDecoration: 'none' }}>
            Configure in Settings
          </Link>
        )}
      </div>

      <div className="topbar-tools">
        <Segmented
          label="Color theme"
          value={theme}
          onChange={setTheme}
          options={[
            { value: 'light', label: 'Light' },
            { value: 'dark', label: 'Dark' },
            { value: 'system', label: 'System' },
          ]}
        />
      </div>
    </header>
  )
}