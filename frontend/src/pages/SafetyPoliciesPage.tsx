import { useConfirm } from '../components/Confirm'
import '../lib/monacoSetup'
import Editor from '@monaco-editor/react'
import { FormEvent, useEffect, useState } from 'react'
import Drawer from '../components/Drawer'
import { useShell } from '../context/ShellContext'
import { api } from '../api'

type DashboardRole = { id: string; name: string; description: string }

type SafetyRule = {
  effect: string
  verbs: string[]
  resources: string[]
  scope: string
}

type SafetyPolicy = {
  id: string
  name: string
  description: string
  rules: SafetyRule[]
  applies_to_roles: string[]
  applies_to_role_names: string[]
  is_active: boolean
  advice: Record<string, string>
}

type AdviceRule = { code: string; title: string; description: string }

const defaultRules = `[
  {
    "effect": "require_confirm",
    "verbs": ["delete"],
    "resources": ["deployments"],
    "scope": "any"
  }
]`

export default function SafetyPoliciesPage() {
  const confirmDialog = useConfirm()
  const [policies, setPolicies] = useState<SafetyPolicy[]>([])
  const [roles, setRoles] = useState<DashboardRole[]>([])
  const [selectedId, setSelectedId] = useState<string | 'new' | null>(null)
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [rulesJSON, setRulesJSON] = useState(defaultRules)
  const [roleIds, setRoleIds] = useState<string[]>([])
  const [isActive, setIsActive] = useState(true)
  const [adviceRules, setAdviceRules] = useState<AdviceRule[]>([])
  const [advice, setAdvice] = useState<Record<string, string>>({})
  const { resolvedTheme } = useShell()
  const [error, setError] = useState('')
  const [message, setMessage] = useState('')

  function load() {
    api<SafetyPolicy[]>('/api/v1/admin/safety-policies').then(setPolicies).catch(() => [])
  }

  useEffect(() => {
    load()
    api<DashboardRole[]>('/api/v1/admin/dashboard-roles').then(setRoles).catch(() => [])
    api<AdviceRule[]>('/api/v1/admin/advice-rules').then(setAdviceRules).catch(() => [])
  }, [])

  function selectPolicy(p: SafetyPolicy) {
    setSelectedId(p.id)
    setName(p.name)
    setDescription(p.description)
    setRulesJSON(JSON.stringify(p.rules, null, 2))
    setRoleIds(p.applies_to_roles)
    setIsActive(p.is_active)
    setAdvice(p.advice ?? {})
    setError('')
    setMessage('')
  }

  function newPolicy() {
    setSelectedId('new')
    setName('')
    setDescription('')
    setRulesJSON(defaultRules)
    setRoleIds([])
    setIsActive(true)
    setAdvice({})
    setError('')
    setMessage('')
  }

  function toggleRole(id: string) {
    setRoleIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]))
  }

  function parseRules(): SafetyRule[] {
    const parsed = JSON.parse(rulesJSON) as SafetyRule[]
    if (!Array.isArray(parsed)) throw new Error('rules must be a JSON array')
    return parsed
  }

  async function onSubmit(e: FormEvent) {
    e.preventDefault()
    setError('')
    setMessage('')
    let rules: SafetyRule[]
    try {
      rules = parseRules()
    } catch {
      setError('Rules must be valid JSON array of safety rules')
      return
    }
    const body = {
      name,
      description,
      rules,
      applies_to_roles: roleIds,
      is_active: isActive,
      advice,
    }
    try {
      if (selectedId === 'new') {
        const created = await api<SafetyPolicy>('/api/v1/admin/safety-policies', {
          method: 'POST',
          body: JSON.stringify(body),
        })
        setMessage('Policy created')
        setSelectedId(created.id)
      } else if (selectedId) {
        await api(`/api/v1/admin/safety-policies/${selectedId}`, {
          method: 'PUT',
          body: JSON.stringify(body),
        })
        setMessage('Policy saved')
      }
      load()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Save failed')
    }
  }

  async function removePolicy() {
    if (!selectedId || selectedId === 'new') return
    if (!(await confirmDialog({ title: 'Delete policy?', body: <>Delete the safety policy <strong>{name}</strong>? It stops applying immediately.</>, confirmLabel: 'Delete policy' }))) return
    await api(`/api/v1/admin/safety-policies/${selectedId}`, { method: 'DELETE' })
    setSelectedId(null)
    load()
  }

  return (
    <>
      <header className="page-header">
        <div>
          <h1>Safety policies</h1>
          <p className="subtitle">Rules run before any cluster change. Empty role selection applies the policy to everyone.</p>
        </div>
        <button type="button" className="btn btn--primary" onClick={newPolicy}>
          New policy
        </button>
      </header>

      <section className="panel policy-list">
        <h2>Policies</h2>
        {policies.length === 0 && <p className="muted">No policies yet. Create one from the button above.</p>}
        <ul className="policy-picker">
          {policies.map((p) => (
            <li key={p.id}>
              <button type="button" className={selectedId === p.id ? 'active' : ''} onClick={() => selectPolicy(p)}>
                <strong>{p.name}</strong>
                <span>{p.is_active ? 'active' : 'disabled'}</span>
                <span className="muted">{p.applies_to_role_names.join(', ') || 'all roles'}</span>
              </button>
            </li>
          ))}
        </ul>
      </section>

      {selectedId != null && (
        <Drawer title={selectedId === 'new' ? 'New policy' : 'Edit policy'} onClose={() => setSelectedId(null)}>
            <form className="policy-form" onSubmit={onSubmit}>
              <label>
                Name
                <input value={name} onChange={(e) => setName(e.target.value)} required />
              </label>
              <label>
                Description
                <input value={description} onChange={(e) => setDescription(e.target.value)} />
              </label>
              <fieldset>
                <legend>Applies to dashboard roles</legend>
                <div className="role-chips">
                  {roles.map((r) => (
                    <label key={r.id} className="checkbox">
                      <input
                        type="checkbox"
                        checked={roleIds.includes(r.id)}
                        onChange={() => toggleRole(r.id)}
                      />
                      {r.name}
                    </label>
                  ))}
                </div>
                <p className="muted">Empty selection = policy applies to every role.</p>
              </fieldset>
              <label className="checkbox">
                <input type="checkbox" checked={isActive} onChange={(e) => setIsActive(e.target.checked)} />
                Active
              </label>
              <fieldset>
                <legend>Manifest checks</legend>
                <p className="muted">What Apply says about a manifest. When several policies apply to a person, the strictest wins.</p>
                {adviceRules.map((rule) => (
                  <label key={rule.code} className="check-level">
                    <span>
                      <strong>{rule.title}</strong>
                      <span className="muted">{rule.description}</span>
                    </span>
                    <select
                      value={advice[rule.code] ?? ''}
                      onChange={(e) =>
                        setAdvice((cur) => {
                          const next = { ...cur }
                          if (e.target.value) next[rule.code] = e.target.value
                          else delete next[rule.code]
                          return next
                        })
                      }
                    >
                      <option value="">Default (warn)</option>
                      <option value="off">Off</option>
                      <option value="warn">Warn</option>
                      <option value="block">Block</option>
                    </select>
                  </label>
                ))}
              </fieldset>
              <label>
                Rules (JSON)
                <Editor
                  height="280px"
                  defaultLanguage="json"
                  theme={resolvedTheme === 'light' ? 'light' : 'vs-dark'}
                  value={rulesJSON}
                  onChange={(v) => setRulesJSON(v ?? '')}
                  options={{ minimap: { enabled: false }, fontFamily: 'JetBrains Mono, ui-monospace, monospace', fontSize: 13 }}
                />
              </label>
              <p className="muted rule-hint">
                Each rule: <code>effect</code> (deny | require_confirm | allow), <code>verbs</code>,{' '}
                <code>resources</code>, <code>scope</code> (cluster | namespaced | any).
              </p>
              <div className="drawer-actions">
                <button type="submit" className="btn btn--primary">Save policy</button>
                {selectedId !== 'new' && (
                  <button type="button" className="btn btn--danger" onClick={removePolicy}>
                    Delete
                  </button>
                )}
              </div>
              {message && <p className="ok">{message}</p>}
              {error && <p className="error">{error}</p>}
            </form>
        </Drawer>
      )}
    </>
  )
}