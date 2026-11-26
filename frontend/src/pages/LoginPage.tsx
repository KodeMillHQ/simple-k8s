import { FormEvent, useEffect, useState } from 'react'
import { Navigate, useSearchParams } from 'react-router-dom'
import { api } from '../api'
import { useAuth } from '../auth'

export default function LoginPage() {
  const { login, bootstrap, token } = useAuth()
  const [params] = useSearchParams()
  const [oidc, setOidc] = useState<{ enabled: boolean; login_url?: string }>({ enabled: false })
  const [mode, setMode] = useState<'login' | 'bootstrap'>('login')
  const [email, setEmail] = useState('')
  const [displayName, setDisplayName] = useState('Platform Admin')
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)

  useEffect(() => {
    api<{ enabled: boolean; login_url?: string }>('/api/v1/auth/oidc/config')
      .then(setOidc)
      .catch(() => setOidc({ enabled: false }))
  }, [])

  useEffect(() => {
    const err = params.get('error')
    if (err) setError(err)
  }, [params])

  if (token) return <Navigate to="/" replace />

  async function onSubmit(e: FormEvent) {
    e.preventDefault()
    setError('')
    setLoading(true)
    try {
      if (mode === 'bootstrap') {
        await bootstrap(email, displayName, password)
      } else {
        await login(email, password)
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed')
    } finally {
      setLoading(false)
    }
  }

  return (
    <div className="login-screen">
      <form className="login-card" onSubmit={onSubmit}>
        <p className="eyebrow">Safe operations</p>
        <h1>Simple K8S</h1>
        <p className="lede">
          Look at the cluster first. Change it only after a dry-run, and only as the Kubernetes user your role is allowed to impersonate.
        </p>
        <label>
          Email
          <input value={email} onChange={(e) => setEmail(e.target.value)} type="email" required />
        </label>
        {mode === 'bootstrap' && (
          <label>
            Display name
            <input value={displayName} onChange={(e) => setDisplayName(e.target.value)} required />
          </label>
        )}
        <label>
          Password
          <input value={password} onChange={(e) => setPassword(e.target.value)} type="password" required />
        </label>
        {error && <p className="error">{error}</p>}
        {oidc.enabled && mode === 'login' && (
          <button
            type="button"
            className="btn"
            onClick={() => {
              window.location.href = oidc.login_url ?? '/api/v1/auth/oidc/login'
            }}
          >
            Sign in with SSO
          </button>
        )}
        <button type="submit" className="btn btn--primary" disabled={loading}>
          {loading ? 'Please wait…' : mode === 'bootstrap' ? 'Create admin' : 'Sign in'}
        </button>
        <button
          type="button"
          className="btn btn--ghost"
          onClick={() => setMode(mode === 'login' ? 'bootstrap' : 'login')}
        >
          {mode === 'login' ? 'First install? Bootstrap admin' : 'Back to sign in'}
        </button>
      </form>
    </div>
  )
}