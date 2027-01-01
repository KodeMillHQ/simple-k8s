import { useCallback, useEffect, useState } from 'react'
import { api, type Cluster } from '../api'

const STORAGE_KEY = 'selectedClusterId'
// Every useClusters() instance (top bar, pages…) keeps its own copy of the list, so a
// refresh anywhere is announced to all of them.
const CHANGED = 'simple-k8s:clusters-changed'
// The same goes for the chosen cluster: a page must never act on another one than the top bar shows.
const SELECTED = 'simple-k8s:cluster-selected'

export function useClusters() {
  const [clusters, setClusters] = useState<Cluster[]>([])
  const [selectedId, setSelectedId] = useState<string | null>(
    () => localStorage.getItem(STORAGE_KEY),
  )

  const load = useCallback(() => {
    return api<Cluster[]>('/api/v1/clusters')
      .then((data) => setClusters(Array.isArray(data) ? data : []))
      .catch(() => setClusters([]))
  }, [])

  // refresh() reloads this list and tells every other instance to do the same
  const refresh = useCallback(() => {
    window.dispatchEvent(new Event(CHANGED))
    return load()
  }, [load])

  useEffect(() => {
    load()
    window.addEventListener(CHANGED, load)
    return () => window.removeEventListener(CHANGED, load)
  }, [load])

  useEffect(() => {
    const follow = () => setSelectedId(localStorage.getItem(STORAGE_KEY))
    window.addEventListener(SELECTED, follow)
    return () => window.removeEventListener(SELECTED, follow)
  }, [])

  useEffect(() => {
    if (selectedId && clusters.length && !clusters.some((c) => c.id === selectedId)) {
      localStorage.removeItem(STORAGE_KEY)
      setSelectedId(clusters[0]?.id ?? null)
      return
    }
    if (!selectedId && clusters[0]) {
      setSelectedId(clusters[0].id)
      localStorage.setItem(STORAGE_KEY, clusters[0].id)
    }
  }, [clusters, selectedId])

  function select(id: string) {
    localStorage.setItem(STORAGE_KEY, id)
    setSelectedId(id)
    window.dispatchEvent(new Event(SELECTED))
  }

  return { clusters, selectedId, select, setClusters, refresh }
}