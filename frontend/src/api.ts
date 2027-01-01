const API_BASE = import.meta.env.VITE_API_URL ?? ''

export type User = {
  id: string
  email: string
  display_name: string
  roles: string[]
  permissions: string[]
  app_permissions?: Record<string, string[]>
}

function authHeaders(): HeadersInit {
  const token = localStorage.getItem('token')
  return token
    ? { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' }
    : { 'Content-Type': 'application/json' }
}

export async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`${API_BASE}${path}`, {
    ...init,
    headers: { ...authHeaders(), ...init?.headers },
  })
  if (!res.ok) {
    const text = await res.text()
    throw new Error(text || res.statusText)
  }
  if (res.status === 204) {
    return undefined as T
  }
  const text = await res.text()
  if (!text) return undefined as T
  return JSON.parse(text) as T
}

export type Cluster = {
  id: string
  slug: string
  name: string
  context_name: string
  description: string
  source: 'kubeconfig' | 'stored'
  server?: string
}

export type ClusterHealth = {
  // counts are left out when the person may not read them
  node_count?: number
  ready_nodes?: number
  version: string
  namespace_count?: number
}

export type Workload = {
  namespace: string
  kind: string
  name: string
  ready: string
  status: string
  age: string
}

/**
 * Reads a streaming response line by line. EventSource cannot send the
 * Authorization header, so streams use fetch + ReadableStream instead (and
 * the token never ends up in a URL).
 */
export async function streamLines(
  path: string,
  onLine: (line: string) => void,
  signal: AbortSignal,
): Promise<void> {
  const res = await fetch(`${API_BASE}${path}`, { headers: authHeaders(), signal })
  if (!res.ok || !res.body) {
    const text = await res.text()
    let msg = text
    try {
      msg = JSON.parse(text).error ?? text
    } catch {
      /* plain text */
    }
    throw new Error(msg || res.statusText)
  }
  const reader = res.body.getReader()
  const dec = new TextDecoder()
  let buf = ''
  for (;;) {
    const { value, done } = await reader.read()
    if (done) break
    buf += dec.decode(value, { stream: true })
    let i: number
    while ((i = buf.indexOf('\n')) >= 0) {
      onLine(buf.slice(0, i))
      buf = buf.slice(i + 1)
    }
  }
  if (buf) onLine(buf)
}

/** Extracts the message from an API error thrown by api(). */
export function errMsg(e: unknown): string {
  const raw = e instanceof Error ? e.message : String(e)
  try {
    const j = JSON.parse(raw)
    if (j && typeof j.error === 'string') return j.error
  } catch {
    /* not JSON */
  }
  return raw
}
