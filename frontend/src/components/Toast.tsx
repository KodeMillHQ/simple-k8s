import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from 'react'

type Kind = 'success' | 'error'
type Toast = { id: number; kind: Kind; title: string; body?: string }

const Ctx = createContext<{ success: (title: string, body?: string) => void; error: (title: string, body?: string) => void } | null>(null)

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<Toast[]>([])
  const next = useRef(1)

  const dismiss = useCallback((id: number) => setToasts((t) => t.filter((x) => x.id !== id)), [])
  const push = useCallback(
    (kind: Kind, title: string, body?: string) => {
      const id = next.current++
      setToasts((t) => [...t.slice(-3), { id, kind, title, body }])
      setTimeout(() => dismiss(id), kind === 'error' ? 9000 : 6000)
    },
    [dismiss],
  )
  const api = useMemo(() => ({ success: (t: string, b?: string) => push('success', t, b), error: (t: string, b?: string) => push('error', t, b) }), [push])

  return (
    <Ctx.Provider value={api}>
      {children}
      <div className="toast-stack" aria-live="polite">
        {toasts.map((t) => (
          <div key={t.id} className={`toast toast--${t.kind}`} role={t.kind === 'error' ? 'alert' : 'status'}>
            <span className="toast-icon" aria-hidden>{t.kind === 'success' ? '✓' : '✕'}</span>
            <div className="toast-text">
              <strong>{t.title}</strong>
              {t.body && <div>{t.body}</div>}
            </div>
            <button type="button" className="toast-close" aria-label="Dismiss" onClick={() => dismiss(t.id)}>×</button>
          </div>
        ))}
      </div>
    </Ctx.Provider>
  )
}

export function useToast() {
  const c = useContext(Ctx)
  if (!c) throw new Error('useToast outside ToastProvider')
  return c
}
