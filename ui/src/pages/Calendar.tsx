import { api, type CalendarEpisode } from '../api'
import { Notice, Poster, Spinner } from '../components'
import { episodeCode } from '../format'
import { useData } from '../hooks'
import { ItemStatus } from '../itemstate'
import { href } from '../router'

/** How many days a page of the calendar covers: six weeks. */
const WINDOW = 42

/** A date as 2025-01-31, in the browser's time zone, as air dates are written. */
function ymd(d: Date) {
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`
}

/** The date `days` after (or before) a date written as 2025-01-31. */
function shift(date: string, days: number) {
  const d = new Date(date + 'T00:00:00')
  d.setDate(d.getDate() + days)
  return ymd(d)
}

const long = (date: string) =>
  new Date(date + 'T00:00:00').toLocaleDateString('en-GB', { weekday: 'long', day: 'numeric', month: 'long' })
const short = (date: string) => new Date(date + 'T00:00:00').toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })

/**
 * The episodes airing in six weeks, grouped by day. Without a start it begins
 * a week back, so what aired lately is still in view.
 */
export default function CalendarPage({ from: start }: { from?: string }) {
  const today = ymd(new Date())
  const from = start && /^\d{4}-\d{2}-\d{2}$/.test(start) ? start : shift(today, -7)
  const to = shift(from, WINDOW - 1)
  // The same calendar, a page on: the old page stays, dimmed, until the next arrives.
  const calendar = useData(() => api.calendar(from, to), [from], undefined, { keep: true })

  const days: { day: string; episodes: CalendarEpisode[] }[] = []
  for (const e of calendar.data ?? []) {
    if (days.at(-1)?.day !== e.airDate) days.push({ day: e.airDate, episodes: [] })
    days.at(-1)!.episodes.push(e)
  }
  // Today is always there when it is in view, even with nothing airing.
  if (calendar.data && today >= from && today <= to && !days.some((d) => d.day === today)) {
    days.push({ day: today, episodes: [] })
    days.sort((a, b) => a.day.localeCompare(b.day))
  }

  return (
    <>
      <div className="page-head">
        <h1>Calendar</h1>
        <div className="actions">
          <a className="button small" href={href(`/calendar?from=${shift(from, -WINDOW)}`)}>
            ← Earlier
          </a>
          <a className="button small" href={href('/calendar')}>
            Today
          </a>
          <a className="button small" href={href(`/calendar?from=${shift(from, WINDOW)}`)}>
            Later →
          </a>
        </div>
      </div>
      <p className="small muted">
        Episodes of your shows airing {short(from)} to {short(to)}.
      </p>
      {calendar.error && <Notice kind="error">{calendar.error}</Notice>}
      {calendar.loading && !calendar.data && <Spinner label="Loading the calendar…" />}
      {calendar.data && calendar.data.length === 0 && !calendar.loading && (
        <p className="muted">No episodes air in this time.</p>
      )}
      <div className={`calendar${calendar.loading ? ' reloading' : ''}`} aria-busy={calendar.loading}>
        {days.map((d) => (
          <section key={d.day} className={`calendar-day${d.day === today ? ' calendar-today' : ''}`}>
            <h3 className="calendar-date">{d.day === today ? `Today, ${long(d.day)}` : long(d.day)}</h3>
            {d.episodes.length === 0 ? (
              <p className="small muted calendar-empty">Nothing airs today.</p>
            ) : (
              <ul className="list">
                {d.episodes.map((e) => (
                  <li key={e.id} className="calendar-episode">
                    <Poster src={e.show.poster} title={e.show.title} size="xs" />
                    <span className="calendar-what">
                      <a className="calendar-show" href={href(`/media/${e.show.id}`)}>
                        {e.show.title}
                      </a>
                      <span className="small muted">
                        {episodeCode(e.season, e.episode)}
                        {e.title && ` · ${e.title}`}
                      </span>
                    </span>
                    <ItemStatus item={e} />
                  </li>
                ))}
              </ul>
            )}
          </section>
        ))}
      </div>
    </>
  )
}
