import { Link } from 'react-router-dom'

export type Finding = {
  code: string
  severity: 'critical' | 'warning'
  title: string
  explanation: string
  evidence: string[] | null
  steps: string[] | null
  container?: string
  pods?: number
  pod?: string
}

/** "Why is this broken?": one card per problem, with proof and what to try next. */
export default function Findings({ items, namespace }: { items: Finding[]; namespace: string }) {
  if (items.length === 0) return null
  return (
    <section className="findings" aria-label="Why is this broken?">
      <h3 className="section-label">Why is this broken?</h3>
      {items.map((f) => (
        <article key={`${f.code}/${f.container ?? ''}`} className={`finding finding--${f.severity}`}>
          <header>
            <span className={f.severity === 'critical' ? 'badge badge--failed' : 'badge badge--pending'}>
              {f.severity === 'critical' ? 'Broken' : 'Check'}
            </span>
            <strong>{f.title}</strong>
          </header>
          <p>{f.explanation}</p>
          {(f.steps ?? []).length > 0 && (
            <>
              <p className="section-label">Try this</p>
              <ol>
                {f.steps!.map((step) => <li key={step}>{step}</li>)}
              </ol>
            </>
          )}
          {(f.evidence ?? []).length > 0 && (
            <details>
              <summary>How we know</summary>
              <ul className="mono">
                {f.evidence!.map((line, i) => <li key={i}>{line}</li>)}
              </ul>
            </details>
          )}
          {f.pod && (
            <p className="muted">
              {f.pods === 1 ? 'Seen in' : `Seen in ${f.pods} pods, for example`}{' '}
              <Link className="mono" to={`/pods/${encodeURIComponent(namespace)}/${encodeURIComponent(f.pod)}`}>{f.pod}</Link>
            </p>
          )}
        </article>
      ))}
    </section>
  )
}
