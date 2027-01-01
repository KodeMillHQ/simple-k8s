import type { Impact } from '../lib/mutate'

const marks = { info: 'i', warning: '!', danger: '!!' }
const words = { info: 'Note', warning: 'Warning', danger: 'Danger' }

/** What an action will do, worst first. */
export default function ImpactList({ items }: { items: Impact[] }) {
  if (items.length === 0) return null
  const order = { danger: 0, warning: 1, info: 2 }
  return (
    <section aria-label="What this will do">
      <h3 className="section-label">What this will do</h3>
      <ul className="impact-list">
        {[...items]
          .sort((a, b) => order[a.level] - order[b.level])
          .map((item) => (
            <li key={item.text} className={`impact impact--${item.level}`}>
              <span className="impact-mark" aria-hidden>{marks[item.level]}</span>
              <span>
                <span className="sr-only">{words[item.level]}: </span>
                {item.text}
              </span>
            </li>
          ))}
      </ul>
    </section>
  )
}
