import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api, errMsg } from '../api'
import { ago } from '../lib/gitops'
import Combobox, { type ComboOption } from './Combobox'
import Drawer from './Drawer'

type ApiResource = {
  resource: string
  kind: string
  group: string
  version: string
  api_version: string
  namespaced: boolean
  short_names: string[]
}
type Item = { name: string; namespace: string; created: string }
type KindKey = 'service' | 'deployment' | 'ingress' | 'custom'

const presets: Record<Exclude<KindKey, 'custom'>, ApiResource & { label: string }> = {
  service: { label: 'Service', resource: 'services', kind: 'Service', group: '', version: 'v1', api_version: 'v1', namespaced: true, short_names: ['svc'] },
  deployment: { label: 'Deployment', resource: 'deployments', kind: 'Deployment', group: 'apps', version: 'v1', api_version: 'apps/v1', namespaced: true, short_names: ['deploy'] },
  ingress: { label: 'Ingress', resource: 'ingresses', kind: 'Ingress', group: 'networking.k8s.io', version: 'v1', api_version: 'networking.k8s.io/v1', namespaced: true, short_names: ['ing'] },
}

// What the picker remembers per cluster, so nothing has to be typed twice.
type Memory = {
  namespace: string
  recentNamespaces: string[]
  kind: KindKey
  custom?: ApiResource
  recentTypes: ApiResource[]
  pinned: string[]
}
const emptyMemory: Memory = { namespace: '', recentNamespaces: [], kind: 'deployment', recentTypes: [], pinned: [] }
const memKey = (cluster: string) => `k8s-editor-open-from:${cluster}`
const typeKey = (t: ApiResource) => `${t.group}/${t.resource}`

function loadMemory(cluster: string): Memory {
  try {
    return { ...emptyMemory, ...(JSON.parse(localStorage.getItem(memKey(cluster)) || '{}') as Partial<Memory>) }
  } catch {
    return emptyMemory
  }
}

type Props = {
  clusterId: string
  namespaces: string[]
  defaultNamespace: string
  hasContent: boolean
  onClose: () => void
  onOpen: (yaml: string, label: string, append: boolean) => void
}

export default function OpenFromCluster({ clusterId, namespaces, defaultNamespace, hasContent, onClose, onOpen }: Props) {
  const [mem, setMem] = useState<Memory>(() => loadMemory(clusterId))
  const [types, setTypes] = useState<ApiResource[] | null>(null)
  const [typesError, setTypesError] = useState('')
  const [items, setItems] = useState<Item[] | null>(null)
  const [itemsError, setItemsError] = useState('')
  const [filter, setFilter] = useState('')
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [append, setAppend] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const reqId = useRef(0)

  // Persist synchronously: the drawer unmounts right after opening objects, and a
  // save hidden inside a state updater would be dropped with it.
  const memRef = useRef(mem)
  const update = useCallback(
    (patch: Partial<Memory>) => {
      const next = { ...memRef.current, ...patch }
      memRef.current = next
      setMem(next)
      try {
        localStorage.setItem(memKey(clusterId), JSON.stringify(next))
      } catch {
        /* private mode: still works, just not remembered */
      }
    },
    [clusterId],
  )

  // a remembered namespace that no longer exists falls back to the default
  const namespace = namespaces.includes(mem.namespace) ? mem.namespace : namespaces.includes(defaultNamespace) ? defaultNamespace : (namespaces[0] ?? '')

  const target: ApiResource | null = mem.kind === 'custom' ? (mem.custom ?? null) : presets[mem.kind]

  // discovery for the Custom picker, loaded on demand and kept while the drawer is open
  useEffect(() => {
    if (mem.kind !== 'custom' || types) return
    setTypesError('')
    api<ApiResource[]>(`/api/v1/clusters/${clusterId}/api-resources`)
      .then((t) => setTypes(Array.isArray(t) ? t : []))
      .catch((e) => setTypesError(errMsg(e)))
  }, [mem.kind, types, clusterId])

  // the list of objects to choose from
  useEffect(() => {
    setItems(null)
    setItemsError('')
    setPicked(new Set())
    setFilter('')
    if (!target || (target.namespaced && !namespace)) return
    const id = ++reqId.current
    const qs = new URLSearchParams({ api_version: target.api_version, resource: target.resource })
    if (target.namespaced) qs.set('namespace', namespace)
    api<Item[]>(`/api/v1/clusters/${clusterId}/resources?${qs}`)
      .then((d) => id === reqId.current && setItems(Array.isArray(d) ? d : []))
      .catch((e) => id === reqId.current && setItemsError(errMsg(e)))
  }, [clusterId, target?.api_version, target?.resource, target?.namespaced, namespace]) // eslint-disable-line react-hooks/exhaustive-deps

  const nsOptions: ComboOption[] = useMemo(() => {
    const recent = mem.recentNamespaces.filter((n) => namespaces.includes(n))
    return [
      ...recent.map((n) => ({ value: n, label: n, group: 'Recent' })),
      ...namespaces.filter((n) => !recent.includes(n)).map((n) => ({ value: n, label: n, group: recent.length ? 'All namespaces' : undefined })),
    ]
  }, [namespaces, mem.recentNamespaces])

  const typeOptions: ComboOption[] = useMemo(() => {
    if (!types) return []
    const pinned = new Set(mem.pinned)
    const recent = new Set(mem.recentTypes.map(typeKey))
    const opt = (t: ApiResource, group: string): ComboOption => ({
      value: typeKey(t),
      label: t.kind,
      hint: [t.resource, t.short_names.length ? t.short_names.join(', ') : '', t.group].filter(Boolean).join(' · '),
      keywords: [t.resource, ...t.short_names, t.group, t.namespaced ? '' : 'cluster-scoped'].join(' '),
      group,
    })
    const by = new Map(types.map((t) => [typeKey(t), t]))
    return [
      ...[...pinned].filter((k) => by.has(k)).map((k) => opt(by.get(k)!, 'Pinned')),
      ...mem.recentTypes.filter((t) => by.has(typeKey(t)) && !pinned.has(typeKey(t))).map((t) => opt(by.get(typeKey(t))!, 'Recent')),
      ...types.filter((t) => !pinned.has(typeKey(t)) && !recent.has(typeKey(t))).map((t) => opt(t, 'All resource types')),
    ]
  }, [types, mem.pinned, mem.recentTypes])

  const shown = useMemo(() => (items ?? []).filter((i) => !filter || i.name.toLowerCase().includes(filter.trim().toLowerCase())), [items, filter])
  const allShownPicked = shown.length > 0 && shown.every((i) => picked.has(i.name))

  function toggle(name: string) {
    setPicked((p) => {
      const n = new Set(p)
      if (n.has(name)) n.delete(name)
      else n.add(name)
      return n
    })
  }

  function chooseCustom(key: string) {
    const t = (types ?? mem.recentTypes).find((x) => typeKey(x) === key) ?? mem.recentTypes.find((x) => typeKey(x) === key)
    if (t) update({ kind: 'custom', custom: t })
  }

  async function open(names: string[]) {
    if (!target || names.length === 0) return
    setBusy(true)
    setError('')
    try {
      const docs: string[] = []
      for (const name of names) {
        const qs = new URLSearchParams({ api_version: target.api_version, kind: target.kind, name })
        if (target.namespaced) qs.set('namespace', namespace)
        const res = await api<{ yaml: string }>(`/api/v1/clusters/${clusterId}/manifest?${qs}`)
        docs.push(res.yaml.endsWith('\n') ? res.yaml : `${res.yaml}\n`)
      }
      // remember what worked so it is one click next time
      const recentTypes = [target, ...mem.recentTypes.filter((t) => typeKey(t) !== typeKey(target))].slice(0, 8)
      update({
        namespace: target.namespaced ? namespace : mem.namespace,
        recentNamespaces: target.namespaced ? [namespace, ...mem.recentNamespaces.filter((n) => n !== namespace)].slice(0, 5) : mem.recentNamespaces,
        recentTypes: mem.kind === 'custom' ? recentTypes : mem.recentTypes,
      })
      onOpen(docs.join('---\n'), names.length === 1 ? `${target.kind}/${names[0]}` : `${names.length} ${target.kind} objects`, append)
    } catch (e) {
      setError(errMsg(e))
    } finally {
      setBusy(false)
    }
  }

  const pinnedNow = mem.kind === 'custom' && mem.custom ? mem.pinned.includes(typeKey(mem.custom)) : false
  const chips = [
    ...mem.pinned.map((k) => ({ k, pinned: true, t: (types ?? []).find((t) => typeKey(t) === k) ?? mem.recentTypes.find((t) => typeKey(t) === k) })),
    ...mem.recentTypes.filter((t) => !mem.pinned.includes(typeKey(t))).map((t) => ({ k: typeKey(t), pinned: false, t })),
  ].filter((c): c is { k: string; pinned: boolean; t: ApiResource } => !!c.t)

  return (
    <Drawer title="Open from cluster" onClose={onClose}>
      <p className="hint">Pick a namespace and a resource type, then choose the objects to load into the editor. Secret values never leave the cluster.</p>

      <div className="open-from">
        <Combobox label="Namespace" value={namespace} options={nsOptions} onChange={(v) => update({ namespace: v })} placeholder="Search namespaces…" emptyText="No namespace matches" />

        <fieldset className="open-kinds">
          <legend>Resource type</legend>
          <div className="segmented" role="group" aria-label="Resource type">
            {(['service', 'deployment', 'ingress'] as const).map((k) => (
              <button key={k} type="button" aria-pressed={mem.kind === k} onClick={() => update({ kind: k })}>{presets[k].label}</button>
            ))}
            <button type="button" aria-pressed={mem.kind === 'custom'} onClick={() => update({ kind: 'custom' })}>Custom</button>
          </div>
        </fieldset>

        {mem.kind === 'custom' && (
          <div className="open-custom">
            {typesError && <p className="error" role="alert">{typesError}</p>}
            {!types && !typesError && <p className="muted">Loading the cluster's resource types…</p>}
            {types && (
              <div className="open-custom-row">
                <Combobox
                  label="Custom resource type"
                  value={mem.custom ? typeKey(mem.custom) : ''}
                  options={typeOptions}
                  onChange={chooseCustom}
                  placeholder="Type a kind, plural or short name — hpa, ingressroute, certificates…"
                  emptyText="No such resource type on this cluster"
                />
                <button
                  type="button"
                  className="btn"
                  disabled={!mem.custom}
                  aria-pressed={pinnedNow}
                  title="Pinned types always appear at the top"
                  onClick={() => mem.custom && update({ pinned: pinnedNow ? mem.pinned.filter((k) => k !== typeKey(mem.custom!)) : [...mem.pinned, typeKey(mem.custom!)] })}
                >
                  {pinnedNow ? '★ Pinned' : '☆ Pin'}
                </button>
              </div>
            )}
            {chips.length > 0 && (
              <div className="open-chips" aria-label="Recent and pinned types">
                {chips.map((c) => (
                  <span key={c.k} className={`open-chip${mem.custom && typeKey(mem.custom) === c.k && mem.kind === 'custom' ? ' is-on' : ''}`}>
                    <button type="button" onClick={() => update({ kind: 'custom', custom: c.t })}>{c.pinned ? '★ ' : ''}{c.t.kind}</button>
                    {!c.pinned && (
                      <button type="button" aria-label={`Forget ${c.t.kind}`} onClick={() => update({ recentTypes: mem.recentTypes.filter((t) => typeKey(t) !== c.k) })}>×</button>
                    )}
                  </span>
                ))}
              </div>
            )}
            {mem.custom && !mem.custom.namespaced && <p className="hint">{mem.custom.kind} is cluster-scoped, so the namespace does not apply.</p>}
          </div>
        )}

        <div className="open-list" aria-live="polite">
          {!target && <p className="muted">Choose a resource type to see its objects.</p>}
          {target && target.namespaced && !namespace && <p className="muted">Choose a namespace first.</p>}
          {itemsError && <p className="error" role="alert">{itemsError}</p>}
          {target && (!target.namespaced || namespace) && !items && !itemsError && (
            <div className="loading-center" style={{ minHeight: 120 }} role="status"><span className="spinner" aria-hidden /><span>Loading {target.kind} objects…</span></div>
          )}
          {items && (
            <>
              <div className="open-list-bar">
                <input
                  type="search"
                  value={filter}
                  onChange={(e) => setFilter(e.target.value)}
                  placeholder={`Filter ${items.length} ${target?.kind ?? ''} object${items.length === 1 ? '' : 's'}…`}
                  aria-label="Filter objects"
                  onKeyDown={(e) => {
                    if (e.key !== 'Enter') return
                    e.preventDefault()
                    if (picked.size) void open([...picked])
                    else if (shown.length === 1) void open([shown[0].name])
                  }}
                />
                {shown.length > 1 && (
                  <button type="button" className="btn btn--ghost" onClick={() => setPicked(allShownPicked ? new Set() : new Set(shown.map((i) => i.name)))}>
                    {allShownPicked ? 'Clear' : 'Select all'}
                  </button>
                )}
              </div>
              {items.length === 0 ? (
                <p className="muted">No {target?.kind} objects{target?.namespaced ? ` in ${namespace}` : ''}.</p>
              ) : shown.length === 0 ? (
                <p className="muted">Nothing matches “{filter}”.</p>
              ) : (
                <ul className="open-items" role="listbox" aria-multiselectable="true" aria-label={`${target?.kind} objects`}>
                  {shown.map((i) => (
                    <li key={`${i.namespace}/${i.name}`}>
                      <label className={picked.has(i.name) ? 'is-picked' : ''}>
                        <input type="checkbox" checked={picked.has(i.name)} onChange={() => toggle(i.name)} onDoubleClick={() => void open([i.name])} />
                        <span className="mono">{i.name}</span>
                        <span className="muted">{ago(i.created)}</span>
                      </label>
                    </li>
                  ))}
                </ul>
              )}
            </>
          )}
        </div>

        {error && <p className="error" role="alert">{error}</p>}
        {hasContent && (
          <label className="checkbox"><input type="checkbox" checked={append} onChange={(e) => setAppend(e.target.checked)} /> Add to what is already in the editor instead of replacing it</label>
        )}
        <div className="drawer-actions">
          <button type="button" className="btn btn--primary" disabled={busy || picked.size === 0} onClick={() => void open([...picked])}>
            {busy ? 'Opening…' : picked.size ? `Open ${picked.size} in editor` : 'Select objects to open'}
          </button>
        </div>
      </div>
    </Drawer>
  )
}
