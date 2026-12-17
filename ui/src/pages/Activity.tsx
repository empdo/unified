import { api, type BlockEntry } from '../api'
import { Busy } from '../components'
import { useAction, useData } from '../hooks'
import { href } from '../router'
import { useStatus } from '../status'
import { useMember } from '../me'
import { num } from '../format'
import NowView, { BlocklistView, LogView } from './Downloads'
import HistoryPage from './History'

// The views of the Activity tab: what runs now, what happened, what is blocked, and the log.
const VIEWS = [
  { id: undefined, to: '/activity', label: 'Now' },
  { id: 'history', to: '/activity/history', label: 'History' },
  { id: 'blocklist', to: '/activity/blocklist', label: 'Blocklist', admins: true },
  { id: 'log', to: '/activity/log', label: 'Log', admins: true },
] as const

/**
 * Downloads, history, the blocklist and the log, under one tab and one
 * heading. Members follow what downloads and what happened, and change
 * nothing here.
 */
export default function ActivityPage({ view, params }: { view?: string; params: URLSearchParams }) {
  const member = useMember()
  const views = VIEWS.filter((v) => !member || !('admins' in v))
  const current = views.find((v) => v.id === view) ?? views[0]
  // The blocklist is for admins alone: a member's browser doesn't ask for it.
  const blocklist = useData(() => (member ? Promise.resolve<BlockEntry[]>([]) : api.blocklist()), [member], 30000)
  const blocked = blocklist.data?.length

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Activity</h1>
          <Summary />
        </div>
        {!member && <SearchNow />}
      </div>
      <nav className="pills activity-views" aria-label="Activity">
        {views.map((v) => (
          <a key={v.to} className="pill" href={href(v.to)} aria-current={v === current ? 'page' : undefined}>
            {v.label}
            {/* Room for the count is kept while it loads, so the pills after it stay put. */}
            {v.id === 'blocklist' && blocked === undefined && <span className="count count-pending" aria-hidden="true" />}
            {v.id === 'blocklist' && blocked !== undefined && blocked > 0 && <span className="count">{num(blocked)}</span>}
          </a>
        ))}
      </nav>
      <div className="activity-view">
        {current.id === 'history' ? (
          <HistoryPage
            key={params.toString()}
            filter={params.get('show') ?? 'all'}
            media={Number(params.get('media')) || undefined}
          />
        ) : current.id === 'blocklist' ? (
          <BlocklistView list={blocklist} />
        ) : current.id === 'log' ? (
          <LogView />
        ) : (
          <NowView />
        )}
      </div>
    </>
  )
}

/** One line of what runs now: "2 downloading · 1 queued · 3 seeding · VPN connected". */
function Summary() {
  const status = useStatus()
  const member = useMember()
  if (!status) return <p className="muted activity-summary">&nbsp;</p>
  const { active, queued, seeding, vpn, vpnError, dbError, search } = status.status
  const parts = [
    active.length > 0 ? `${num(active.length)} downloading` : search.current ? (member ? 'Looking for something' : 'Searching') : 'Nothing downloading',
    queued.length > 0 && `${num(queued.length)} ${member ? 'waiting their turn' : 'queued'}`,
    !member && seeding.length > 0 && `${num(seeding.length)} seeding`,
  ].filter(Boolean)
  if (member) {
    return (
      <p className="muted activity-summary" aria-live="polite">
        {parts.join(' · ')}
      </p>
    )
  }
  return (
    <p className="muted activity-summary" aria-live="polite">
      {parts.join(' · ')}
      {' · '}
      {vpnError ? (
        <span className="vpn-alarm">VPN down, torrents stopped</span>
      ) : vpn ? (
        <span>VPN connected</span>
      ) : (
        <span className="vpn-none">No VPN</span>
      )}
      {dbError && !member && (
        <>
          {' · '}
          <span className="db-alarm">Database not saving</span>
        </>
      )}
    </p>
  )
}

/** Searches the indexers for everything wanted, now rather than at the next half hour. */
function SearchNow() {
  const status = useStatus()
  const action = useAction()
  const searching = !!status?.status.search.current
  const waiting = status?.status.search.queued ?? 0
  return (
    <div className="actions activity-search">
      {action.error && <span className="error-text">{action.error}</span>}
      <button className="button" disabled={action.busy || searching} onClick={() => action.run(api.searchNow)}>
        <Busy on={action.busy} label="Starting…">
          {searching ? `Searching${waiting > 0 ? `, ${num(waiting)} more to go` : '…'}` : 'Search for wanted now'}
        </Busy>
      </button>
    </div>
  )
}
