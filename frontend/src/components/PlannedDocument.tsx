import DiffBlock from './DiffBlock'

export type Advice = { rule: string; level: 'warn' | 'block'; message: string; fix: string }

export type PlannedDoc = {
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
  advice?: Advice[] | null
}

export function isBlocked(doc: PlannedDoc) {
  return !doc.dry_run_ok || doc.policy?.allowed === false || (doc.advice ?? []).some((a) => a.level === 'block')
}

/** One document of a dry run: its diff, the policy answer and advice about the manifest. */
export default function PlannedDocument({ doc }: { doc: PlannedDoc }) {
  const advice = [...(doc.advice ?? [])].sort((a, b) => a.level.localeCompare(b.level))
  const badge = isBlocked(doc) ? 'badge badge--failed' : doc.operation === 'create' ? 'badge badge--pending' : 'badge badge--running'
  return (
    <article className="preview-card">
      <header className="preview-card-head">
        <span className={badge}>{doc.operation || 'check'}</span>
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
      {advice.length > 0 && (
        <ul className="impact-list" aria-label="Advice about this manifest">
          {advice.map((a, i) => (
            <li key={`${a.rule}-${i}`} className={`impact impact--${a.level === 'block' ? 'danger' : 'warning'}`}>
              <span className="impact-mark" aria-hidden>{a.level === 'block' ? '!!' : '!'}</span>
              <span>
                <strong>{a.level === 'block' ? 'Must fix: ' : 'Advice: '}</strong>
                {a.message} <span className="muted">{a.fix}</span>
              </span>
            </li>
          ))}
        </ul>
      )}
      <DiffBlock diff={doc.diff} />
    </article>
  )
}
