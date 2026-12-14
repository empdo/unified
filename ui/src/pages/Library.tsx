import { Check, Circle } from 'lucide-react'
import { useRef, type CSSProperties } from 'react'
import { api, type FrontStory, type LibraryEntry, type MediaSummary, type Progress } from '../api'
import { OutOfSpace, SpaceMeter } from '../asking'
import { useMe, useMember } from '../me'
import { Busy, Notice, Poster, ProgressBar, Spinner, Stack, StateBadge, stuckReason } from '../components'
import { DiskWarning } from '../disk'
import { num, plural, rate, timeLeft } from '../format'
import { useAction, useData, usePageTitle, useSettled } from '../hooks'
import { CountUp, useAppeared, useEntrance, useFlip, useOnChange, useSlidingUnderline, reducedMotion, EASE_OUT } from '../motion'
import { href } from '../router'
import { useActiveByMedia, useStatus } from '../status'

export default function Library({ params }: { params: URLSearchParams }) {
  usePageTitle('Library')
  const me = useMe()
  const library = useData(api.library, [], 10000)
  const front = useData(api.frontPage, [], 30000)
  const status = useStatus()
  const all = library.data ?? []
  // Someone signed in with their own Jellyfin account sees what they asked
  // for first; the owner's is the whole library, which needs no section.
  const split = me.via === 'jellyfin'
  const rest = split ? all.filter((m) => !m.mine) : all

  // The setup list, the Now strip and the front page sit above the shelf, and
  // whether each shows is known only once its data is in; the page is laid
  // out once all three requests have answered, so nothing lands on top of
  // the shelf afterwards. (They run at once; the status is usually in already.)
  const ready = !!library.data && !!status && !(front.loading && !front.data && !front.error)
  // The page's pieces come in once, as it first shows; the status polled in after that changes them in place.
  const entering = useEntrance(ready)
  if (library.error && !library.data) return <Notice kind="error">{library.error}</Notice>
  if (!ready) return <Spinner label="Loading library…" />

  return (
    <div className="library" data-enter={entering || undefined}>
      {me.admin && <Setup />}
      {me.admin && <DiskWarning />}
      <OutOfSpace />
      <Now titles={new Map(all.map((m) => [m.id, m.title]))} wanted={all.reduce((n, m) => n + (m.counts.wanted ?? 0), 0)} />
      <FrontPage stories={front.data ?? []} />
      {library.error && <Notice kind="error">{library.error}</Notice>}
      {split && <ForYou mine={all.filter((m) => m.mine)} reload={library.reload} />}
      {library.data?.length === 0 &&
        (me.admin ? (
          <div className="empty">
            <h2>Your library is empty</h2>
            <p>Search for a movie or show at the top of the page, browse what's popular, or import what is already in your movie and TV folders.</p>
            <div className="actions">
              <a className="button ink" href={href('/discover')}>
                Browse Discover
              </a>
              <a className="button" href={href('/scan')}>
                Find files on disk
              </a>
            </div>
          </div>
        ) : null)}
      {rest.length > 0 && <Shelf all={rest} params={params} reload={library.reload} title={split ? 'From everyone else' : 'Library'} />}
    </div>
  )
}

/**
 * What the viewer asked for with their Jellyfin account, before the rest of
 * the library, in the shelf's order: what can be watched first. Empty, it
 * says how to ask for something.
 */
function ForYou({ mine, reload }: { mine: LibraryEntry[]; reload: () => void }) {
  const member = useMember()
  const active = useActiveByMedia()
  const shown = mine
    .map((m) => ({ media: m, downloads: active.get(m.id) ?? [], state: shelfState(m, active.get(m.id) ?? []) }))
    .sort((a, b) => shelfRank(a) - shelfRank(b))
  return (
    <section className="for-you" aria-labelledby="for-you-title">
      <div className="section-head enter">
        <h2 id="for-you-title">For you</h2>
        {shown.length > 0 && (
          <span className="count">
            <CountUp value={shown.length} />
          </span>
        )}
      </div>
      <div className="for-you-intro enter">
        <p className="section-intro">
          {member ? "What you've asked for." : "What you've asked for with your Jellyfin account."}
          {shown.length === 0 &&
            ` Nothing yet: search for a movie or show at the top of the page, or browse Discover, and ask for it. It shows up here while it downloads, and you can watch it in Jellyfin once it's ready.`}
        </p>
        <SpaceMeter />
      </div>
      {shown.length === 0 ? (
        <div className="actions enter">
          <a className="button" href={href('/discover')}>
            Browse Discover
          </a>
        </div>
      ) : (
        <ul className="tgrid enter-each">
          {shown.map((t) => (
            <TicketCard key={t.media.id} media={t.media} downloads={t.downloads} state={t.state} reload={reload} />
          ))}
        </ul>
      )}
    </section>
  )
}

/** What is still to set up before unified can work, as a checklist. */
function Setup() {
  const status = useStatus()
  if (!status || (status.tmdb && status.indexers > 0)) return null
  const steps = [
    { done: status.tmdb, text: 'Add a TMDB API key, to find movies and shows', to: '/settings/sources' },
    { done: status.indexers > 0, text: 'Add an indexer, to find releases to download', to: '/settings/sources' },
  ]
  return (
    <section className="panel setup enter" aria-labelledby="setup-title">
      <h2 id="setup-title">Finish setting up</h2>
      <ul>
        {steps.map((s) => (
          <li key={s.text} className={s.done ? 'done' : undefined}>
            {s.done ? <Check size={18} aria-label="Done" /> : <Circle size={18} aria-label="To do" />}
            <span>{s.text}</span>
            {!s.done && (
              <a className="small" href={href(s.to)}>
                Open Settings → Sources
              </a>
            )}
          </li>
        ))}
      </ul>
    </section>
  )
}

/**
 * What unified is doing now: the running downloads and the search, in an ink
 * strip; when nothing runs, a single line saying so.
 */
function Now({ titles, wanted }: { titles: Map<number, string>; wanted: number }) {
  const member = useMember()
  const status = useStatus()
  const action = useAction()
  const settled = useSettled()
  if (!status) return null
  const active = status.status.active
  const search = status.status.search
  const queued = status.status.queued.length
  const shown = active.slice(0, search.current ? 3 : 4)
  const idle = active.length === 0 && !search.current

  const summary = [
    active.length > 0 ? `${plural(active.length, 'download')} running` : search.current ? 'Searching' : 'Nothing downloading',
    queued > 0 && `${num(queued)} queued`,
    wanted > 0 && `${num(wanted)} wanted`,
  ]
    .filter(Boolean)
    .join(' · ')

  return (
    <section className={`now enter${idle ? ' idle' : ''}`} aria-labelledby="now-title">
      <div className="now-head">
        <h2 id="now-title">Now</h2>
        <p className="now-summary" aria-live="polite">
          {summary}
        </p>
        {!member && (
          <div className="now-search">
            <span className="small">{action.error ?? 'Searches every 30 minutes'}</span>
            <button className="button small" disabled={action.busy || !!search.current} onClick={() => action.run(api.searchNow)}>
              <Busy on={action.busy} label="Starting…">
                <Stack show={search.current ? 1 : 0}>{['Search now', 'Searching…']}</Stack>
              </Busy>
            </button>
          </div>
        )}
      </div>
      {!idle && (
        <ul className="now-items" data-settled={settled || undefined}>
          {search.current && (
            <li className="now-item">
              <a href={href(`/media/${search.current.mediaId}`)}>
                <span className="now-title">
                  <span>{search.current.label}</span>
                </span>
                <div className="bar bar-indeterminate" aria-hidden="true">
                  <div />
                </div>
                <span className="now-meta">
                  {[member ? 'Looking for it' : 'Looking on the indexers', search.queued > 0 && `${num(search.queued)} more waiting`].filter(Boolean).join(' · ')}
                </span>
              </a>
            </li>
          )}
          {shown.map((p) => {
            const stuck = member ? undefined : stuckReason(p)
            return (
              <li key={p.id} className="now-item">
                <a href={href(`/media/${p.mediaId}`)}>
                  <span className="now-title">
                    <span>{titles.get(p.mediaId) ?? p.name}</span>
                    {p.hasInfo && (
                      <strong>
                        <CountUp value={Math.floor(p.percent)} />%
                      </strong>
                    )}
                  </span>
                  {!member && (
                    <span className="now-release" title={p.name}>
                      {p.name}
                    </span>
                  )}
                  <ProgressBar percent={p.hasInfo ? p.percent : 0} live={p.rate > 0} label={`${titles.get(p.mediaId) ?? p.name} downloaded`} />
                  <span className={`now-meta${stuck ? ' stuck' : ''}`}>{stuck ?? nowMeta(p, member)}</span>
                </a>
              </li>
            )
          })}
          {active.length > shown.length && (
            <li className="now-item">
              <a className="now-more" href={href('/activity')}>
                {plural(active.length - shown.length, 'more download')} in Activity
              </a>
            </li>
          )}
        </ul>
      )}
    </section>
  )
}

function nowMeta(p: Progress, member: boolean): string {
  if (!p.hasInfo) return member ? 'Starting' : `Starting · ${plural(p.peers, 'peer')}`
  return [rate(p.rate), timeLeft(p.done, p.total, p.rate), !member && plural(p.peers, 'peer')].filter(Boolean).join(' · ')
}

/** The movies and shows that arrived last, laid out as a front page: a lead story and up to three more. */
function FrontPage({ stories }: { stories: FrontStory[] }) {
  if (stories.length === 0) return null
  const [lead, ...rest] = stories
  return (
    <section className="front" aria-label="Latest arrivals">
      <article className="lead">
        <a className="lead-poster enter" href={href(`/media/${lead.id}`)} tabIndex={-1} aria-hidden="true">
          <Poster src={lead.poster} title={lead.title} size="lead" />
        </a>
        <div className="lead-body enter">
          <h2 className={lead.title.length > 60 ? 'lead-headline long' : 'lead-headline'}>
            <a href={href(`/media/${lead.id}`)}>{lead.title}</a>
          </h2>
          <p className="kicker">
            {isFresh(lead.at) ? <span className="fresh">Just in</span> : 'Latest arrival'} · {kicker(lead)}
          </p>
          {lead.overview && <p className="lead-overview">{lead.overview}</p>}
          {lead.kind === 'show' && lead.arrived.length > 1 && (
            <ul className="arrived">
              {lead.arrived.slice(0, 5).map((a) => (
                <li key={a}>{episodeName(lead, a)}</li>
              ))}
              {lead.arrived.length > 5 && <li className="muted">and {lead.arrived.length - 5} more</li>}
            </ul>
          )}
        </div>
      </article>
      {rest.length > 0 && (
        <div className="briefs enter-each">
          {rest.map((s) => (
            <a key={s.id} className="brief" href={href(`/media/${s.id}`)}>
              <Poster src={s.poster} title={s.title} size="sm" />
              <span className="brief-body">
                <span className="brief-headline">{s.title}</span>
                <span className="kicker">{kicker(s)}</span>
              </span>
            </a>
          ))}
        </div>
      )}
    </section>
  )
}

/** Arrived within the last day. */
const isFresh = (at: string) => Date.now() - Date.parse(at) < 24 * 60 * 60 * 1000

/** An episode as the history names it, without the show's title: "S02E03 - Who Is Alive?". */
const episodeName = (s: FrontStory, title: string) =>
  title.startsWith(s.title + ' ') ? title.slice(s.title.length + 1) : title

/** What arrived and when: "S02E03 - Who Is Alive? · arrived today at 21:14". */
function kicker(s: FrontStory): string {
  const what =
    s.kind === 'movie'
      ? s.year > 0
        ? `Film, ${s.year}`
        : 'Film'
      : s.arrived.length === 1
        ? episodeName(s, s.arrived[0])
        : `${num(s.arrived.length)} new episodes`
  return `${what} · arrived ${when(s.at)}`
}

function when(at: string): string {
  const d = new Date(at)
  const time = d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' })
  const days = Math.round((startOfDay(new Date()) - startOfDay(d)) / 86400000)
  if (days === 0) return `today at ${time}`
  if (days === 1) return `yesterday at ${time}`
  if (days < 7) return `on ${d.toLocaleDateString('en-GB', { weekday: 'long' })}`
  return `on ${d.toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })}`
}

const startOfDay = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()

type ShelfState = 'downloading' | 'wanted' | 'imported' | 'ignored'

/** A title's state as one ticket: downloading over wanted over in library. */
function shelfState(m: MediaSummary, downloads: Progress[]): ShelfState {
  const c = m.counts
  if (downloads.length > 0 || c.downloading) return 'downloading'
  if (c.wanted) return 'wanted'
  if (c.imported) return 'imported'
  return 'ignored'
}

const FILTERS: { id: ShelfState | 'all'; label: string }[] = [
  { id: 'all', label: 'All' },
  { id: 'imported', label: 'In library' },
  { id: 'downloading', label: 'Downloading' },
  { id: 'wanted', label: 'Wanted' },
  { id: 'ignored', label: 'Not wanted' },
]

/** Where a title goes on the shelf: anything already downloaded first (a show with some episodes in counts), then downloading, wanted, not wanted. */
function shelfRank(t: { media: MediaSummary; state: ShelfState }): number {
  if (t.media.counts.imported) return 0
  return { downloading: 1, wanted: 2, imported: 0, ignored: 3 }[t.state]
}

const KINDS = [
  { id: 'all', label: 'Movies and shows' },
  { id: 'movie', label: 'Movies' },
  { id: 'show', label: 'Shows' },
] as const

const SORTS = [
  { id: 'added', label: 'Recently added' },
  { id: 'title', label: 'Title' },
  { id: 'year', label: 'Year' },
] as const

/** Changes the library's filters in the address, without a new history entry each time. */
function setParam(params: URLSearchParams, key: string, value: string, fallback: string) {
  const next = new URLSearchParams(params)
  if (value === fallback) next.delete(key)
  else next.set(key, value)
  const q = next.toString()
  window.location.replace('#/' + (q ? '?' + q : ''))
}

/** Every movie and show as a ticket, filtered by state and kind. */
function Shelf({ all, params, reload, title }: { all: MediaSummary[]; params: URLSearchParams; reload: () => void; title: string }) {
  const admin = useMe().admin
  const active = useActiveByMedia()
  const filter = (params.get('state') ?? 'all') as ShelfState | 'all'
  const kind = params.get('kind') ?? 'all'
  const sort = params.get('sort') ?? 'added'
  const underline = useSlidingUnderline<HTMLDivElement>(filter)
  // When the filter, kind or sort changes, the tickets that stay glide to their new places.
  const flip = useFlip<HTMLUListElement>([filter, kind, sort])
  const change = (key: string, value: string, fallback: string) => {
    flip.capture()
    setParam(params, key, value, fallback)
  }

  const withState = all.map((m) => ({ media: m, downloads: active.get(m.id) ?? [], state: shelfState(m, active.get(m.id) ?? []) }))
  const ofKind = withState.filter((t) => kind === 'all' || t.media.kind === kind)
  const count = (id: ShelfState | 'all') => ofKind.filter((t) => id === 'all' || t.state === id).length
  const shown = ofKind
    .filter((t) => filter === 'all' || t.state === filter)
    // What can be watched comes first, then what is on its way, then the rest;
    // the chosen order applies within each.
    .sort(
      (a, b) =>
        shelfRank(a) - shelfRank(b) ||
        (sort === 'title'
          ? a.media.title.localeCompare(b.media.title)
          : sort === 'year'
            ? b.media.year - a.media.year || a.media.title.localeCompare(b.media.title)
            : 0),
    )

  return (
    <section aria-labelledby="shelf-title">
      <div className="section-head enter shelf-head">
        <h2 id="shelf-title">{title}</h2>
        <span className="count">
          {plural(all.filter((m) => m.kind === 'movie').length, 'movie')} · {plural(all.filter((m) => m.kind === 'show').length, 'show')}
        </span>
        {admin && (
          <a className="section-link" href={href('/scan')}>
            Import files already on disk
          </a>
        )}
      </div>
      <div className="shelf-controls enter shelf-head">
        <div className="pills" role="group" aria-label="Show" ref={underline}>
          <span className="slide-marker" aria-hidden="true" />
          {FILTERS.filter((f) => f.id === 'all' || f.id === filter || count(f.id) > 0).map((f) => (
            <button
              key={f.id}
              type="button"
              className="pill"
              aria-pressed={filter === f.id}
              onClick={() => change('state', f.id, 'all')}
            >
              {f.label}{' '}
              <span className="count">
                <CountUp value={count(f.id)} />
              </span>
            </button>
          ))}
        </div>
        <label className="shelf-sort">
          <span className="visually-hidden">Kind</span>
          <select value={kind} onChange={(e) => change('kind', e.target.value, 'all')}>
            {KINDS.map((k) => (
              <option key={k.id} value={k.id}>
                {k.label}
              </option>
            ))}
          </select>
        </label>
        <label className="shelf-sort">
          <span className="shelf-sort-label">Sort</span>
          <select value={sort} onChange={(e) => change('sort', e.target.value, 'added')}>
            {SORTS.map((s) => (
              <option key={s.id} value={s.id}>
                {s.label}
              </option>
            ))}
          </select>
        </label>
      </div>
      {shown.length === 0 ? (
        <p className="tgrid-empty">
          Nothing here.{' '}
          <button
            type="button"
            className="link"
            onClick={() => {
              flip.capture()
              window.location.replace('#/')
            }}
          >
            Show everything
          </button>
        </p>
      ) : (
        <ul className="tgrid enter-each" ref={flip.ref}>
          {shown.map((t) => (
            <TicketCard key={t.media.id} media={t.media} downloads={t.downloads} state={t.state} reload={reload} />
          ))}
        </ul>
      )}
    </section>
  )
}

/** A movie's or show's state as the words on its ticket. */
function ticketLabel(m: MediaSummary, state: ShelfState, p: Progress | undefined): string | undefined {
  const c = m.counts
  if (state === 'downloading') {
    if (p?.hasInfo) return `Downloading ${Math.floor(p.percent)}%`
    return m.kind === 'show' ? `${num(c.downloading ?? 1)} downloading` : 'Downloading'
  }
  if (m.kind === 'show' && state === 'wanted') return `${num(c.wanted ?? 0)} wanted`
  return undefined
}

/** What a show has: "12 of 38 episodes in library"; a movie: "Film, 2017". */
function ticketMeta(m: MediaSummary): string {
  if (m.kind === 'movie') return m.year > 0 ? `Film, ${m.year}` : 'Film'
  const c = m.counts
  const total = (c.ignored ?? 0) + (c.wanted ?? 0) + (c.downloading ?? 0) + (c.imported ?? 0)
  const imported = c.imported ?? 0
  const year = m.year > 0 ? `TV, from ${m.year}` : 'TV'
  if (total === 0) return year
  if (imported === total) return `${year} · ${total === 1 ? '1 episode' : `all ${plural(total, 'episode')}`}`
  return `${year} · ${num(imported)} of ${plural(total, 'episode')}`
}

/**
 * A movie or show as a cinema ticket: the poster on a stub coloured by state,
 * torn off along the dashed line, and the state ticket under the title.
 */
function TicketCard(props: { media: MediaSummary; downloads: Progress[]; state: ShelfState; reload: () => void }) {
  const { media, downloads, state } = props
  const admin = useMe().admin
  const action = useAction()
  // The running download, if any; a show whose downloads all wait for a slot is queued, not downloading.
  const p = downloads.find((d) => !d.position) ?? downloads[0]
  const waiting = downloads.length > 0 && downloads.every((d) => d.position)

  // The library lists counts only, so look up the movie's item before changing it.
  const want = (want: boolean) =>
    action
      .run(async () => {
        const d = await api.media(media.id)
        if (d.movie) await api.wantItem(d.movie.id, want)
      })
      .then(props.reload)

  // A title that arrives while in view is punched: the card thumps down as its ticket is punched (StateBadge).
  const card = useRef<HTMLLIElement>(null)
  useOnChange(state, (now) => {
    if (now !== 'imported' || !card.current) return
    card.current.animate(
      reducedMotion()
        ? [{ opacity: 0.6 }, { opacity: 1 }]
        : [{ scale: 1 }, { scale: 1.03, offset: 0.3 }, { scale: 0.995, offset: 0.65 }, { scale: 1 }],
      { duration: 420, easing: EASE_OUT },
    )
  })
  const stampNow = useAppeared(!!media.arrivedAt)

  return (
    <li ref={card} className={`tcard tcard-${state}`} data-flip={media.id}>
      <div className="tcard-stub" aria-hidden="true">
        <Poster src={media.poster} title={media.title} size="stub" />
      </div>
      {media.arrivedAt && (
        <span className={stampNow ? 'stamp-new stamp-now' : 'stamp-new'} title={`Arrived ${new Date(media.arrivedAt).toLocaleString('en-GB')}`}>
          New
        </span>
      )}
      <div className="tcard-body">
        <h3 className="tcard-title">
          <a href={href(`/media/${media.id}`)}>{media.title}</a>
        </h3>
        <p className="tcard-meta">{ticketMeta(media)}</p>
        <div className="tcard-foot">
          {waiting ? (
            <StateBadge state="queued" label={media.kind === 'show' ? `${num(downloads.length)} queued` : 'Queued'} />
          ) : (
            <StateBadge state={state} label={ticketLabel(media, state, p)} percent={state === 'downloading' && p?.hasInfo ? p.percent : undefined} />
          )}
          {admin && media.kind === 'movie' && state === 'ignored' && (
            <button className="button quiet small" disabled={action.busy} onClick={() => want(true)}>
              <Busy on={action.busy}>Download</Busy>
            </button>
          )}
          {admin && media.kind === 'movie' && state === 'wanted' && (
            <button className="button quiet small" disabled={action.busy} onClick={() => want(false)}>
              <Busy on={action.busy}>Stop wanting</Busy>
            </button>
          )}
        </div>
        {action.error && <span className="error-text">{action.error}</span>}
      </div>
      {state === 'downloading' && !waiting && p?.hasInfo && (
        <span className="tcard-progress" aria-hidden="true">
          <span style={{ '--p': `${p.percent}%` } as CSSProperties} />
        </span>
      )}
    </li>
  )
}
