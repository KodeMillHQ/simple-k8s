import { useEffect, useId, useMemo, useRef, useState } from 'react'

export type ComboOption = {
  value: string
  label: string
  hint?: string // secondary text shown right-aligned (group, short names…)
  keywords?: string // extra searchable text (short names, plural…)
  group?: string // section header, e.g. "Recent"
}

/** Ranks how well an option matches the typed text; 0 = no match. */
export function matchScore(o: ComboOption, query: string): number {
  const q = query.trim().toLowerCase()
  if (!q) return 1
  const label = o.label.toLowerCase()
  const words = `${o.label} ${o.keywords ?? ''} ${o.hint ?? ''}`.toLowerCase().split(/[\s,/]+/).filter(Boolean)
  let score = 0
  for (const token of q.split(/\s+/)) {
    if (label === token || words.includes(token)) score += 100 // exact name / short name (e.g. "hpa")
    else if (label.startsWith(token)) score += 60
    else if (words.some((w) => w.startsWith(token))) score += 40
    else if (label.includes(token)) score += 20
    else if (`${o.keywords ?? ''} ${o.hint ?? ''}`.toLowerCase().includes(token)) score += 10
    else return 0 // every token must match something
  }
  return score
}

type Props = {
  label: string
  value: string
  options: ComboOption[]
  onChange: (value: string) => void
  placeholder?: string
  disabled?: boolean
  emptyText?: string
  maxResults?: number
}

/** Searchable dropdown (ARIA combobox): type to filter, arrows + Enter to pick, Esc to close. */
export default function Combobox({ label, value, options, onChange, placeholder, disabled, emptyText = 'No matches', maxResults = 60 }: Props) {
  const id = useId()
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [active, setActive] = useState(0)
  const box = useRef<HTMLDivElement>(null)
  const list = useRef<HTMLUListElement>(null)
  const selected = options.find((o) => o.value === value)

  const results = useMemo(() => {
    const scored = options.map((o, i) => ({ o, i, s: matchScore(o, query) })).filter((x) => x.s > 0)
    // with no query keep the given order (recents first); with a query best match first
    if (query.trim()) scored.sort((a, b) => b.s - a.s || a.i - b.i)
    return scored.slice(0, maxResults).map((x) => x.o)
  }, [options, query, maxResults])

  useEffect(() => setActive(0), [query, open])
  useEffect(() => {
    list.current?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' })
  }, [active, open])
  useEffect(() => {
    if (!open) return
    const away = (e: MouseEvent) => {
      if (!box.current?.contains(e.target as Node)) {
        setOpen(false)
        setQuery('')
      }
    }
    document.addEventListener('mousedown', away)
    return () => document.removeEventListener('mousedown', away)
  }, [open])

  function pick(o: ComboOption) {
    onChange(o.value)
    setOpen(false)
    setQuery('')
  }

  function onKey(e: React.KeyboardEvent) {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setOpen(true)
      setActive((a) => Math.min(a + 1, results.length - 1))
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setActive((a) => Math.max(a - 1, 0))
    } else if (e.key === 'Enter' && open) {
      e.preventDefault()
      if (results[active]) pick(results[active])
    } else if (e.key === 'Escape' && open) {
      e.stopPropagation() // do not close an enclosing drawer
      setOpen(false)
      setQuery('')
    }
  }

  return (
    <div className="combo" ref={box}>
      <label htmlFor={id}>{label}</label>
      <input
        id={id}
        role="combobox"
        aria-expanded={open}
        aria-controls={`${id}-list`}
        aria-autocomplete="list"
        aria-activedescendant={open && results[active] ? `${id}-o${active}` : undefined}
        autoComplete="off"
        spellCheck={false}
        disabled={disabled}
        placeholder={open ? (selected?.label ?? placeholder) : placeholder}
        value={open ? query : (selected?.label ?? value)}
        onFocus={() => setOpen(true)}
        onClick={() => setOpen(true)}
        onChange={(e) => {
          setQuery(e.target.value)
          setOpen(true)
        }}
        onKeyDown={onKey}
      />
      {open && (
        <ul className="combo-list" role="listbox" id={`${id}-list`} ref={list}>
          {results.length === 0 && <li className="combo-empty">{emptyText}</li>}
          {results.map((o, i) => (
            <li key={`${o.group}-${o.value}`} role="presentation">
              {o.group && (i === 0 || results[i - 1].group !== o.group) && <div className="combo-group">{o.group}</div>}
              <div
                id={`${id}-o${i}`}
                role="option"
                aria-selected={i === active}
                className={`combo-option${o.value === value ? ' is-current' : ''}`}
                onMouseEnter={() => setActive(i)}
                onMouseDown={(e) => {
                  e.preventDefault() // keep focus in the input
                  pick(o)
                }}
              >
                <span>{o.label}</span>
                {o.hint && <span className="combo-hint">{o.hint}</span>}
              </div>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
