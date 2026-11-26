import { Link, useLocation } from 'react-router-dom'
import { useAuth } from '../auth'

const tabs = [
  { to: '/settings', label: 'Cluster access', perm: '', match: (path: string) => path === '/settings' },
  { to: '/settings/credentials', label: 'Credentials', perm: 'repos:read', match: (path: string) => path.startsWith('/settings/credentials') },
  { to: '/settings/repositories', label: 'Repositories', perm: 'repos:read', match: (path: string) => path.startsWith('/settings/repositories') },
  { to: '/settings/appearance', label: 'Appearance', perm: '', match: (path: string) => path.startsWith('/settings/appearance') },
]

export default function SettingsTabs() {
  const { pathname } = useLocation()
  const { can } = useAuth()
  return (
    <nav className="settings-tabs" aria-label="Settings">
      {tabs.filter((t) => !t.perm || can(t.perm)).map((tab) => {
        const current = tab.match(pathname)
        return (
          <Link key={tab.to} to={tab.to} aria-current={current ? 'page' : undefined}>
            {tab.label}
          </Link>
        )
      })}
    </nav>
  )
}
