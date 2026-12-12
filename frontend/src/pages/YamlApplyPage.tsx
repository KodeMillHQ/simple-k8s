import { useEffect, useMemo, useRef, useState } from 'react'
import '../lib/monacoSetup'
import Editor, { type OnMount } from '@monaco-editor/react'
import { api } from '../api'
import { useAuth } from '../auth'
import Drawer from '../components/Drawer'
import PageHeader from '../components/PageHeader'
import { useShell } from '../context/ShellContext'
import { useClusters } from '../hooks/useCluster'
import { outlineManifest } from '../lib/manifest'
import OpenFromCluster from '../components/OpenFromCluster'
import { registerYamlCompletion } from '../lib/yamlComplete'

const examples = [
  {
    id: 'configmap',
    label: 'ConfigMap',
    yaml: `apiVersion: v1
kind: ConfigMap
metadata:
  name: k8s-editor-demo
data:
  hello: world
`,
  },
  {
    id: 'deployment',
    label: 'Deployment + Service',
    yaml: `apiVersion: apps/v1
kind: Deployment
metadata:
  name: k8s-editor-demo
spec:
  replicas: 1
  selector:
    matchLabels:
      app: k8s-editor-demo
  template:
    metadata:
      labels:
        app: k8s-editor-demo
    spec:
      containers:
        - name: app
          image: nginx:1.27
          ports:
            - containerPort: 80
---
apiVersion: v1
kind: Service
metadata:
  name: k8s-editor-demo
spec:
  selector:
    app: k8s-editor-demo
  ports:
    - port: 80
      targetPort: 80
`,
  },
  {
    id: 'ingress',
    label: 'Ingress',
    yaml: `apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: k8s-editor-demo
spec:
  rules:
    - host: demo.local
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service:
                name: k8s-editor-demo
                port:
                  number: 80
`,
  },
]

type PreviewDoc = {
  index: number
  api_version: string
  kind: string
  name: string
  namespace: string
  operation: string
  diff: string
  dry_run_ok: boolean
  error?: string
  policy?: { allowed: boolean; require_confirm: boolean; reason?: string }
}

type RecentManifest = { label: string; yaml: string; savedAt: number }

const recentKey = 'k8s-editor-manifests'

function loadRecent(): RecentManifest[] {
  try {
    const parsed = JSON.parse(localStorage.getItem(recentKey) || '[]') as RecentManifest[]
    return Array.isArray(parsed) ? parsed.slice(0, 6) : []
  } catch {
    return []
  }
}

function saveRecent(yaml: string, label: string) {
  const next = [{ label, yaml, savedAt: Date.now() }, ...loadRecent().filter((item) => item.yaml !== yaml)].slice(0, 6)
  localStorage.setItem(recentKey, JSON.stringify(next))
  return next
}

function explain(err: unknown) {
  const raw = err instanceof Error ? err.message : 'Request failed'
  try {
    const parsed = JSON.parse(raw) as { error?: string }
    if (parsed.error) return parsed.error
  } catch {
    /* plain text */
  }
  return raw
}

function DiffBlock({ diff }: { diff: string }) {
  const lines = (diff || '(no diff)').split('\n')
  return (
    <pre className="diff" aria-label="Diff">
      {lines.map((line, i) => (
        <div key={i} className={line.startsWith('+') && !line.startsWith('+++') ? 'diff-add' : line.startsWith('-') ? 'diff-del' : undefined}>
          {line || ' '}
        </div>
      ))}
    </pre>
  )
}

export default function YamlApplyPage() {
  const { can } = useAuth()
  const { selectedId } = useClusters()
  const { resolvedTheme } = useShell()
  const editorRef = useRef<Parameters<OnMount>[0] | null>(null)
  const [yaml, setYaml] = useState(examples[0].yaml)
  const [selected, setSelected] = useState<Set<number>>(new Set([0]))
  const [defaultNamespace, setDefaultNamespace] = useState('default')
  const [namespaces, setNamespaces] = useState<string[]>([])
  const [scopeNamespaces, setScopeNamespaces] = useState<string[] | null>(null)
  const [preview, setPreview] = useState<PreviewDoc[] | null>(null)
  const [previewFor, setPreviewFor] = useState('')
  const [confirmToken, setConfirmToken] = useState('')
  const [typed, setTyped] = useState('')
  const [message, setMessage] = useState('')
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)
  const [openFrom, setOpenFrom] = useState(false)
  const [recent, setRecent] = useState<RecentManifest[]>(() => loadRecent())

  const outline = useMemo(() => outlineManifest(yaml), [yaml])
  useEffect(() => {
    setSelected(new Set(outline.map((doc) => doc.index)))
  }, [outline.length])
  const indexes = useMemo(() => [...selected].filter((i) => outline.some((doc) => doc.index === i)).sort((a, b) => a - b), [selected, outline])
  const fingerprint = JSON.stringify({ yaml, indexes, defaultNamespace })
  const fresh = Boolean(preview && previewFor === fingerprint)
  const namespaceOptions = scopeNamespaces && scopeNamespaces.length > 0 ? scopeNamespaces : namespaces
  const blocked = (preview ?? []).filter((doc) => !doc.dry_run_ok || doc.policy?.allowed === false)
  const needsConfirm = (preview ?? []).some((doc) => doc.policy?.require_confirm)

  useEffect(() => {
    setConfirmToken('')
    setTyped('')
  }, [fingerprint])

  useEffect(() => {
    if (!selectedId) return
    api<string[]>(`/api/v1/clusters/${selectedId}/namespaces`)
      .then((names) => setNamespaces(names ?? []))
      .catch(() => setNamespaces([]))
    api<{ allowed_namespaces: string[] }>(`/api/v1/clusters/${selectedId}/scope`)
      .then((scope) => {
        const allowed = scope.allowed_namespaces ?? []
        setScopeNamespaces(allowed)
        if (allowed.length > 0) setDefaultNamespace(allowed[0])
      })
      .catch(() => setScopeNamespaces(null))
  }, [selectedId])

  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
        e.preventDefault()
        void runPreview()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  })

  const onMount: OnMount = (ed, monaco) => {
    editorRef.current = ed
    registerYamlCompletion(monaco)
  }

  if (!can('workloads:write')) {
    return <p>You need workloads:write to apply manifests.</p>
  }

  function replaceYaml(next: string) {
    if (yaml.trim() && yaml !== next) {
      const first = outline[0]
      setRecent(saveRecent(yaml, first ? `${first.kind}/${first.name || 'untitled'}` : 'Manifest'))
    }
    setYaml(next)
    const docs = outlineManifest(next)
    setSelected(new Set(docs.map((doc) => doc.index)))
    setPreview(null)
    setMessage('')
    setError('')
  }

  function jumpTo(docIndex: number) {
    const doc = outline.find((item) => item.index === docIndex)
    const ed = editorRef.current
    if (!doc || !ed) return
    const model = ed.getModel()
    if (!model) return
    const needle = doc.name ? `name: ${doc.name}` : `kind: ${doc.kind}`
    const found = model.findMatches(needle, false, false, true, null, true)
    const match = found[docIndex] ?? found[0]
    if (!match) return
    ed.revealLineInCenter(match.range.startLineNumber)
    ed.setPosition({ lineNumber: match.range.startLineNumber, column: 1 })
    ed.focus()
  }

  async function runPreview() {
    if (!selectedId || indexes.length === 0) return
    setError('')
    setLoading(true)
    const body = { yaml, indexes, default_namespace: defaultNamespace }
    const stamp = JSON.stringify({ yaml, indexes, defaultNamespace })
    try {
      const res = await api<{ documents: PreviewDoc[] }>(`/api/v1/clusters/${selectedId}/apply/preview`, {
        method: 'POST',
        body: JSON.stringify(body),
      })
      setPreview(res.documents ?? [])
      setPreviewFor(stamp)
      setMessage('')
      const first = outline.find((doc) => indexes.includes(doc.index))
      setRecent(saveRecent(yaml, first ? `${first.kind}/${first.name || 'untitled'}` : 'Manifest'))
    } catch (e) {
      setError(explain(e))
    } finally {
      setLoading(false)
    }
  }

  async function runApply() {
    if (!selectedId || !fresh) return
    setError('')
    setLoading(true)
    try {
      const res = await api<{
        require_confirm?: boolean
        confirmation_token?: string
        confirmation_msg?: string
        documents?: PreviewDoc[]
      }>(`/api/v1/clusters/${selectedId}/apply`, {
        method: 'POST',
        body: JSON.stringify({ yaml, indexes, default_namespace: defaultNamespace, confirmation_token: confirmToken || undefined }),
      })
      if (res.require_confirm && res.confirmation_token) {
        setConfirmToken(res.confirmation_token)
        setMessage(res.confirmation_msg || 'Type APPLY to confirm.')
        return
      }
      const docs = res.documents ?? []
      const failed = docs.filter((doc) => doc.error)
      setPreview(docs.length ? docs : preview)
      setPreviewFor(fingerprint)
      setConfirmToken('')
      setTyped('')
      setMessage(failed.length ? `${docs.length - failed.length} applied, ${failed.length} failed.` : `Applied ${docs.length} document${docs.length === 1 ? '' : 's'}.`)
    } catch (e) {
      setError(explain(e))
    } finally {
      setLoading(false)
    }
  }

  const creates = (preview ?? []).filter((doc) => doc.operation === 'create').length
  const updates = (preview ?? []).filter((doc) => doc.operation === 'update').length

  return (
    <>
      <PageHeader
        title="Apply"
        subtitle="Preview is a server dry-run. Apply sends only the checked documents, and only after that preview is current."
      />
      {scopeNamespaces && scopeNamespaces.length > 0 && (
        <p className="alert alert--info">This role can change only: {scopeNamespaces.join(', ')}.</p>
      )}

      <div className="page-actions apply-toolbar">
        <label className="compact-field">
          Default namespace
          <select aria-label="Default namespace" value={defaultNamespace} onChange={(e) => setDefaultNamespace(e.target.value)}>
            <option value="">As written in the file</option>
            {namespaceOptions.map((ns) => (
              <option key={ns} value={ns}>
                {ns}
              </option>
            ))}
          </select>
        </label>
        <button type="button" className="btn" onClick={() => setOpenFrom(true)} disabled={!selectedId}>
          Open from cluster
        </button>
        <label className="compact-field">
          Example
          <select
            aria-label="Insert example"
            defaultValue=""
            onChange={(e) => {
              const example = examples.find((item) => item.id === e.target.value)
              e.currentTarget.value = ''
              if (example) replaceYaml(example.yaml)
            }}
          >
            <option value="">Insert example</option>
            {examples.map((example) => (
              <option key={example.id} value={example.id}>
                {example.label}
              </option>
            ))}
          </select>
        </label>
        <button type="button" className="btn btn--ghost" onClick={() => navigator.clipboard.writeText(yaml)}>
          Copy YAML
        </button>
        {recent.length > 0 && (
          <label className="compact-field">
            Recent
            <select
              aria-label="Recent manifests"
              value=""
              onChange={(e) => {
                const item = recent.find((entry) => String(entry.savedAt) === e.target.value)
                e.currentTarget.value = ''
                if (item) replaceYaml(item.yaml)
              }}
            >
              <option value="">Open a recent manifest</option>
              {recent.map((item) => (
                <option key={item.savedAt} value={item.savedAt}>
                  {item.label}
                </option>
              ))}
            </select>
          </label>
        )}
      </div>

      <div className="apply-layout">
        <section className="editor-pane panel yaml-editor-pane apply-editor">
          <div className="apply-docs-bar" aria-label="Documents in this manifest">
            {outline.length === 0 ? (
              <span className="muted">No Kubernetes objects in this file yet.</span>
            ) : (
              <>
                <label className="checkbox">
                  <input
                    type="checkbox"
                    checked={indexes.length === outline.length}
                    ref={(el) => {
                      if (el) el.indeterminate = indexes.length > 0 && indexes.length < outline.length
                    }}
                    onChange={(e) => setSelected(e.target.checked ? new Set(outline.map((doc) => doc.index)) : new Set())}
                  />
                  {indexes.length}/{outline.length}
                </label>
                {outline.map((doc) => (
                  <span key={doc.index} className={`apply-chip${selected.has(doc.index) ? '' : ' apply-chip--off'}`}>
                    <input
                      type="checkbox"
                      aria-label={`Include ${doc.kind} ${doc.name || 'unnamed'}`}
                      checked={selected.has(doc.index)}
                      onChange={(e) => {
                        setSelected((current) => {
                          const next = new Set(current)
                          if (e.target.checked) next.add(doc.index)
                          else next.delete(doc.index)
                          return next
                        })
                      }}
                    />
                    <button type="button" onClick={() => jumpTo(doc.index)}>
                      {doc.kind || 'Object'} <span className="mono">{doc.name || 'unnamed'}</span>
                    </button>
                    <span className="muted">{doc.namespace || 'cluster'}</span>
                  </span>
                ))}
              </>
            )}
          </div>
          <div className="apply-editor-body">
          <Editor
            height="100%"
            defaultLanguage="yaml"
            theme={resolvedTheme === 'light' ? 'light' : 'vs-dark'}
            value={yaml}
            onMount={onMount}
            onChange={(v) => setYaml(v ?? '')}
            options={{
              minimap: { enabled: false },
              fontFamily: 'JetBrains Mono, ui-monospace, monospace',
              fontSize: 13,
              wordWrap: 'on',
              fixedOverflowWidgets: true,
              quickSuggestions: { other: true, comments: false, strings: true },
              suggestOnTriggerCharacters: true,
              wordBasedSuggestions: 'off',
              tabCompletion: 'on',
            }}
          />
          </div>
          <div className="page-actions apply-editor-actions">
            <button type="button" className={fresh ? 'btn' : 'btn btn--primary'} onClick={() => void runPreview()} disabled={loading || !selectedId || indexes.length === 0}>
              {loading ? 'Working…' : 'Preview'}
            </button>
            <button
              type="button"
              className={fresh ? 'btn btn--primary' : 'btn'}
              onClick={() => void runApply()}
              disabled={loading || !selectedId || !fresh || blocked.length > 0}
            >
              {confirmToken ? 'Confirm apply' : 'Apply'}
            </button>
            <span className="muted">Ctrl+Space completes · Ctrl+Enter previews</span>
          </div>
        </section>

        <section className="panel apply-preview" aria-live="polite">
          <h2>Preview</h2>
          {!selectedId && <p className="muted">Choose a cluster in the top bar.</p>}
          {selectedId && !preview && <p className="muted">Nothing is written until you apply a current preview.</p>}
          {preview && !fresh && <p className="banner banner--warning">This preview is out of date. Run preview again before applying.</p>}
          {fresh && (
            <p className="muted">
              {creates} create · {updates} update
              {needsConfirm ? ' · confirmation required' : ''}
              {blocked.length > 0 ? ` · ${blocked.length} blocked` : ''}
            </p>
          )}
          {preview?.map((doc) => (
            <article key={`${doc.index}-${doc.kind}-${doc.name}`} className="preview-card">
              <header className="preview-card-head">
                <span className={operationBadge(doc)}>{doc.operation || 'check'}</span>
                <strong className="mono">
                  {doc.kind}/{doc.name || 'unnamed'}
                </strong>
                <span className="muted">{doc.namespace || 'cluster'}</span>
              </header>
              <p>
                {doc.api_version ? `${doc.api_version} · ` : ''}
                Dry-run: {doc.dry_run_ok ? 'OK' : 'failed'}
                {doc.policy ? ` · Policy: ${doc.policy.allowed ? (doc.policy.require_confirm ? 'needs confirm' : 'allowed') : doc.policy.reason}` : ''}
              </p>
              {doc.error && <p className="error">{doc.error}</p>}
              <DiffBlock diff={doc.diff} />
            </article>
          ))}
          {message && <p className="ok">{message}</p>}
          {error && <p className="error">{error}</p>}
        </section>
      </div>

      {openFrom && selectedId && (
        <OpenFromCluster
          clusterId={selectedId}
          namespaces={namespaceOptions}
          defaultNamespace={defaultNamespace}
          hasContent={yaml.trim().length > 0}
          onClose={() => setOpenFrom(false)}
          onOpen={(text, label, append) => {
            replaceYaml(append && yaml.trim() ? `${yaml.replace(/\s+$/, '')}\n---\n${text}` : text)
            setOpenFrom(false)
            setMessage(`Opened ${label}. Status and cluster bookkeeping were left out.`)
          }}
        />
      )}

      {confirmToken && (
        <Drawer
          title="Confirm apply"
          onClose={() => {
            setConfirmToken('')
            setTyped('')
          }}
        >
          <form
            onSubmit={(e) => {
              e.preventDefault()
              if (typed !== 'APPLY') {
                setError('Type APPLY to confirm')
                return
              }
              void runApply()
            }}
          >
            <p>{message || 'This change needs a confirmation. Type APPLY to send the checked documents.'}</p>
            <label>
              Confirmation
              <input value={typed} onChange={(e) => setTyped(e.target.value)} autoFocus />
            </label>
            {error && <p className="error">{error}</p>}
            <div className="drawer-actions">
              <button type="submit" className="btn btn--primary" disabled={loading}>
                Confirm apply
              </button>
            </div>
          </form>
        </Drawer>
      )}
    </>
  )
}

function operationBadge(doc: PreviewDoc) {
  if (!doc.dry_run_ok || doc.policy?.allowed === false) return 'badge badge--failed'
  if (doc.operation === 'create') return 'badge badge--pending'
  return 'badge badge--running'
}
