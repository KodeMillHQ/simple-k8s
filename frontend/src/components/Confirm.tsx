import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react'

export type ConfirmOptions = {
  title: string
  body?: ReactNode
  confirmLabel?: string // default "Delete"
  cancelLabel?: string // default "Cancel"
  danger?: boolean // default true: red confirm button
}

type Pending = ConfirmOptions & { resolve: (ok: boolean) => void }
const Ctx = createContext<((o: ConfirmOptions) => Promise<boolean>) | null>(null)

/** In-app replacement for window.confirm(): `if (!(await confirm({...}))) return`. */
export function ConfirmProvider({ children }: { children: ReactNode }) {
  const [pending, setPending] = useState<Pending | null>(null)
  const opener = useRef<HTMLElement | null>(null)
  const cancelBtn = useRef<HTMLButtonElement>(null)
  const confirmBtn = useRef<HTMLButtonElement>(null)

  const ask = useCallback((o: ConfirmOptions) => {
    opener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
    return new Promise<boolean>((resolve) => setPending({ ...o, resolve }))
  }, [])

  const close = useCallback(
    (ok: boolean) => {
      pending?.resolve(ok)
      setPending(null)
      opener.current?.focus() // put keyboard focus back where the user was
    },
    [pending],
  )

  useEffect(() => {
    if (!pending) return
    cancelBtn.current?.focus() // the safe choice is focused by default
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault()
        close(false)
      } else if (e.key === 'Tab') {
        // keep focus inside the dialog
        const first = cancelBtn.current
        const last = confirmBtn.current
        if (e.shiftKey && document.activeElement === first) {
          e.preventDefault()
          last?.focus()
        } else if (!e.shiftKey && document.activeElement === last) {
          e.preventDefault()
          first?.focus()
        }
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [pending, close])

  const danger = pending?.danger ?? true
  return (
    <Ctx.Provider value={ask}>
      {children}
      {pending && (
        <div className="modal-backdrop" onMouseDown={(e) => e.target === e.currentTarget && close(false)}>
          <div className="modal confirm-dialog" role="alertdialog" aria-modal="true" aria-labelledby="confirm-title" aria-describedby="confirm-body">
            <h2 id="confirm-title">{pending.title}</h2>
            {pending.body && <div id="confirm-body" className="confirm-body">{pending.body}</div>}
            <div className="drawer-actions">
              <button ref={cancelBtn} type="button" className="btn" onClick={() => close(false)}>{pending.cancelLabel ?? 'Cancel'}</button>
              <button ref={confirmBtn} type="button" className={`btn ${danger ? 'btn--danger-solid' : 'btn--primary'}`} onClick={() => close(true)}>
                {pending.confirmLabel ?? 'Delete'}
              </button>
            </div>
          </div>
        </div>
      )}
    </Ctx.Provider>
  )
}

export function useConfirm() {
  const c = useContext(Ctx)
  if (!c) throw new Error('useConfirm outside ConfirmProvider')
  return c
}
