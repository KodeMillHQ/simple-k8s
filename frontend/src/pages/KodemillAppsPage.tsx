import type { CSSProperties } from 'react'
import { kodemillApps, type KodemillApp } from '../lib/kodemillApps'

const accent = (a: KodemillApp) => ({ '--km-accent': a.accent }) as CSSProperties

function Platforms({ list }: { list: string[] }) {
  return (
    <ul className="kmx-platforms" aria-label="Available on">
      {list.map((p) => <li key={p}>{p}</li>)}
    </ul>
  )
}

function Highlights({ app }: { app: KodemillApp }) {
  return (
    <>
      <p className="kmx-best"><strong>Best for</strong> {app.bestFor}</p>
      <ul className="kmx-highlights" aria-label="Highlights">
        {app.highlights.map((h) => <li key={h}>✓ {h}</li>)}
      </ul>
    </>
  )
}

function Links({ app, primary }: { app: KodemillApp; primary?: boolean }) {
  return (
    <div className="kmx-links">
      <a className={`btn ${primary ? 'btn--primary' : ''}`} href={app.url} target="_blank" rel="noopener noreferrer">
        Visit {app.host} ↗
      </a>
      {app.extra && (
        <a className="btn" href={app.extra.url} target="_blank" rel="noopener noreferrer">
          {app.extra.label} ↗
        </a>
      )}
    </div>
  )
}

export default function KodemillAppsPage() {
  const [featured, ...rest] = kodemillApps
  return (
    <>
      <section className="kmx-hero" aria-labelledby="kmx-title">
        <p className="eyebrow">Built by KodeMill</p>
        <h1 id="kmx-title">Apps from KodeMill</h1>
        <p className="kmx-lede">
          {kodemillApps.length} privacy-first products. No ads, no selling of data, direct from the publisher.
        </p>
        <a className="btn" href="https://store.kodemill.com" target="_blank" rel="noopener noreferrer">Open the KodeMill Store ↗</a>
      </section>

      <h2 className="kmx-heading">Featured</h2>
      <article className="kmx-spot" style={accent(featured)}>
        <img className="kmx-icon kmx-icon--lg" src={featured.icon} alt={`${featured.name} icon`} width={96} height={96} />
        <div className="kmx-spot-body">
          <span className="kmx-cat">{featured.category}</span>
          <h3>{featured.name}</h3>
          <p className="kmx-tagline">{featured.tagline}</p>
          <p>{featured.description}</p>
          <Highlights app={featured} />
          <Platforms list={featured.platforms} />
        </div>
        <Links app={featured} primary />
      </article>

      <h2 className="kmx-heading">More from KodeMill <span className="muted">{rest.length} apps</span></h2>
      <ol className="kmx-grid" aria-label="KodeMill apps">
        {rest.map((a) => (
          <li key={a.name} className="kmx-card" style={accent(a)}>
            <img className="kmx-icon" src={a.icon} alt={`${a.name} icon`} width={56} height={56} loading="lazy" />
            <h3>{a.name}</h3>
            <span className="kmx-cat">{a.category}</span>
            <p className="kmx-tagline">{a.tagline}</p>
            <p className="kmx-desc">{a.description}</p>
            <Highlights app={a} />
            <Platforms list={a.platforms} />
            <Links app={a} primary />
          </li>
        ))}
      </ol>

      <ul className="kmx-trust" aria-label="Why KodeMill">
        <li>✓ Verified publisher</li>
        <li>⚡ Direct downloads</li>
        <li>🔒 No ads, no data selling</li>
      </ul>
    </>
  )
}
