import { useState } from 'react'
import { ArrowDown, ArrowUp, Check, ChevronLeft, ChevronsUpDown } from 'lucide-react'
import { api, type Candidate, type MediaDetail } from '../api'
import { Busy, Notice, Spinner } from '../components'
import { useConfirm } from '../confirm'
import { DiskWarning, spaceQuestion } from '../disk'
import { bytes, episodeCode } from '../format'
import { useAction, useData, usePageTitle } from '../hooks'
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

export default function ReleasesPage({ params }: { params: URLSearchParams }) {
  const media = Number(params.get('media'))
  const season = params.has('season') ? Number(params.get('season')) : undefined
  const episode = params.has('episode') ? Number(params.get('episode')) : undefined
  const releases = useData(() => api.releases(media, season, episode), [media, season, episode])
  const detail = useData(() => api.media(media), [media])
  const r = releases.data
  const grab = useAction()
  const confirm = useConfirm()
  const status = useStatus()
  const disk = status?.status.disk
  const noIndexers = status?.indexers === 0
  const [sort, setSort] = useState<Sort>({ key: 'rank', dir: 'descending' })
  const [hideRejected, setHideRejected] = useState(false)
  // Grabbed releases, most recent first; they move to the top of the table.
  const [grabbed, setGrabbed] = useState<string[]>([])

  const what = subject(detail.data, season, episode)
  usePageTitle(what ? `Releases · ${what}` : 'Releases')

  const all = r?.candidates ?? []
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
  const errors = (r?.errors ?? []).filter((e) => !(noIndexers && /no indexers/i.test(e)))

  const toggleSort = (key: SortKey) =>
    setSort((s) =>
      s.key !== key
        ? { key, dir: 'descending' }
        : s.dir === 'descending'
          ? { key, dir: 'ascending' }
          : { key: 'rank', dir: 'descending' },
    )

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
      {releases.error && <Notice kind="error">{releases.error}</Notice>}
      {releases.loading && <Spinner label="Searching indexers…" />}
      {errors.map((e) => (
        <Notice kind="warn" key={e}>
          {e}
        </Notice>
      ))}
      {grab.error && <Notice kind="error">Could not grab it: {grab.error}</Notice>}
      {grabbed.length > 0 && (
        <Notice>
          Grabbed {grabbed[0]}. Follow it in <a href={href('/activity')}>Activity</a>.
        </Notice>
      )}
      {r && all.length === 0 && (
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
                {errors.length > 0
                  ? 'Some indexers could not be searched, and the rest had nothing for it.'
                  : `The indexers have nothing for “${r.query}” yet.`}{' '}
                While it is wanted, unified keeps looking by itself.
              </p>
            </>
          )}
        </div>
      )}
      {r && all.length > 0 && (
        <>
          <div className="releases-tools">
            <p className="count">
              {all.length} found, {accepted} acceptable. When something is wanted, unified grabs the top acceptable
              release by itself, marked Top pick; Grab picks one yourself, even a rejected one.
            </p>
            <label className="releases-sort">
              Sort
              <select
                value={SORTS.find((o) => o.sort.key === sort.key && (sort.key === 'rank' || o.sort.dir === sort.dir))?.id}
                onChange={(e) => setSort(SORTS.find((o) => o.id === e.target.value)!.sort)}
              >
                {SORTS.map((o) => (
                  <option key={o.id} value={o.id}>
                    {o.label}
                  </option>
                ))}
              </select>
            </label>
            {rejected > 0 && (
              <button type="button" className="pill" aria-pressed={hideRejected} onClick={() => setHideRejected(!hideRejected)}>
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
              <tbody>
                {candidates.map((c) => {
                  const isPick = c.title === pickTitle
                  const done = grabbed.includes(c.title)
                  return (
                    <tr key={c.title} className={done ? 'grabbed' : c.reject ? 'rejected' : isPick ? 'pick' : ''}>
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
