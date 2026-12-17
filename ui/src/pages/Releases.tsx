import { useEffect, useRef, useState } from 'react'
import { AlertTriangle, ArrowDown, ArrowUp, Check, ChevronLeft, ChevronsUpDown, PauseCircle } from 'lucide-react'
import { api, type Candidate, type MediaDetail, type ReleaseIndexer } from '../api'
import { Busy, Notice, Spinner } from '../components'
import { useConfirm } from '../confirm'
import { DiskWarning, spaceQuestion } from '../disk'
import { bytes, episodeCode, plural } from '../format'
import { useAction, useData, usePageTitle } from '../hooks'
import { useFlip } from '../motion'
import { applyEvent, askedFrom, noReleases, took, troubled, type ReleasesState } from '../releasesStream'
import { href } from '../router'
import { useStatus } from '../status'

type SortKey = 'rank' | 'size' | 'seeds'
type Sort = { key: SortKey; dir: 'descending' | 'ascending' }

const SORTS: { id: string; label: string; sort: Sort }[] = [
  { id: 'rank', label: 'Best first', sort: { key: 'rank', dir: 'descending' } },
  { id: 'size-descending', label: 'Largest first', sort: { key: 'size', dir: 'descending' } },
  { id: 'size-ascending', label: 'Smallest first', sort: { key: 'size', dir: 'ascending' } },
  { id: 'seeds-descending', label: 'Most seeds first', sort: { key: 'seeds', dir: 'descending' } },
  { id: 'seeds-ascending', label: 'Fewest seeds first', sort: { key: 'seeds', dir: 'ascending' } },
]

/** What the releases are for: "Blade Runner 2049 (2017)", "Dexter season 2", "Dexter S02E03". */
function subject(m: MediaDetail | undefined, season?: number, episode?: number): string | undefined {
  if (!m) return undefined
  if (m.kind === 'movie') return m.year > 0 ? `${m.title} (${m.year})` : m.title
  if (season === undefined) return m.title
  if (episode === undefined) return `${m.title} ${season === 0 ? 'specials' : `season ${season}`}`
  return `${m.title} ${episodeCode(season, episode)}`
}

/**
 * Searches the indexers and keeps what they have answered so far. Asking an
 * indexer anyway searches again, with it this time (and with the others
 * that were asked anyway before); until its first answer, the list of the
 * search before stays.
 */
function useReleaseSearch(media: number, season: number | undefined, episode: number | undefined, beforeChange: () => void) {
  const [state, setState] = useState<ReleasesState>(noReleases)
  const [error, setError] = useState<string>()
  const [anyway, setAnyway] = useState<string[]>([])
  const before = useRef(beforeChange)
  before.current = beforeChange
  const key = anyway.join('\n')
  // Another title or season is another search, with nothing asked anyway.
  const [lastSearch, setLastSearch] = useState({ media, season, episode })
  if (lastSearch.media !== media || lastSearch.season !== season || lastSearch.episode !== episode) {
    setLastSearch({ media, season, episode })
    setAnyway([])
    setState(noReleases)
  }

  useEffect(() => {
    const abort = new AbortController()
    setError(undefined)
    let first = true
    api
      .releases(media, season, episode, key ? key.split('\n') : [], (ev) => {
        before.current()
        // The search again keeps the list on show until it has something new.
        const keep = first && ev.event === 'start'
        first = false
        setState((s) => applyEvent(s, ev, keep))
      }, abort.signal)
      .catch((e: Error) => {
        if (!abort.signal.aborted) setError(e.message)
      })
    return () => abort.abort()
  }, [media, season, episode, key])

  return {
    state,
    error,
    askAnyway: (name: string) => setAnyway((a) => (a.includes(name) ? a : [...a, name])),
  }
}

/** Seconds since the search began, ticking on its own so the page around it doesn't redraw. */
function Elapsed() {
  const [from] = useState(() => Date.now())
  const [now, setNow] = useState(from)
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [])
  return <span className="num">{Math.floor((now - from) / 1000)} s</span>
}

/** One line per indexer: asking, what it found and how fast, or why it was not asked or failed, and a way to ask it again. */
function IndexerLines({ indexers, done, onAsk }: { indexers: ReleaseIndexer[]; done: boolean; onAsk: (name: string) => void }) {
  const [open, setOpen] = useState(false)
  if (indexers.length === 0) return null
  const clean = done && troubled(indexers).length === 0
  if (clean && !open) {
    const slowest = Math.max(...indexers.map((i) => i.millis))
    return (
      <p className="indexer-summary muted small">
        Asked {plural(indexers.length, 'indexer')}; the slowest took {took(slowest)}.{' '}
        <button type="button" className="link" onClick={() => setOpen(true)}>
          Show each
        </button>
      </p>
    )
  }
  return (
    <ul className="indexer-lines stagger" aria-label="Indexers">
      {indexers.map((i) => (
        <li key={i.name} className="indexer-line" data-state={i.state}>
          <span className="indexer-name">{i.name}</span>
          {i.state === 'searching' && (
            <span className="indexer-note">
              <span className="spinner spinner-inline" aria-hidden="true" />
              Searching… <Elapsed />
            </span>
          )}
          {i.state === 'answered' && (
            <span className="indexer-note">
              <Check size={14} aria-hidden="true" />
              {took(i.millis)} · {i.count === 0 ? 'nothing found' : plural(i.count, 'release')}
            </span>
          )}
          {i.state === 'failed' && (
            <>
              <span className="indexer-note failed">
                <AlertTriangle size={14} aria-hidden="true" />
                Failed after {took(i.millis)}: {i.error || 'no reason given'}. Left alone{askedFrom(i.until) && ` until ${askedFrom(i.until)}`}.
              </span>
              <button type="button" className="button small quiet" onClick={() => onAsk(i.name)}>
                Try again
              </button>
            </>
          )}
          {i.state === 'skipped' && (
            <>
              <span className="indexer-note skipped">
                <PauseCircle size={14} aria-hidden="true" />
                Skipped: {i.error || 'it failed lately'}
                {askedFrom(i.until) && `; asked again from ${askedFrom(i.until)}`}
              </span>
              <button type="button" className="button small quiet" onClick={() => onAsk(i.name)}>
                Ask anyway
              </button>
            </>
          )}
        </li>
      ))}
      {clean && (
        <li className="indexer-line">
          <button type="button" className="link small" onClick={() => setOpen(false)}>
            Hide
          </button>
        </li>
      )}
    </ul>
  )
}

export default function ReleasesPage({ params }: { params: URLSearchParams }) {
  const media = Number(params.get('media'))
  const season = params.has('season') ? Number(params.get('season')) : undefined
  const episode = params.has('episode') ? Number(params.get('episode')) : undefined
  // The rows glide to their places, and new ones come in, when the list changes
  // (useFlip is told just before: see below, where the list is known).
  const capture = useRef(() => {})
  const search = useReleaseSearch(media, season, episode, () => capture.current())
  const r = search.state
  const detail = useData(() => api.media(media), [media])
  const grab = useAction()
  const confirm = useConfirm()
  const status = useStatus()
  const disk = status?.status.disk
  const noIndexers = status?.indexers === 0 || (r.started && r.indexers.length === 0)
  const [sort, setSort] = useState<Sort>({ key: 'rank', dir: 'descending' })
  const [hideRejected, setHideRejected] = useState(false)
  // Grabbed releases, most recent first; they move to the top of the table.
  const [grabbed, setGrabbed] = useState<string[]>([])

  const what = subject(detail.data, season, episode)
  usePageTitle(what ? `Releases · ${what}` : 'Releases')

  const all = r.candidates
  const accepted = all.filter((c) => !c.reject).length
  const rejected = all.length - accepted
  // The release unified grabs by itself: the first acceptable one in its ranking.
  const pickTitle = all.find((c) => !c.reject)?.title
  const value = (c: Candidate) => (sort.key === 'size' ? c.size : c.seeders)
  const ordered =
    sort.key === 'rank'
      ? all
      : [...all].sort((a, b) => (sort.dir === 'descending' ? value(b) - value(a) : value(a) - value(b)))
  const candidates = [
    ...grabbed.flatMap((t) => all.filter((c) => c.title === t)),
    ...ordered.filter((c) => !grabbed.includes(c.title) && !(hideRejected && c.reject)),
  ]
  const problems = troubled(r.indexers).length
  const flip = useFlip<HTMLTableSectionElement>([candidates.map((c) => c.title).join('\n')])
  capture.current = flip.capture

  const toggleSort = (key: SortKey) => {
    flip.capture()
    setSort((s) =>
      s.key !== key
        ? { key, dir: 'descending' }
        : s.dir === 'descending'
          ? { key, dir: 'ascending' }
          : { key: 'rank', dir: 'descending' },
    )
  }

  const pick = async (c: Candidate) => {
    if (
      c.reject &&
      !(await confirm({
        title: 'Grab a rejected release?',
        body: `It was rejected: ${c.reject}.`,
        confirm: 'Grab anyway',
      }))
    )
      return
    const space = spaceQuestion(disk, c.size)
    if (
      space &&
      !(await confirm({
        title: 'Grab it anyway?',
        body: space.replace(/\s*Grab it anyway\?$/, ''),
        confirm: 'Grab anyway',
      }))
    )
      return
    if (await grab.run(() => api.grab(media, season ?? 0, episode ?? 0, c), c.title)) {
      flip.capture()
      setGrabbed((g) => [c.title, ...g.filter((t) => t !== c.title)])
      window.scrollTo({ top: 0, behavior: 'smooth' })
    }
  }

  const sortHeader = (key: SortKey, label: string) => {
    const on = sort.key === key
    const Icon = !on ? ChevronsUpDown : sort.dir === 'descending' ? ArrowDown : ArrowUp
    return (
      <th className="right sortable" aria-sort={on ? sort.dir : undefined}>
        <button type="button" onClick={() => toggleSort(key)}>
          {label}
          <Icon size={14} aria-hidden="true" style={on ? undefined : { opacity: 0.45 }} />
        </button>
      </th>
    )
  }

  return (
    <>
      <div className="page-head">
        <div>
          <a className="back" href={href(`/media/${media}`)}>
            <ChevronLeft size={16} aria-hidden="true" />
            Back to {detail.data?.title ?? 'the title'}
          </a>
          <h1>Releases{what && <> · {what}</>}</h1>
        </div>
      </div>
      <DiskWarning />
      {search.error && <Notice kind="error">{search.error}</Notice>}
      {!r.started && !search.error && <Spinner label="Searching indexers…" />}
      <IndexerLines indexers={r.indexers} done={r.done} onAsk={search.askAnyway} />
      {grab.error && <Notice kind="error">Could not grab it: {grab.error}</Notice>}
      {grabbed.length > 0 && (
        <Notice>
          Grabbed {grabbed[0]}. Follow it in <a href={href('/activity')}>Activity</a>.
        </Notice>
      )}
      {r.done && all.length === 0 && (
        <div className="empty">
          {noIndexers ? (
            <>
              <h2>No indexers are set up</h2>
              <p>unified finds releases by searching Torznab indexers, such as Prowlarr. Add one, and its releases show here.</p>
              <div className="actions">
                <a className="button primary" href={href('/settings/sources')}>
                  Add an indexer
                </a>
              </div>
            </>
          ) : (
            <>
              <h2>No releases found</h2>
              <p>
                {problems > 0
                  ? 'Some indexers were not searched, and the rest had nothing for it.'
                  : `The indexers have nothing for “${r.query}” yet.`}{' '}
                While it is wanted, unified keeps looking by itself.
              </p>
            </>
          )}
        </div>
      )}
      {all.length > 0 && (
        <>
          <div className="releases-tools">
            <p className="count">
              {all.length} found{r.done ? '' : ' so far'}, {accepted} acceptable. When something is wanted, unified grabs the top acceptable
              release by itself, marked Top pick; Grab picks one yourself, even a rejected one.
            </p>
            <label className="releases-sort">
              Sort
              <select
                value={SORTS.find((o) => o.sort.key === sort.key && (sort.key === 'rank' || o.sort.dir === sort.dir))?.id}
                onChange={(e) => {
                  flip.capture()
                  setSort(SORTS.find((o) => o.id === e.target.value)!.sort)
                }}
              >
                {SORTS.map((o) => (
                  <option key={o.id} value={o.id}>
                    {o.label}
                  </option>
                ))}
              </select>
            </label>
            {rejected > 0 && (
              <button type="button" className="pill" aria-pressed={hideRejected} onClick={() => {
                  flip.capture()
                  setHideRejected(!hideRejected)
                }}>
                Hide rejected <span className="count">{rejected}</span>
              </button>
            )}
          </div>
          <div className="table-wrap">
            <table className="releases release-table">
              <thead>
                <tr>
                  <th>Release</th>
                  {sortHeader('size', 'Size')}
                  {sortHeader('seeds', 'Seeds')}
                  <th>Verdict</th>
                  <th>
                    <span className="visually-hidden">Grab</span>
                  </th>
                </tr>
              </thead>
              <tbody ref={flip.ref}>
                {candidates.map((c) => {
                  const isPick = c.title === pickTitle
                  const done = grabbed.includes(c.title)
                  return (
                    <tr key={c.title} data-flip={c.title} className={done ? 'grabbed' : c.reject ? 'rejected' : isPick ? 'top-pick' : ''}>
                      <td className="cell-name">
                        <div className="release-name">
                          {isPick && (
                            <span className="pick-tag" title="The release unified grabs by itself">
                              <Check size={12} aria-hidden="true" />
                              Top pick
                            </span>
                          )}
                          {c.title}
                        </div>
                        <div className="chips">
                          {[c.resolution, c.hdr, c.source, c.codec, ...(c.tags ?? []), c.group].filter(Boolean).map((t) => (
                            <span className="chip" key={t}>
                              {t}
                            </span>
                          ))}
                          <span className="muted small">{c.indexer}</span>
                        </div>
                      </td>
                      <td className="right nowrap num cell-size">{bytes(c.size)}</td>
                      <td className="right num cell-seeds">{c.seeders >= 0 ? c.seeders : '?'}</td>
                      <td className="cell-verdict">
                        {c.reject ? <span className="verdict-no">{c.reject}</span> : <span className="verdict-ok">Acceptable</span>}
                      </td>
                      <td className="cell-grab">
                        {done ? (
                          <span className="grabbed-label">
                            <Check size={16} aria-hidden="true" />
                            Grabbed
                          </span>
                        ) : (
                          <button className="button small" disabled={grab.busy} onClick={() => pick(c)}>
                            <Busy on={grab.pending === c.title} label="Grabbing…">
                              Grab
                            </Busy>
                          </button>
                        )}
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        </>
      )}
    </>
  )
}
