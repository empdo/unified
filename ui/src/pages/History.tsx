import { useEffect, useState } from 'react'
import { ChevronDown } from 'lucide-react'
import { api, type HistoryEvent, type HistoryEventKind } from '../api'
import { Busy, Notice, Spinner, Stack, StateBadge } from '../components'
import { plural } from '../format'
import { useAction, usePageTitle } from '../hooks'
import { useMember } from '../me'
import { href } from '../router'

/**
 * Every kind of event the server records. The server also records "subtitle"
 * (internal/store/history.go), which api.ts does not list yet.
 */
type EventKind = HistoryEventKind

const FILTERS: { key: string; label: string; events?: EventKind[] }[] = [
  { key: 'all', label: 'Everything' },
  { key: 'downloads', label: 'Downloads', events: ['grabbed', 'imported', 'failed', 'cancelled', 'seeded'] },
  { key: 'failed', label: 'Failed', events: ['failed'] },
  { key: 'subtitles', label: 'Subtitles', events: ['subtitle'] },
  { key: 'library', label: 'Library', events: ['added', 'scanned', 'deleted', 'removed', 'withdrawn'] },
]

/** What each event is called, on its ticket. Exhaustive: a new kind of event must be named here. */
const LABELS: Record<EventKind, string> = {
  added: 'Added',
  scanned: 'Found on disk',
  grabbed: 'Grabbed',
  imported: 'Imported',
  failed: 'Failed',
  cancelled: 'Cancelled',
  deleted: 'Files deleted',
  removed: 'Removed',
  seeded: 'Done seeding',
  subtitle: 'Subtitles',
  withdrawn: 'Withdrawn',
  indexer: 'Indexer removed',
}

/** What members see instead, in plain words: they don't run the machinery. */
const MEMBER_LABELS: Partial<Record<EventKind, string>> = {
  added: 'Asked for',
  scanned: 'In library',
  grabbed: 'Download started',
  imported: 'Ready to watch',
  seeded: 'Finished',
}

/** Which ticket each event is printed on: booked, printing, punched, unused or torn. */
const TICKETS: Record<EventKind, 'wanted' | 'downloading' | 'imported' | 'ignored' | 'failed'> = {
  added: 'wanted',
  scanned: 'imported',
  grabbed: 'downloading',
  imported: 'imported',
  failed: 'failed',
  cancelled: 'ignored',
  deleted: 'ignored',
  removed: 'ignored',
  seeded: 'imported',
  subtitle: 'imported',
  withdrawn: 'ignored',
  indexer: 'ignored',
}

/** The history of everything, or of one movie or show, filtered by kind of event. */
export default function HistoryPage({ filter, media }: { filter: string; media?: number }) {
  const current = FILTERS.find((f) => f.key === filter) ?? FILTERS[0]
  usePageTitle(current.key === 'all' ? 'History · Activity' : `${current.label} · History · Activity`)
  const link = (show: string, of = media) => {
    const q = new URLSearchParams()
    if (show !== 'all') q.set('show', show)
    if (of) q.set('media', String(of))
    const s = q.toString()
    return href('/activity/history' + (s ? '?' + s : ''))
  }
  return (
    <>
      <nav className="pills history-filters" aria-label="Kind of event">
        {FILTERS.map((f) => (
          <a key={f.key} className="pill" aria-current={f === current ? 'page' : undefined} href={link(f.key)}>
            {f.label}
          </a>
        ))}
      </nav>
      {media && (
        <p className="small muted history-scope">
          Of one movie or show only. <a href={link(current.key, 0)}>Show everything</a>
        </p>
      )}
      <Events key={current.key} media={media} events={current.events?.join(',')} />
    </>
  )
}

/** The history of one movie or show, for its page. */
export function MediaHistory({ media, title }: { media: number; title?: string }) {
  return (
    <section className="media-history">
      <div className="section-head">
        <h2>History</h2>
      </div>
      <Events media={media} limit={8} compact strip={title} />
    </section>
  )
}

/** An episode's or season's title without its show's name: "S01E31 - Somewhere She'd Like", "Season 8 (2 episodes)". Movies keep theirs. */
function withoutShow(title: string, show: string): string {
  const rest = title.startsWith(show + ' ') ? title.slice(show.length + 1) : ''
  if (!/^(S\d|season )/i.test(rest)) return title
  return rest.charAt(0).toUpperCase() + rest.slice(1)
}

/** Events, newest first, grouped by day, with a button to load older ones. */
function Events(props: { media?: number; events?: string; limit?: number; compact?: boolean; strip?: string }) {
  const { media, events, limit = 100, compact, strip } = props
  const member = useMember()
  const [list, setList] = useState<HistoryEvent[]>()
  const [more, setMore] = useState(false)
  const load = useAction()

  const fetchPage = (before?: number) =>
    load.run(async () => {
      const page = await api.history({ media, events, before, limit })
      // On the movie's or show's own page its name needn't start every row.
      const named = strip ? page.events.map((e) => ({ ...e, title: withoutShow(e.title, strip) })) : page.events
      setList((prev) => (before ? [...(prev ?? []), ...named] : named))
      setMore(page.more)
    })

  useEffect(() => {
    fetchPage()
  }, [media, events])

  if (!list) return load.error ? <Notice kind="error">{load.error}</Notice> : <Spinner label="Loading history…" />
  if (list.length === 0 && compact) return <p className="muted">Nothing has happened to it yet.</p>
  if (list.length === 0)
    return (
      <div className="empty">
        <h2>Nothing has happened yet</h2>
        <p>
          {events
            ? 'Nothing of this kind is in the history. Try another filter.'
            : member
              ? 'What is asked for, downloaded and removed is written down here as it happens.'
              : 'What unified adds, grabs, imports and deletes is written down here as it happens.'}
        </p>
      </div>
    )

  // On a movie's or show's page the section heading is h2, so days are h3.
  const DayHeading = compact ? 'h3' : 'h2'
  const days: { day: string; rows: Row[] }[] = []
  for (const r of rows(list)) {
    const day = dayLabel(rowAt(r))
    if (days.at(-1)?.day !== day) days.push({ day, rows: [] })
    days.at(-1)!.rows.push(r)
  }

  return (
    <div className="history stagger">
      {days.map((d) => (
        <section key={d.day} className="history-day" aria-label={d.day}>
          <DayHeading className="history-date label">{d.day}</DayHeading>
          <ul className="list">
            {d.rows.map((r) =>
              r.kind === 'loop' ? (
                <LoopRow key={`loop${r.attempts[0].failed.id}`} loop={r} compact={compact} />
              ) : (
                <EventRow key={r.event.id} e={r.event} compact={compact} />
              ),
            )}
          </ul>
        </section>
      ))}
      {load.error && <Notice kind="error">{load.error}</Notice>}
      {more && (
        <div>
          {compact && media ? (
            <a className="button small" href={href(`/activity/history?media=${media}`)}>
              All of its history
            </a>
          ) : (
            <button className="button" disabled={load.busy} onClick={() => fetchPage(list.at(-1)?.id)}>
              <Busy on={load.busy} label="Loading…">
Show older
</Busy>
            </button>
          )}
        </div>
      )}
    </div>
  )
}

function EventRow({ e, compact }: { e: HistoryEvent; compact?: boolean }) {
  const kind = e.event as EventKind
  const member = useMember()
  const { label = member ? MEMBER_LABELS[kind] : undefined, detail } = describe(e, member)
  return (
    <li className="history-event">
      <span className="history-when">
        <time className="history-time" dateTime={e.at}>
          {time(e.at)}
        </time>
        <StateBadge state={TICKETS[kind] ?? 'ignored'} label={label ?? LABELS[kind] ?? e.event} />
      </span>
      <span className="history-what">
        <Title e={e} compact={compact} />
        {detail && <span className="history-detail">{detail}</span>}
      </span>
    </li>
  )
}

/** The event's title, linking to its movie or show while that is in the library (not on its own page). */
function Title({ e, compact }: { e: Pick<HistoryEvent, 'title' | 'mediaId' | 'inLibrary'>; compact?: boolean }) {
  if (compact || !e.inLibrary || !e.mediaId) return <span className="history-title">{e.title || 'Unknown'}</span>
  return (
    <a className="history-title plain" href={href(`/media/${e.mediaId}`)}>
      {e.title}
    </a>
  )
}

/**
 * The ticket's words and the line under the title, where the event's kind
 * alone says it badly. Members get no release or file names.
 */
function describe(e: HistoryEvent, member: boolean): { label?: string; detail?: string } {
  const detail = tidy(e.detail ?? '')
  switch (e.event as EventKind) {
    case 'grabbed':
    case 'imported':
    case 'seeded':
      return member ? {} : { detail }
    case 'deleted':
      // Asked to delete files when there were none: nothing was deleted.
      if (detail === '0 files') return { label: 'Nothing deleted', detail: 'No files were on disk.' }
      return { detail }
    case 'failed': {
      const { release, reason } = splitFailure(detail)
      if (member) return { detail: reason ? `The download failed: ${failureWords(reason)}. Another is tried.` : undefined }
      return { detail: reason ? `${release} · ${failureWords(reason)}` : release }
    }
    case 'subtitle': {
      // "SV from OpenSubtitles: The.Release.Name"
      const m = detail.match(/^([A-Za-z]{2,3}) from (.+?): (.*)$/)
      if (!m) return { detail }
      return { detail: member ? `${languageName(m[1])} from ${m[2]}` : `${languageName(m[1])} from ${m[2]} · ${m[3]}` }
    }
    default:
      return { detail }
  }
}

/** A release name and why it failed, from a failed event's detail: "<release>: <why>". */
function splitFailure(detail: string): { release: string; reason: string } {
  const at = detail.lastIndexOf(': ')
  if (at < 0) return { release: detail, reason: '' }
  return { release: detail.slice(0, at), reason: detail.slice(at + 2) }
}

/** Why one release failed, in plain words: "nobody was sharing it". */
export function failureWords(reason: string): string {
  if (reason === 'no metadata from peers') return 'nobody was sharing it'
  if (reason === 'no seeders') return 'nobody had all of it'
  if (reason === 'stalled') return 'it stopped downloading'
  if (reason === 'marked as failed') return 'given up on by hand'
  if (reason === 'no file matched what was wanted') return 'no file in it matched what was wanted'
  if (reason.startsWith('not downloaded: ')) return 'turned down: ' + reason.slice('not downloaded: '.length)
  return reason || 'reason not kept'
}

/** Why several releases failed, the same way each time: "none had anyone sharing them". */
function failuresWords(reason: string): string {
  if (reason === 'no metadata from peers') return 'none had anyone sharing them'
  if (reason === 'no seeders') return 'nobody had all of any of them'
  if (reason === 'stalled') return 'each stopped downloading'
  if (reason === 'marked as failed') return 'each was given up on by hand'
  if (reason === 'no file matched what was wanted') return 'none had a file that matched what was wanted'
  if (reason.startsWith('not downloaded: ')) return 'each was turned down: ' + reason.slice('not downloaded: '.length)
  return reason ? `each failed: ${reason}` : 'each failed'
}

const languages = typeof Intl.DisplayNames === 'function' ? new Intl.DisplayNames(['en-GB'], { type: 'language' }) : undefined

function languageName(code: string): string {
  try {
    return languages?.of(code.toLowerCase()) ?? code.toUpperCase()
  } catch {
    return code.toUpperCase()
  }
}

const ENTITIES: Record<string, string> = { nbsp: ' ', amp: '&', lt: '<', gt: '>', quot: '"', apos: "'" }

/**
 * A release name as indexers should have sent it: HTML entities decoded and
 * white space collapsed. Older history still has "&nbsp;" in some.
 */
export function tidy(s: string): string {
  if (!s.includes('&')) return s
  return s
    .replace(/&(#x[0-9a-f]+|#\d+|[a-z]+);/gi, (whole, name: string) => {
      if (name[0] === '#') {
        const n = name[1] === 'x' || name[1] === 'X' ? parseInt(name.slice(2), 16) : parseInt(name.slice(1), 10)
        return Number.isFinite(n) && n > 0 && n < 0x110000 ? String.fromCodePoint(n) : whole
      }
      return ENTITIES[name.toLowerCase()] ?? whole
    })
    .replace(/\s+/g, ' ')
    .trim()
}

/*
 * Grab and fail loops. When nobody shares a release, unified grabs it, gives
 * up after a few minutes, grabs the next, and so on: a run of Grabbed and
 * Failed pairs for the same episode with the same reason. Such a run shows as
 * one row, "Tried 7 releases · none had anyone sharing them", that opens to
 * the attempts.
 */

interface Attempt {
  failed: HistoryEvent
  grabbed?: HistoryEvent
  release: string
}

interface Loop {
  kind: 'loop'
  /** The movie or episodes tried for, as the newest failure names them: "Dexter season 8 (2 episodes)". */
  subject: string
  mediaId?: number
  inLibrary: boolean
  reason: string
  /** Newest first. */
  attempts: Attempt[]
}

type Row = { kind: 'event'; event: HistoryEvent } | Loop

const rowAt = (r: Row) => (r.kind === 'loop' ? r.attempts[0].failed.at : r.event.at)

/**
 * What an event is about, the same for a grab and its failure: the title
 * without its last bracket, as the grab of a season pack names "(2 of 12
 * episodes)" where its failure names "(2 episodes)".
 */
const subjectOf = (e: HistoryEvent) => e.title.replace(/ \([^()]*\)$/, '')
const keyOf = (e: HistoryEvent) => `${e.mediaId ?? ''}|${subjectOf(e)}`

/** The release a grab was of: its detail without the bracket of size, seeders and indexer. */
const grabbedRelease = (e: HistoryEvent) => tidy(e.detail ?? '').replace(/ \([^()]*\)$/, '')

/** The events as rows, newest first, with each run of two or more failures for the same thing and reason as one. */
function rows(events: HistoryEvent[]): Row[] {
  // Each failure with the grab of the same release before it.
  const attempts = new Map<number, Attempt>()
  const paired = new Set<number>()
  events.forEach((e, i) => {
    if (e.event !== 'failed') return
    const release = splitFailure(tidy(e.detail ?? '')).release
    const grabbed = events
      .slice(i + 1)
      .find((g) => g.event === 'grabbed' && !paired.has(g.id) && g.mediaId === e.mediaId && grabbedRelease(g) === release)
    if (grabbed) paired.add(grabbed.id)
    attempts.set(e.id, { failed: e, grabbed, release })
  })

  // Runs of failures for the same thing, unbroken by anything else that happened to it.
  const open = new Map<string, Loop>()
  const loops: Loop[] = []
  for (const e of events) {
    const key = keyOf(e)
    const attempt = attempts.get(e.id)
    if (attempt) {
      const reason = splitFailure(tidy(e.detail ?? '')).reason
      const run = open.get(key)
      if (run && run.reason === reason) {
        run.attempts.push(attempt)
        continue
      }
      const loop: Loop = { kind: 'loop', subject: e.title, mediaId: e.mediaId, inLibrary: e.inLibrary, reason, attempts: [attempt] }
      open.set(key, loop)
      loops.push(loop)
    } else if (!paired.has(e.id)) {
      open.delete(key)
    }
  }

  const first = new Map<number, Loop>()
  const hidden = new Set<number>()
  for (const loop of loops) {
    if (loop.attempts.length < 2) continue
    first.set(loop.attempts[0].failed.id, loop)
    for (const a of loop.attempts) {
      hidden.add(a.failed.id)
      if (a.grabbed) hidden.add(a.grabbed.id)
    }
  }
  const out: Row[] = []
  for (const e of events) {
    const loop = first.get(e.id)
    if (loop) out.push(loop)
    else if (!hidden.has(e.id)) out.push({ kind: 'event', event: e })
  }
  return out
}

/** Where to pick a release by hand for what a loop tried: the movie, the season or the episode. */
function releasesLink(loop: Loop): string | undefined {
  if (!loop.mediaId || !loop.inLibrary) return undefined
  const episode = loop.subject.match(/ S(\d+)E(\d+)\b/)
  if (episode) return href(`/releases?media=${loop.mediaId}&season=${Number(episode[1])}&episode=${Number(episode[2])}`)
  const season = loop.subject.match(/ season (\d+)\b/)
  if (season) return href(`/releases?media=${loop.mediaId}&season=${Number(season[1])}`)
  return href(`/releases?media=${loop.mediaId}`)
}

/** A run of failed grabs as one row, opening to the attempts. */
function LoopRow({ loop, compact }: { loop: Loop; compact?: boolean }) {
  const [open, setOpen] = useState(false)
  const member = useMember()
  const newest = loop.attempts[0].failed
  const oldest = loop.attempts.at(-1)!
  const from = time(oldest.grabbed?.at ?? oldest.failed.at)
  const n = loop.attempts.length
  const releases = member ? undefined : releasesLink(loop)
  const id = `attempts-${newest.id}`
  return (
    <li className="history-event history-loop">
      <span className="history-when">
        <time className="history-time" dateTime={newest.at}>
          {time(newest.at)}
        </time>
        <StateBadge state="failed" label={`Failed ${n} times`} />
      </span>
      <span className="history-what">
        <Title e={{ title: loop.subject, mediaId: loop.mediaId, inLibrary: loop.inLibrary }} compact={compact} />
        <span className="history-loop-summary">
          Tried {member ? `${n} times` : plural(n, 'release')} from {from} to {time(newest.at)} · {failuresWords(loop.reason)}
        </span>
        {!member && (
          <span className="history-loop-actions">
            <button
              type="button"
              className="button quiet small"
              aria-expanded={open}
              aria-controls={id}
              onClick={() => setOpen(!open)}
            >
              <ChevronDown size={16} aria-hidden="true" className={open ? 'chevron open' : 'chevron'} />
              <Stack show={open ? 1 : 0}>{[`Show the ${n} attempts`, 'Hide the attempts']}</Stack>
            </button>
            {releases && (
              <a className="button small" href={releases}>
                Browse releases
              </a>
            )}
          </span>
        )}
        {open && !member && (
          <div className="attempts opens" id={id}>
          <ol aria-label="Releases tried, newest first">
            {loop.attempts.map((a) => (
              <li key={a.failed.id}>
                <time className="history-time" dateTime={a.failed.at}>
                  {time(a.grabbed?.at ?? a.failed.at)}
                </time>
                <span className="attempt-what">
                  <span className="release-name">{a.release}</span>
                  {a.grabbed && <span className="history-detail">{grabFacts(a.grabbed)}</span>}
                </span>
              </li>
            ))}
          </ol>
          <p className="history-detail">
            Each went on the blocklist. To try one again, allow it again in the{' '}
            <a href={href('/activity/blocklist')}>blocklist</a>.
          </p>
          </div>
        )}
      </span>
    </li>
  )
}

/** What a grab said of its release: "42.07 GB, 23 seeders, from prowlarr". */
function grabFacts(e: HistoryEvent): string {
  const m = tidy(e.detail ?? '').match(/ \(([^()]*)\)$/)
  return m ? m[1] : ''
}

function dayLabel(at: string) {
  const d = new Date(at)
  const today = new Date()
  const yesterday = new Date(today.getTime() - 86400000)
  if (d.toDateString() === today.toDateString()) return 'Today'
  if (d.toDateString() === yesterday.toDateString()) return 'Yesterday'
  return d.toLocaleDateString('en-GB', {
    weekday: 'long',
    day: 'numeric',
    month: 'long',
    year: d.getFullYear() === today.getFullYear() ? undefined : 'numeric',
  })
}

const time = (at: string) => new Date(at).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' })
