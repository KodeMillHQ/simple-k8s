import { useEffect, useState } from 'react'
import { Link, Outlet, useLocation } from 'react-router-dom'
import { api } from '../api'
import { useAuth } from '../auth'
import { changesEvent, type ChangeRequest } from '../lib/changes'
import { useShell } from '../context/ShellContext'
import { useClusters } from '../hooks/useCluster'
import TopBar from './TopBar'

type NavItem = { to: string; label: string; perm: string; icon: string; match?: (path: string) => boolean; external?: boolean }

const operations: NavItem[] = [
  { to: '/', label: 'Overview', perm: 'clusters:read', icon: '◉' },
  { to: '/workloads', label: 'Workloads', perm: 'workloads:read', icon: '▣', match: (p) => p.startsWith('/workloads') },
  { to: '/pods', label: 'Pods', perm: 'workloads:read', icon: '⬡', match: (p) => p.startsWith('/pods') },
  { to: '/nodes', label: 'Nodes', perm: 'nodes:read', icon: '▤' },
  { to: '/yaml', label: 'Apply', perm: 'workloads:write', icon: '⌘' },
]

const gitops: NavItem[] = [
  { to: '/apps', label: 'Applications', perm: 'apps:read', icon: '⟳', match: (p) => p.startsWith('/apps') },
  { to: '/repos', label: 'Repositories', perm: 'repos:read', icon: '⎇' },
]

const kodemill: NavItem[] = [
  { to: 'https://kodemill.com', label: 'KodeMill apps', perm: '', icon: '✦', external: true },
  { to: '/about', label: 'About', perm: '', icon: 'ⓘ' },
]

const platform: NavItem[] = [
  { to: '/approvals', label: 'Approvals', perm: 'changes:any', icon: '✓' },
  { to: '/settings', label: 'Settings', perm: 'clusters:read', icon: '⚙', match: (p) => p === '/settings' || p.startsWith('/settings/') },
  { to: '/audit', label: 'Audit', perm: 'audit:read', icon: '◎' },
]

const admin: NavItem[] = [
  { to: '/admin/users', label: 'Access', perm: 'users:manage', icon: '◌', match: (p) => p === '/admin/users' || p === '/admin/roles' || p === '/admin/tokens' },
  { to: '/admin/bindings', label: 'Who can act', perm: 'clusters:manage', icon: '⛓' },
  { to: '/admin/policies', label: 'Guardrails', perm: 'policies:manage', icon: '◆' },
]

function isActive(item: NavItem, path: string) {
  if (item.match) return item.match(path)
  if (item.to === '/') return path === '/'
  return path === item.to || path.startsWith(item.to + '/')
}

/** How many change requests wait for this person's decision. */
function useWaitingApprovals(enabled: boolean) {
  const [count, setCount] = useState(0)
  useEffect(() => {
    if (!enabled) return
    const load = () =>
      api<ChangeRequest[]>('/api/v1/changes')
        .then((list) => setCount((list ?? []).filter((c) => c.can_approve).length))
        .catch(() => setCount(0))
    load()
    const timer = setInterval(load, 60_000)
    window.addEventListener(changesEvent, load)
    return () => {
      clearInterval(timer)
      window.removeEventListener(changesEvent, load)
    }
  }, [enabled])
  return count
}

function NavLinks({ items, can, path, counts }: { items: NavItem[]; can: (p: string) => boolean; path: string; counts?: Record<string, number> }) {
  const visible = items.filter((n) => !n.perm || can(n.perm))
  if (!visible.length) return null
  return (
    <>
      {visible.map((n) =>
        n.external ? (
          <a key={n.to} href={n.to} target="_blank" rel="noopener noreferrer" className="nav-item">
            <span className="icon" aria-hidden>
              {n.icon}
            </span>
            {n.label}
            <span aria-label="opens kodemill.com in a new tab"> ↗</span>
          </a>
        ) : (
        <Link
          key={n.to}
          to={n.to}
          className={`nav-item${isActive(n, path) ? ' active' : ''}`}
          aria-current={isActive(n, path) ? 'page' : undefined}
        >
          <span className="icon" aria-hidden>
            {n.icon}
          </span>
          {n.label}
          {(counts?.[n.to] ?? 0) > 0 && (
            <span className="nav-count">
              {counts![n.to]}
              <span className="sr-only"> waiting for your decision</span>
            </span>
          )}
        </Link>
        ),
      )}
    </>
  )
}

export default function Layout() {
  const { user, logout, can } = useAuth()
  const [confirmLogout, setConfirmLogout] = useState(false)
  const { density, navOpen, setNavOpen } = useShell()
  const loc = useLocation()
  const { selectedId } = useClusters()
  // people with only per-application grants still need the Applications entry
  const hasAppGrants = Object.keys(user?.app_permissions ?? {}).length > 0
  const canNav = (perm: string) => can(perm) || (perm === 'apps:read' && hasAppGrants)
  const mayApprove = can('changes:approve')
  const canTrust = (perm: string) => (perm === 'changes:any' ? mayApprove || can('workloads:write') : can(perm))
  const waiting = useWaitingApprovals(mayApprove)

  useEffect(() => {
    if (!confirmLogout) return
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && setConfirmLogout(false)
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [confirmLogout])

  useEffect(() => {
    setNavOpen(false)
  }, [loc.pathname, setNavOpen])

  return (
    <div className={`app density-${density}${navOpen ? ' nav-open' : ''}`}>
      <a className="skip-link" href="#main">
        Skip to content
      </a>
      <aside className="sidebar" aria-label="Primary navigation">
        <div className="brand">
          <span className="brand-mark" aria-hidden>
            ⎈
          </span>
          <div>
            <strong>Simple K8S</strong>
            <p>See it, then change it</p>
          </div>
        </div>

        <nav className="nav-group" aria-label="KodeMill">
          <p className="nav-group-label">KodeMill</p>
          <NavLinks items={kodemill} can={can} path={loc.pathname} />
        </nav>

        <nav className="nav-group" aria-label="Operations">
          <p className="nav-group-label">Cluster</p>
          <NavLinks items={operations} can={can} path={loc.pathname} />
        </nav>

        {gitops.some((n) => canNav(n.perm)) && (
          <nav className="nav-group" aria-label="GitOps">
            <p className="nav-group-label">GitOps</p>
            <NavLinks items={gitops} can={canNav} path={loc.pathname} />
          </nav>
        )}

        <nav className="nav-group" aria-label="Platform">
          <p className="nav-group-label">Trust</p>
          <NavLinks items={platform} can={canTrust} path={loc.pathname} counts={{ '/approvals': waiting }} />
        </nav>

        {admin.some((n) => can(n.perm)) && (
          <nav className="nav-group" aria-label="Administration">
            <p className="nav-group-label">Admin</p>
            <NavLinks items={admin} can={can} path={loc.pathname} />
          </nav>
        )}

        <footer className="sidebar-foot">
          <span className="mono">{user?.display_name}</span>
          <span className="roles">{user?.roles?.join(' · ')}</span>
          <button type="button" className="btn btn--ghost" style={{ marginTop: '0.5rem', paddingLeft: 0 }} onClick={() => setConfirmLogout(true)}>
            Sign out
          </button>
        </footer>
      </aside>

      <TopBar />

      <main className="main" id="main">
        <div className="main-inner">
          {/* lists start empty for another cluster, so a row can never belong to the previous one */}
          <Outlet key={/^\/(workloads|pods|nodes)/.test(loc.pathname) ? selectedId : undefined} />
        </div>
      </main>
      {confirmLogout && (
        <div className="modal-backdrop" onClick={() => setConfirmLogout(false)}>
          <div className="modal" role="alertdialog" aria-modal="true" aria-labelledby="logout-title" onClick={(e) => e.stopPropagation()}>
            <h2 id="logout-title">Sign out?</h2>
            <p>You are signed in as <strong>{user?.display_name}</strong>. You will need to sign in again to continue.</p>
            <div className="drawer-actions">
              <button type="button" className="btn" autoFocus onClick={() => setConfirmLogout(false)}>Cancel</button>
              <button type="button" className="btn btn--primary" onClick={logout}>Sign out</button>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}