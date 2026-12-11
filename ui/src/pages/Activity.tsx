import { href } from '../router'
import Downloads from './Downloads'
import HistoryPage from './History'

// The views of the Activity tab: what runs now, what happened, and what is blocked.
const VIEWS = [
  { id: undefined, to: '/activity', label: 'Now' },
  { id: 'history', to: '/activity/history', label: 'History' },
  { id: 'blocklist', to: '/activity/blocklist', label: 'Blocklist' },
] as const

/** Downloads, history and the blocklist, under one tab. */
export default function ActivityPage({ view, params }: { view?: string; params: URLSearchParams }) {
  const current = VIEWS.find((v) => v.id === view) ?? VIEWS[0]
  return (
    <>
      <nav className="pills activity-views" aria-label="Activity">
        {VIEWS.map((v) => (
          <a key={v.to} className="pill" href={href(v.to)} aria-current={v === current ? 'page' : undefined}>
            {v.label}
          </a>
        ))}
      </nav>
      {current.id === 'history' ? (
        <HistoryPage
          key={params.toString()}
          filter={params.get('show') ?? 'all'}
          media={Number(params.get('media')) || undefined}
        />
      ) : (
        <Downloads />
      )}
    </>
  )
}
