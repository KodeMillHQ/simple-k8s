import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'
import { api, type User } from './api'

type AuthCtx = {
  user: User | null
  token: string | null
  login: (email: string, password: string) => Promise<void>
  bootstrap: (email: string, displayName: string, password: string) => Promise<void>
  logout: () => void
  can: (perm: string) => boolean
}

const Ctx = createContext<AuthCtx | null>(null)

export function AuthProvider({ children }: { children: ReactNode }) {
  const [token, setToken] = useState<string | null>(() => localStorage.getItem('token'))
  const [user, setUser] = useState<User | null>(null)

  useEffect(() => {
    if (!token) return
    api<User>('/api/v1/me')
      .then(setUser)
      .catch(() => {
        localStorage.removeItem('token')
        setToken(null)
      })
  }, [token])

  const login = useCallback(async (email: string, password: string) => {
    const data = await api<{ token: string; user: User }>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ email, password }),
    })
    localStorage.setItem('token', data.token)
    setToken(data.token)
    setUser(data.user)
  }, [])

  const bootstrap = useCallback(async (email: string, displayName: string, password: string) => {
    const data = await api<{ token: string; user: User }>('/api/v1/auth/bootstrap', {
      method: 'POST',
      body: JSON.stringify({ email, display_name: displayName, password }),
    })
    localStorage.setItem('token', data.token)
    setToken(data.token)
    setUser(data.user)
  }, [])

  const logout = useCallback(() => {
    localStorage.removeItem('token')
    setToken(null)
    setUser(null)
  }, [])

  const can = useCallback(
    (perm: string) =>
      (user?.permissions ?? []).some(
        (p) => p === '*' || p === perm || (p.endsWith(':*') && perm.startsWith(p.slice(0, -1))),
      ),
    [user],
  )

  const value = useMemo(
    () => ({ user, token, login, bootstrap, logout, can }),
    [user, token, login, bootstrap, logout, can],
  )

  return <Ctx.Provider value={value}>{children}</Ctx.Provider>
}

export function useAuth() {
  const ctx = useContext(Ctx)
  if (!ctx) throw new Error('useAuth outside provider')
  return ctx
}