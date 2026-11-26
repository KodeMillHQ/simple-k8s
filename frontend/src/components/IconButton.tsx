import type { ButtonHTMLAttributes } from 'react'

type IconName = 'rename' | 'remove' | 'key' | 'add'

const paths: Record<IconName, JSX.Element> = {
  rename: <path d="M12 20h9M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" />,
  remove: <path d="M3 6h18M8 6V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2m3 0-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6m5 5v6m4-6v6" />,
  key: <path d="M21 2l-2 2m-7.6 7.6a5.5 5.5 0 1 1-7.8 7.8 5.5 5.5 0 0 1 7.8-7.8Zm0 0L15.5 7.5m0 0 3 3L22 7l-3-3m-3.5 3.5L19 11" />,
  add: <path d="M12 5v14M5 12h14" />,
}

type Props = ButtonHTMLAttributes<HTMLButtonElement> & {
  icon: IconName
  label: string // tooltip + accessible name (the icon has no text)
  danger?: boolean
}

/** Icon-only button. The label is both the tooltip and the accessible name. */
export default function IconButton({ icon, label, danger, className = '', ...rest }: Props) {
  return (
    <button type="button" className={`icon-btn${danger ? ' icon-btn--danger' : ''} ${className}`} aria-label={label} title={label} {...rest}>
      <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
        {paths[icon]}
      </svg>
    </button>
  )
}
