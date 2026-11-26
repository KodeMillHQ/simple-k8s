import { Navigate, Route, Routes } from 'react-router-dom'
import { useAuth } from './auth'
import Layout from './components/Layout'
import LoginPage from './pages/LoginPage'
import ClusterPage from './pages/ClusterPage'
import WorkloadsPage from './pages/WorkloadsPage'
import PodsPage from './pages/PodsPage'
import NodesPage from './pages/NodesPage'
import AuditPage from './pages/AuditPage'
import AdminUsersPage from './pages/AdminUsersPage'
import YamlApplyPage from './pages/YamlApplyPage'
import RoleBindingsPage from './pages/RoleBindingsPage'
import SafetyPoliciesPage from './pages/SafetyPoliciesPage'
import AppearancePage from './pages/AppearancePage'
import SettingsPage from './pages/SettingsPage'
import AuthCallbackPage from './pages/AuthCallbackPage'
import ReposPage from './pages/ReposPage'
import CredentialsPage from './pages/CredentialsPage'
import KodemillAppsPage from './pages/KodemillAppsPage'
import AboutPage from './pages/AboutPage'
import AppsPage from './pages/AppsPage'
import AppDetailPage from './pages/AppDetailPage'
import AdminRolesPage from './pages/AdminRolesPage'
import AdminTokensPage from './pages/AdminTokensPage'

function Protected({ children }: { children: React.ReactNode }) {
  const { token } = useAuth()
  if (!token) return <Navigate to="/login" replace />
  return <>{children}</>
}

export default function App() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route path="/auth/callback" element={<AuthCallbackPage />} />
      <Route
        path="/"
        element={
          <Protected>
            <Layout />
          </Protected>
        }
      >
        <Route index element={<ClusterPage />} />
        <Route path="workloads" element={<WorkloadsPage />} />
        <Route path="workloads/:kind/:namespace/:name" element={<WorkloadsPage />} />
        <Route path="pods" element={<PodsPage />} />
        <Route path="pods/:namespace/:name" element={<PodsPage />} />
        <Route path="yaml" element={<YamlApplyPage />} />
        <Route path="nodes" element={<NodesPage />} />
        <Route path="nodes/:name" element={<NodesPage />} />
        <Route path="audit" element={<AuditPage />} />
        <Route path="kodemill" element={<KodemillAppsPage />} />
        <Route path="about" element={<AboutPage />} />
        <Route path="apps" element={<AppsPage />} />
        <Route path="apps/:name" element={<AppDetailPage />} />
        <Route path="repos" element={<ReposPage />} />
        <Route path="admin/users" element={<AdminUsersPage />} />
        <Route path="admin/roles" element={<AdminRolesPage />} />
        <Route path="admin/tokens" element={<AdminTokensPage />} />
        <Route path="admin/bindings" element={<RoleBindingsPage />} />
        <Route path="admin/policies" element={<SafetyPoliciesPage />} />
        <Route path="settings" element={<SettingsPage />} />
        <Route path="settings/credentials" element={<CredentialsPage />} />
        <Route path="settings/repositories" element={<ReposPage inSettings />} />
        <Route path="settings/appearance" element={<AppearancePage />} />
      </Route>
    </Routes>
  )
}