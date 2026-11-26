import { FormEvent, useEffect, useRef, useState } from 'react'
import { api, errMsg, type Cluster } from '../api'
import Drawer from './Drawer'
import { useToast } from './Toast'

type Ctx = { name: string; cluster: string; user: string; server: string }
type Probe = { version: string; nodes: number; warning?: string }
type Mode = 'kubeconfig' | 'token'

/** Adds a cluster (or, with `existing`, replaces its stored credentials). */
export default function AddClusterDrawer({
  existing,
  onClose,
  onDone,
}: {
  existing?: Cluster
  onClose: () => void
  onDone: (cluster: Cluster) => void
}) {
  const toast = useToast()
  const [mode, setMode] = useState<Mode>('kubeconfig')
  const [name, setName] = useState(existing?.name ?? '')
  const [description, setDescription] = useState(existing?.description ?? '')
  const [kubeconfig, setKubeconfig] = useState('')
  const [contexts, setContexts] = useState<Ctx[]>([])
  const [context, setContext] = useState('')
  const [server, setServer] = useState(existing?.server ?? '')
  const [token, setToken] = useState('')
  const [ca, setCa] = useState('')
  const [insecure, setInsecure] = useState(false)
  const [busy, setBusy] = useState<'' | 'test' | 'save'>('')
  const [error, setError] = useState('')
  const nameTouched = useRef(!!existing)
  const file = useRef<HTMLInputElement>(null)

  // look at a pasted kubeconfig: list its contexts so the right one can be picked
  useEffect(() => {
    setContexts([])
    if (mode !== 'kubeconfig' || kubeconfig.trim().length < 20) return
    const t = setTimeout(() => {
      api<{ contexts: Ctx[]; current: string }>('/api/v1/clusters/connect/inspect', { method: 'POST', body: JSON.stringify({ kubeconfig }) })
        .then((r) => {
          setContexts(r.contexts)
          setContext((c) => (r.contexts.some((x) => x.name === c) ? c : r.current || r.contexts[0]?.name || ''))
          setError('')
        })
        .catch((e) => setError(errMsg(e)))
    }, 400)
    return () => clearTimeout(t)
  }, [kubeconfig, mode])

  // suggest the context name as the cluster name until the user types their own
  useEffect(() => {
    if (!nameTouched.current && context) setName(context)
  }, [context])

  const body = (testOnly: boolean) =>
    JSON.stringify({
      name, description, mode, kubeconfig, context, server, token, ca,
      insecure_skip_tls_verify: insecure, test_only: testOnly,
    })
  const url = existing ? `/api/v1/clusters/${existing.id}/credentials` : '/api/v1/clusters/connect'
  const method = existing ? 'PUT' : 'POST'

  async function run(testOnly: boolean) {
    setBusy(testOnly ? 'test' : 'save')
    setError('')
    try {
      const res = await api<{ ok?: boolean; cluster?: Cluster; probe: Probe; server?: string }>(url, { method, body: body(testOnly) })
      const p = res.probe
      const detail = `Kubernetes ${p.version}${p.nodes ? ` · ${p.nodes} node${p.nodes === 1 ? '' : 's'}` : ''}`
      if (testOnly) {
        if (p.warning) toast.success('Connected', `${detail}. ${p.warning}`)
        else toast.success('Connection works', detail)
      } else if (res.cluster) {
        toast.success(existing ? 'Credentials updated' : `Added ${res.cluster.name}`, p.warning ? `${detail}. ${p.warning}` : detail)
        onDone(res.cluster)
      }
    } catch (e) {
      // a kubeconfig with several contexts answers 422 with the list to choose from
      try {
        const j = JSON.parse(e instanceof Error ? e.message : '') as { error?: string; contexts?: Ctx[] }
        if (j.contexts?.length) {
          setContexts(j.contexts)
          setError('This kubeconfig has several contexts — pick one below.')
          return
        }
      } catch {
        /* not JSON */
      }
      const msg = errMsg(e)
      setError(msg)
      toast.error(testOnly ? 'Connection failed' : 'Could not add the cluster', msg)
    } finally {
      setBusy('')
    }
  }

  function onFile(f?: File) {
    if (!f) return
    if (f.size > 512 * 1024) {
      setError('That file is too large to be a kubeconfig.')
      return
    }
    void f.text().then((t) => setKubeconfig(t))
  }

  function submit(e: FormEvent) {
    e.preventDefault()
    void run(false)
  }

  const ready = mode === 'kubeconfig' ? kubeconfig.trim().length > 0 && (!contexts.length || !!context) : server.trim() !== '' && token.trim() !== ''

  return (
    <Drawer title={existing ? `Update credentials · ${existing.name}` : 'Add cluster'} onClose={onClose}>
      <form onSubmit={submit}>
        <p className="hint">
          Credentials are stored as a Kubernetes Secret in the home cluster and never shown again. Only inline credentials are accepted — exec plugins and file paths are refused.
        </p>
        {!existing && (
          <label>
            Name <span className="muted">shown on this website</span>
            <input value={name} onChange={(e) => { nameTouched.current = true; setName(e.target.value) }} required maxLength={64} placeholder="production" />
          </label>
        )}
        <div className="segmented" role="group" aria-label="How to connect">
          <button type="button" aria-pressed={mode === 'kubeconfig'} onClick={() => setMode('kubeconfig')}>Paste kubeconfig</button>
          <button type="button" aria-pressed={mode === 'token'} onClick={() => setMode('token')}>Server &amp; token</button>
        </div>

        {mode === 'kubeconfig' ? (
          <>
            <label>
              Kubeconfig
              <textarea rows={9} className="mono" value={kubeconfig} onChange={(e) => setKubeconfig(e.target.value)} placeholder={'apiVersion: v1\nkind: Config\nclusters: …'} spellCheck={false} />
            </label>
            <p>
              <input ref={file} type="file" hidden onChange={(e) => onFile(e.target.files?.[0])} />
              <button type="button" className="btn" onClick={() => file.current?.click()}>Choose a file…</button>{' '}
              <span className="muted">Tip: <code>kubectl config view --raw --flatten --minify</code> prints a self-contained one.</span>
            </p>
            {contexts.length > 0 && (
              <label>
                Context {contexts.length > 1 && <span className="muted">({contexts.length} found)</span>}
                <select value={context} onChange={(e) => setContext(e.target.value)}>
                  {contexts.map((c) => <option key={c.name} value={c.name}>{c.name} — {c.server}</option>)}
                </select>
              </label>
            )}
          </>
        ) : (
          <>
            <label>API server address<input value={server} onChange={(e) => setServer(e.target.value)} placeholder="https://203.0.113.10:6443" required /></label>
            <label>Bearer token <span className="muted">e.g. a service-account token</span><input type="password" autoComplete="off" value={token} onChange={(e) => setToken(e.target.value)} required /></label>
            <label>CA certificate <span className="muted">PEM, leave empty if the server uses a public CA</span>
              <textarea rows={4} className="mono" value={ca} onChange={(e) => setCa(e.target.value)} placeholder="-----BEGIN CERTIFICATE-----" spellCheck={false} />
            </label>
          </>
        )}

        <label className="checkbox">
          <input type="checkbox" checked={insecure} onChange={(e) => setInsecure(e.target.checked)} />
          Skip TLS verification (insecure — only for clusters you cannot verify)
        </label>
        {!existing && <label>Description<input value={description} onChange={(e) => setDescription(e.target.value)} /></label>}
        <p className="hint">
          Users reach this cluster by impersonation, so the identity above needs the <code>impersonate</code> permission there. Then map your roles under <strong>Who can act</strong>.
        </p>
        {error && <p className="error" role="alert">{error}</p>}
        <div className="drawer-actions">
          <button type="button" className="btn" disabled={!ready || !!busy} onClick={() => void run(true)}>{busy === 'test' ? 'Testing…' : 'Test connection'}</button>
          <button type="submit" className="btn btn--primary" disabled={!ready || !!busy || (!existing && !name.trim())}>{busy === 'save' ? 'Saving…' : existing ? 'Update credentials' : 'Add cluster'}</button>
        </div>
      </form>
    </Drawer>
  )
}
