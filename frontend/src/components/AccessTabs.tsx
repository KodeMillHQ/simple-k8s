import { Link, useLocation } from 'react-router-dom'

const tabs = [
  { to: '/admin/users', label: 'People' },
  { to: '/admin/roles', label: 'Roles' },
  { to: '/admin/tokens', label: 'API tokens' },
]

export default function AccessTabs() {
  const { pathname } = useLocation()
  return (
    <nav className="settings-tabs" aria-label="Access management">
      {tabs.map((t) => (
        <Link key={t.to} to={t.to} aria-current={pathname === t.to ? 'page' : undefined}>
          {t.label}
        </Link>
      ))}
    </nav>
  )
}
