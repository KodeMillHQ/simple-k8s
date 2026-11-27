import { useState, type CSSProperties } from 'react'
import { kodemillApps, type KodemillApp } from '../lib/kodemillApps'

const accent = (a: KodemillApp) => ({ '--km-accent': a.accent }) as CSSProperties

const platformIcon = (p: string) => {
  const mobile = ['android', 'ios'].includes(p.toLowerCase())
  const server = p.toLowerCase() === 'k3s'
  const d = mobile
    ? 'M8 2h8a2 2 0 0 1 2 2v16a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2zm4 17.5a1 1 0 1 0 0 .01'
    : server
      ? 'M4 4h16v6H4zM4 14h16v6H4zM7 7h.01M7 17h.01'
      : 'M3 4h18v12H3zM8 20h8M12 16v4'
  return (
    <svg viewBox="0 0 24 24" width="13" height="13" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d={d} />
    </svg>
  )
}

function Platforms({ list }: { list: string[] }) {
  return (
    <ul className="kmx-platforms" aria-label="Available on">
      {list.map((p) => <li key={p}>{platformIcon(p)}{p}</li>)}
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

function Links({ app, primary, hideExtra }: { app: KodemillApp; primary?: boolean; hideExtra?: boolean }) {
  return (
    <div className="kmx-links">
      <a className={`btn ${primary ? 'btn--primary' : ''}`} href={app.url} target="_blank" rel="noopener noreferrer">
        {app.cta} ↗
      </a>
      {app.extra && !hideExtra && (
        <a className="btn" href={app.extra.url} target="_blank" rel="noopener noreferrer">
          {app.extra.label} ↗
        </a>
      )}
    </div>
  )
}

function AppRow({ app }: { app: KodemillApp }) {
  const [open, setOpen] = useState(false)
  const id = `kmx-det-${app.name.replace(/\W+/g, '-').toLowerCase()}`
  return (
    <li className="kmx-row" style={accent(app)}>
      <div className="kmx-row-main">
        <img className="kmx-icon" src={app.icon} alt={`${app.name} icon`} width={56} height={56} loading="lazy" />
        <div className="kmx-row-text">
          <div className="kmx-row-head"><h3>{app.name}</h3><span className="kmx-cat">{app.category}</span></div>
          <p className="kmx-tagline">{app.tagline}</p>
          <Platforms list={app.platforms} />
        </div>
        <div className="kmx-row-actions">
          <button type="button" className="btn" aria-expanded={open} aria-controls={id} onClick={() => setOpen(!open)}>
            Details <span aria-hidden="true" className={`kmx-chev ${open ? 'is-open' : ''}`}>▾</span>
          </button>
          <Links app={app} primary hideExtra />
        </div>
      </div>
      {open && (
        <div className="kmx-details" id={id}>
          <p>{app.description}</p>
          <Highlights app={app} />
          {app.extra && (
            <a className="kmx-more" href={app.extra.url} target="_blank" rel="noopener noreferrer">{app.extra.label} ↗</a>
          )}
        </div>
      )}
    </li>
  )
}

const trustIcon = (d: string) => (
  <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={d} /></svg>
)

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
      <ol className="kmx-list" aria-label="KodeMill apps">
        {rest.map((a) => <AppRow key={a.name} app={a} />)}
      </ol>

      <ul className="kmx-trust" aria-label="Why KodeMill">
        <li>{trustIcon('M12 3l8 3v6c0 4.5-3.4 8-8 9-4.6-1-8-4.5-8-9V6zM9 12l2 2 4-4')}Verified publisher</li>
        <li>{trustIcon('M12 3v12M7 11l5 5 5-5M5 21h14')}Direct downloads</li>
        <li>{trustIcon('M6 11h12v9H6zM8 11V8a4 4 0 0 1 8 0v3')}No ads, no data selling</li>
      </ul>
    </>
  )
}
