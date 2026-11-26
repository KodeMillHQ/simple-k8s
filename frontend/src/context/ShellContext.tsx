import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'

type Density = 'comfort' | 'compact'
export type ThemeChoice = 'light' | 'dark' | 'system'
export type ResolvedTheme = 'light' | 'dark'

type ShellCtx = {
  density: Density
  setDensity: (d: Density) => void
  theme: ThemeChoice
  setTheme: (t: ThemeChoice) => void
  resolvedTheme: ResolvedTheme
  navOpen: boolean
  setNavOpen: (open: boolean) => void
}

const Ctx = createContext<ShellCtx | null>(null)

function stored<T extends string>(key: string, fallback: T, allowed: readonly T[]): T {
  const raw = localStorage.getItem(key)
  return raw && (allowed as readonly string[]).includes(raw) ? (raw as T) : fallback
}

function systemTheme(): ResolvedTheme {
  return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
}

export function ShellProvider({ children }: { children: ReactNode }) {
  const [density, setDensityState] = useState<Density>(() => stored('k8s-editor-density', 'comfort', ['comfort', 'compact']))
  const [theme, setThemeState] = useState<ThemeChoice>(() => stored('k8s-editor-theme', 'system', ['light', 'dark', 'system']))
  const [resolvedTheme, setResolvedTheme] = useState<ResolvedTheme>('dark')
  const [navOpen, setNavOpen] = useState(false)

  function setDensity(d: Density) {
    localStorage.setItem('k8s-editor-density', d)
    setDensityState(d)
  }

  function setTheme(t: ThemeChoice) {
    localStorage.setItem('k8s-editor-theme', t)
    setThemeState(t)
  }

  useEffect(() => {
    const apply = () => {
      const next = theme === 'system' ? systemTheme() : theme
      setResolvedTheme(next)
      document.documentElement.dataset.theme = next
    }
    apply()
    if (theme !== 'system') return
    const media = window.matchMedia('(prefers-color-scheme: dark)')
    media.addEventListener('change', apply)
    return () => media.removeEventListener('change', apply)
  }, [theme])

  const value = useMemo(
    () => ({ density, setDensity, theme, setTheme, resolvedTheme, navOpen, setNavOpen }),
    [density, theme, resolvedTheme, navOpen],
  )
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>
}

export function useShell() {
  const ctx = useContext(Ctx)
  if (!ctx) throw new Error('useShell outside provider')
  return ctx
}
