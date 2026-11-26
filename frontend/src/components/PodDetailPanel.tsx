import { useEffect, useState, type ReactNode } from 'react'
import { api } from '../api'
import { useAuth } from '../auth'
import Drawer from './Drawer'
import { runMutate } from '../lib/mutate'

type PodDetail = {
  namespace: string
  name: string
  status: string
  ready: string
  restarts: number
  node: string
  pod_ip: string
  owner: string
  age: string
  qos_class: string
  service_account: string
  labels: Record<string, string>
  containers: { name: string; image: string; ready: boolean; restart_count: number; state: string; last_termination?: string }[]
  init_containers: { name: string; image: string; ready: boolean; restart_count: number; state: string; last_termination?: string }[]
  conditions: { type: string; status: string; reason: string; message: string }[]
  events: { type: string; reason: string; message: string; count: number; last_seen: string }[]
}

type Tab = 'overview' | 'containers' | 'logs' | 'events'

function PodSheet({ onClose, children }: { onClose: () => void; children: ReactNode }) {
  return (
    <div className="detail-overlay">
      <button type="button" className="drawer-backdrop" aria-label="Close pod details" onClick={onClose} />
      <aside className="detail-panel detail-panel--sheet" role="dialog" aria-modal="true" aria-label="Pod details">
        {children}
      </aside>
    </div>
  )
}

type PendingConfirm = { token: string; message: string }

type ExecResult = {
  require_confirm?: boolean
  confirmation_token?: string
  message?: string
  stdout?: string
  stderr?: string
  error?: string
}

type ForwardResult = {
  require_confirm?: boolean
  confirmation_token?: string
  message?: string
  session_id?: string
  local_address?: string
  expires_at?: string
  pod_port?: number
}

function explain(err: unknown) {
  const raw = err instanceof Error ? err.message : 'Request failed'
  try {
    const parsed = JSON.parse(raw) as { error?: string }
    if (parsed.error) return parsed.error
  } catch {
    /* response was plain text */
  }
  return raw
}

function commandArgs(input: string) {
  return input.trim().split(/\s+/).filter(Boolean)
}

export default function PodDetailPanel({
  clusterId,
  namespace,
  name,
  onClose,
}: {
  clusterId: string
  namespace: string
  name: string
  onClose: () => void
}) {
  const { can } = useAuth()
  const [pod, setPod] = useState<PodDetail | null>(null)
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState('')
  const [tab, setTab] = useState<Tab>('overview')
  const [confirmName, setConfirmName] = useState('')
  const [deleteOpen, setDeleteOpen] = useState(false)
  const [logContainer, setLogContainer] = useState('')
  const [previousLogs, setPreviousLogs] = useState(false)
  const [logs, setLogs] = useState('')
  const [logError, setLogError] = useState('')
  const [execOpen, setExecOpen] = useState(false)
  const [execCommand, setExecCommand] = useState('')
  const [execContainer, setExecContainer] = useState('')
  const [execPending, setExecPending] = useState<PendingConfirm | null>(null)
  const [execOutput, setExecOutput] = useState('')
  const [execError, setExecError] = useState('')
  const [execBusy, setExecBusy] = useState(false)
  const [forwardOpen, setForwardOpen] = useState(false)
  const [remotePort, setRemotePort] = useState('8080')
  const [ttlSeconds, setTtlSeconds] = useState(600)
  const [forwardPending, setForwardPending] = useState<PendingConfirm | null>(null)
  const [forward, setForward] = useState<ForwardResult | null>(null)
  const [forwardError, setForwardError] = useState('')
  const [forwardBusy, setForwardBusy] = useState(false)

  useEffect(() => {
    setLoading(true)
    setLoadError('')
    setPod(null)
    setTab('overview')
    setConfirmName('')
    api<PodDetail>(
      `/api/v1/clusters/${clusterId}/pods/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}`,
    )
      .then((raw) => {
        setPod({
          ...raw,
          containers: raw.containers ?? [],
          init_containers: raw.init_containers ?? [],
          conditions: raw.conditions ?? [],
          events: raw.events ?? [],
          labels: raw.labels ?? {},
        })
      })
      .catch((e) => setLoadError(e instanceof Error ? e.message : 'Failed to load pod'))
      .finally(() => setLoading(false))
  }, [clusterId, namespace, name])

  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.key !== 'Escape' || deleteOpen || execOpen || forwardOpen) return
      onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose, deleteOpen, execOpen, forwardOpen])

  if (loading) {
    return (
      <PodSheet onClose={onClose}>
        <p className="muted" style={{ padding: '1rem' }}>
          Loading…
        </p>
      </PodSheet>
    )
  }

  if (loadError || !pod) {
    return (
      <PodSheet onClose={onClose}>
        <p className="banner banner--danger" style={{ margin: '1rem' }}>
          {loadError || 'Pod not found'}
        </p>
      </PodSheet>
    )
  }

  const events = pod.events
  const initContainers = pod.init_containers
  const containers = pod.containers
  const lastEvent = events[0]

  return (
    <PodSheet onClose={onClose}>
      <header className="detail-panel-header">
        <div>
          <h2 className="mono">{pod.name}</h2>
          <p className="subtitle" style={{ margin: '0.25rem 0 0', fontSize: '0.78rem' }}>
            {pod.namespace} · {pod.status}
          </p>
        </div>
        <button type="button" className="btn btn--ghost" onClick={onClose}>
          Close
        </button>
      </header>

      <nav className="detail-tabs" aria-label="Detail sections">
        {(['overview', 'containers', 'logs', 'events'] as Tab[]).map((t) => (
          <button
            key={t}
            type="button"
            className={`detail-tab-btn${tab === t ? ' active' : ''}`}
            onClick={() => setTab(t)}
          >
            {t.charAt(0).toUpperCase() + t.slice(1)}
          </button>
        ))}
      </nav>

      <div className="detail-body">
        {tab === 'overview' && (
          <dl className="dl-grid">
            <dt>Ready</dt>
            <dd>{pod.ready}</dd>
            <dt>QoS</dt>
            <dd>{pod.qos_class || '—'}</dd>
            <dt>Node</dt>
            <dd>{pod.node || '—'}</dd>
            <dt>Pod IP</dt>
            <dd>{pod.pod_ip || '—'}</dd>
            <dt>Owner</dt>
            <dd>{pod.owner}</dd>
            <dt>Age</dt>
            <dd>{pod.age}</dd>
            <dt>Restarts</dt>
            <dd>{pod.restarts}</dd>
            {lastEvent && (
              <>
                <dt>Last event</dt>
                <dd>
                  {lastEvent.reason} — {lastEvent.message}
                </dd>
              </>
            )}
          </dl>
        )}
        {tab === 'containers' && (
          <table className="data">
            <thead>
              <tr>
                <th>Name</th>
                <th>Image</th>
                <th>State</th>
                <th>Last exit</th>
              </tr>
            </thead>
            <tbody>
              {[...initContainers, ...containers].map((c) => (
                <tr key={c.name}>
                  <td className="mono">{c.name}</td>
                  <td className="mono">{c.image}</td>
                  <td>{c.state}</td>
                  <td>{c.last_termination || '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        {tab === 'logs' && (
          <div>
            <div className="page-actions" style={{ marginBottom: 8 }}>
              <select
                aria-label="Container"
                value={logContainer || containers[0]?.name || ''}
                onChange={(e) => setLogContainer(e.target.value)}
              >
                {containers.map((c) => (
                  <option key={c.name} value={c.name}>
                    {c.name}
                  </option>
                ))}
              </select>
              <label className="checkbox">
                <input type="checkbox" checked={previousLogs} onChange={(e) => setPreviousLogs(e.target.checked)} />
                Previous
              </label>
              <button
                type="button"
                className="btn btn--primary"
                onClick={() => {
                  const container = logContainer || containers[0]?.name || ''
                  setLogError('')
                  api<{ logs: string }>(
                    `/api/v1/clusters/${clusterId}/pods/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}/logs?container=${encodeURIComponent(container)}&previous=${previousLogs}`,
                  )
                    .then((res) => setLogs(res.logs || 'No log lines.'))
                    .catch((e) => setLogError(e instanceof Error ? e.message : 'Logs failed'))
                }}
              >
                Load logs
              </button>
            </div>
            {logError && <p className="error">{logError}</p>}
            <pre className="diff">{logs || 'Choose a container and load logs. Previous shows the last crashed instance.'}</pre>
          </div>
        )}
        {tab === 'events' &&
          (events.length === 0 ? (
            <p className="muted">No recent events.</p>
          ) : (
            <ul style={{ margin: 0, paddingLeft: '1rem' }}>
              {events.map((e, i) => (
                <li key={i} style={{ marginBottom: '0.5rem' }}>
                  <strong>{e.reason}</strong> ({e.type}) — {e.message}
                </li>
              ))}
            </ul>
          ))}
      </div>

      <footer className="detail-actions">
        <button type="button" className="btn btn--primary" onClick={() => setTab('logs')}>
          View logs
        </button>
        {can('exec:pod') && (
          <button
            type="button"
            className="btn btn--ghost"
            onClick={() => {
              setExecOpen(true)
              setExecPending(null)
              setExecOutput('')
              setExecError('')
            }}
          >
            Run command
          </button>
        )}
        {can('workloads:write') && (
          <button
            type="button"
            className="btn btn--ghost"
            onClick={() => {
              setForwardOpen(true)
              setForwardPending(null)
              setForwardError('')
            }}
          >
            Port-forward
          </button>
        )}
        <button
          type="button"
          className="btn btn--ghost"
          onClick={() => navigator.clipboard.writeText(pod.name)}
        >
          Copy name
        </button>
        <button type="button" className="btn btn--danger" onClick={() => setDeleteOpen(true)}>
          Delete pod
        </button>
      </footer>
      {execOpen && (
        <Drawer
          title="Run a command"
          onClose={() => {
            setExecOpen(false)
            setExecBusy(false)
          }}
        >
          <p>Arguments are sent as-is. This is one shot, with no terminal, and it stops after 20 seconds.</p>
          <form
            onSubmit={(e) => {
              e.preventDefault()
              const command = commandArgs(execCommand)
              if (command.length === 0 || command.length > 8) {
                setExecError('Enter 1 to 8 arguments, separated by spaces.')
                return
              }
              const container = execContainer || containers[0]?.name || ''
              setExecBusy(true)
              setExecError('')
              api<ExecResult>(
                `/api/v1/clusters/${clusterId}/pods/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}/exec`,
                {
                  method: 'POST',
                  body: JSON.stringify({
                    container,
                    command,
                    confirmation_token: execPending?.token,
                  }),
                },
              )
                .then((res) => {
                  if (res.require_confirm && res.confirmation_token) {
                    setExecPending({ token: res.confirmation_token, message: res.message || 'Confirm this command.' })
                    return
                  }
                  setExecPending(null)
                  const output = [res.stdout, res.stderr, res.error].filter(Boolean).join('\n')
                  setExecOutput(output || 'Command finished with no output.')
                })
                .catch((err) => setExecError(explain(err)))
                .finally(() => setExecBusy(false))
            }}
          >
            <label>
              Container
              <select
                aria-label="Exec container"
                value={execContainer || containers[0]?.name || ''}
                onChange={(e) => {
                  setExecContainer(e.target.value)
                  setExecPending(null)
                }}
              >
                {containers.map((c) => (
                  <option key={c.name} value={c.name}>
                    {c.name}
                  </option>
                ))}
              </select>
            </label>
            <label>
              Arguments
              <input
                value={execCommand}
                onChange={(e) => {
                  setExecCommand(e.target.value)
                  setExecPending(null)
                }}
                placeholder="printenv HOME"
                aria-label="Command arguments"
              />
            </label>
            {execPending && <p className="banner">{execPending.message}</p>}
            {execError && <p className="error">{execError}</p>}
            {execOutput && <pre className="diff">{execOutput}</pre>}
            <div className="drawer-actions">
              <button type="submit" className="btn btn--primary" disabled={execBusy || commandArgs(execCommand).length === 0}>
                {execPending ? 'Confirm and run' : 'Check and run'}
              </button>
            </div>
          </form>
        </Drawer>
      )}
      {forwardOpen && (
        <Drawer title="Port-forward" onClose={() => setForwardOpen(false)}>
          <p>Binds on 127.0.0.1 of the machine running the API. Other computers cannot connect to it.</p>
          <form
            onSubmit={(e) => {
              e.preventDefault()
              const port = Number(remotePort)
              if (!Number.isInteger(port) || port < 1 || port > 65535) {
                setForwardError('Enter a pod port between 1 and 65535.')
                return
              }
              setForwardBusy(true)
              setForwardError('')
              api<ForwardResult>(
                `/api/v1/clusters/${clusterId}/pods/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}/portforward`,
                {
                  method: 'POST',
                  body: JSON.stringify({
                    port,
                    ttl_seconds: ttlSeconds,
                    confirmation_token: forwardPending?.token,
                  }),
                },
              )
                .then((res) => {
                  if (res.require_confirm && res.confirmation_token) {
                    setForwardPending({
                      token: res.confirmation_token,
                      message: res.message || 'Confirm this port-forward.',
                    })
                    return
                  }
                  setForwardPending(null)
                  setForward(res)
                })
                .catch((err) => setForwardError(explain(err)))
                .finally(() => setForwardBusy(false))
            }}
          >
            <label>
              Pod port
              <input
                inputMode="numeric"
                value={remotePort}
                onChange={(e) => {
                  setRemotePort(e.target.value)
                  setForwardPending(null)
                }}
                aria-label="Pod port"
              />
            </label>
            <label>
              Keep open
              <select
                aria-label="Port-forward lifetime"
                value={ttlSeconds}
                onChange={(e) => setTtlSeconds(Number(e.target.value))}
              >
                <option value={300}>5 minutes</option>
                <option value={600}>10 minutes</option>
                <option value={900}>15 minutes</option>
              </select>
            </label>
            {forwardPending && <p className="banner">{forwardPending.message}</p>}
            {forwardError && <p className="error">{forwardError}</p>}
            {forward?.local_address && (
              <p>
                Open <span className="mono">{forward.local_address}</span>
                {forward.expires_at ? ` until ${new Date(forward.expires_at).toLocaleTimeString()}` : ''}.
              </p>
            )}
            <div className="drawer-actions">
              <button type="submit" className="btn btn--primary" disabled={forwardBusy}>
                {forwardPending ? 'Confirm and open' : 'Check and open'}
              </button>
              {forward?.session_id && (
                <button
                  type="button"
                  className="btn btn--danger"
                  onClick={() => {
                    setForwardBusy(true)
                    api(`/api/v1/clusters/${clusterId}/portforward/${forward.session_id}`, { method: 'DELETE' })
                      .then(() => setForward(null))
                      .catch((err) => setForwardError(explain(err)))
                      .finally(() => setForwardBusy(false))
                  }}
                >
                  Stop
                </button>
              )}
            </div>
          </form>
        </Drawer>
      )}
      {deleteOpen && (
        <Drawer title="Delete pod" onClose={() => setDeleteOpen(false)}>
          <p>Type the pod name to confirm. Deletion still needs a policy check before it can run.</p>
          <form
            onSubmit={(e) => {
              e.preventDefault()
              runMutate(clusterId, { verb: 'delete', resource: 'pods', namespace, kind: 'Pod', name: pod.name })
                .then(() => onClose())
                .catch((err) => setLogError(err instanceof Error ? err.message : 'Delete failed'))
            }}
          >
            <label>
              Pod name
              <input
                value={confirmName}
                onChange={(e) => setConfirmName(e.target.value)}
                placeholder={pod.name}
                aria-label="Confirm pod name"
              />
            </label>
            {logError && <p className="error">{logError}</p>}
            <div className="drawer-actions">
              <button type="submit" className="btn btn--danger" disabled={confirmName !== pod.name}>
                Delete
              </button>
            </div>
          </form>
        </Drawer>
      )}
    </PodSheet>
  )
}