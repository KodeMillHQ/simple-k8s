// Icons are copied from each app's own project into public/kodemill-apps.
// KodeMill's own products, in the order they are shown. Facts and links come
// from kodemill.com (llms.txt); prices are deliberately left to the linked pages.
export type KodemillApp = {
  name: string
  icon: string
  category: string
  accent: string // card accent colour, as in the KodeMill Store
  platforms: string[]
  bestFor: string // the job this app is best at (from kodemill.com "which app fits which need")
  highlights: string[] // short selling points shown as pills
  tagline: string
  description: string
  url: string
  host: string
  cta: string // short, app-specific label for the primary button
  extra?: { label: string; url: string }
}

export const kodemillApps: KodemillApp[] = [
  {
    name: 'Strata Node',
    icon: '/kodemill-apps/strata-node.svg',
    tagline: 'Self-hosted cloud on your own K3s cluster',
    description:
      'Say what you want — run an app, let one machine reach another, publish a site — and the platform makes it happen, keeps it that way, and explains in plain words what changed when something goes wrong.',
    bestFor: 'Running your own apps on your own hardware, with plain-language explanations when something changes.',
    highlights: ['Self-hosted', 'Runs on K3s', 'Plain-language explanations'],
    category: 'Self-hosted Cloud',
    accent: '#4f46e5',
    platforms: ['Linux', 'K3s'],
    url: 'https://stratanode.io',
    cta: 'Explore Strata',
    host: 'stratanode.io',
  },
  {
    name: 'NutriSpend',
    icon: '/kodemill-apps/nutrispend.png',
    tagline: 'Grocery spending meets nutrition',
    description: 'Scan a receipt with AI to link grocery prices to nutrition, with price-change alerts and plain-language insights.',
    bestFor: 'Tracking grocery spending and nutrition straight from your receipts.',
    highlights: ['AI receipt scanning', 'Price-change alerts', 'Nutrition insights'],
    category: 'Health & Fitness',
    accent: '#15803d',
    platforms: ['Android', 'iOS'],
    url: 'https://nutrispend.app',
    cta: 'Start Saving',
    host: 'nutrispend.app',
    extra: { label: 'On kodemill.com', url: 'https://kodemill.com/nutrispend/' },
  },
  {
    name: 'Local Share',
    icon: '/kodemill-apps/localshare.png',
    tagline: 'Send files between devices, no cloud',
    description: 'Offline file transfer on the same network. Any file type, no account, and files never leave your local network.',
    bestFor: 'Sending files between two devices on the same network, without the cloud or the internet.',
    highlights: ['Works offline', 'No cloud', 'No account', 'No size limit'],
    category: 'Network Sharing',
    accent: '#1d4ed8',
    platforms: ['Windows', 'Linux', 'Android', 'iOS'],
    url: 'https://kodemill.com/local-share/',
    cta: 'Start Sharing',
    host: 'kodemill.com',
    extra: { label: 'Help center', url: 'https://local-share-kb.kodemill.com' },
  },
  {
    name: 'Tally',
    icon: '/kodemill-apps/tally.png',
    tagline: 'Personal finance, fully offline',
    description:
      'A manual ledger for income, expenses and transfers. Works completely offline, so your data never leaves your device.',
    bestFor: 'Simple personal finance and expense tracking with no bank connection — everything stays on your device.',
    highlights: ['Works offline', 'No cloud', 'No bank login'],
    category: 'Personal Finance',
    accent: '#c2410c',
    platforms: ['Windows', 'Linux', 'Android', 'iOS'],
    url: 'https://kodemill.com/tally/',
    cta: 'Get Tally',
    host: 'kodemill.com',
    extra: { label: 'Help center', url: 'https://tally-kb.kodemill.com' },
  },
  {
    name: 'Battery Mesh',
    icon: '/kodemill-apps/battery.png',
    tagline: 'Every device’s battery in one place',
    description: 'A live battery dashboard for your own and paired devices, with low-battery alerts over LAN and Bluetooth. No cloud, no account.',
    bestFor: 'Seeing the battery level of all your devices at once and getting low-battery alerts.',
    highlights: ['Works offline', 'No account', 'LAN & Bluetooth alerts'],
    category: 'Battery Check',
    accent: '#be123c',
    platforms: ['Windows', 'Linux', 'Android'],
    url: 'https://kodemill.com/battery-mesh/',
    cta: 'See Battery Mesh',
    host: 'kodemill.com',
  },
  {
    name: 'Did I Check It?',
    icon: '/kodemill-apps/did.png',
    tagline: 'Never wonder if you locked the door',
    description: 'Pin places like home or the office, attach a checklist, and get a notification the moment you leave so you can confirm once.',
    bestFor: 'Never wondering “did I lock the door?” — a checklist pops up the moment you leave home.',
    highlights: ['Location-based reminders', 'Checklist per place', 'Check-in streaks'],
    category: 'Peace of Mind',
    accent: '#0f766e',
    platforms: ['Android', 'iOS'],
    url: 'https://kodemill.com/did-i/',
    cta: 'Try It Now',
    host: 'kodemill.com',
  },
]
