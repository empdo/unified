import { useEffect, useRef, useState } from 'react'
import { api, type SubtitleJob, type SubtitleTrack, type Subtitles } from './api'
import { ProgressBar } from './components'
import { num, plural } from './format'

const names = (() => {
  try {
    return new Intl.DisplayNames(['en'], { type: 'language' })
  } catch {
    return undefined
  }
})()

/** "Swedish" for "sv"; the code itself when the browser can't name it. */
export function languageName(code: string) {
  if (!code) return 'Unknown language'
  try {
    return names?.of(code) ?? code.toUpperCase()
  } catch {
    return code.toUpperCase()
  }
}

/** How a subtitle is kept, and its tags: "file · SDH". */
export function trackKind(t: SubtitleTrack) {
  return [t.file ? 'file' : 'inside the video', t.hearingImpaired && 'SDH', t.forced && 'forced only']
    .filter(Boolean)
    .join(' · ')
}

/** One chip per language: the ones it has, then the wanted ones it lacks. */
export function SubtitleChips({ subtitles }: { subtitles?: Subtitles }) {
  if (!subtitles) return null
  const have = new Map<string, SubtitleTrack[]>()
  for (const t of subtitles.tracks) {
    if (!t.language || t.forced) continue
    have.set(t.language, [...(have.get(t.language) ?? []), t])
  }
  if (have.size === 0 && subtitles.missing.length === 0) return null
  return (
    <span className="sub-chips" aria-label="Subtitles">
      {[...have].map(([lang, tracks]) => {
        const inside = tracks.every((t) => !t.file)
        return (
          <span
            key={lang}
            className={inside ? 'sub-chip inside' : 'sub-chip'}
            title={`${languageName(lang)}: ${tracks.map(trackKind).join(', ')}`}
          >
            {lang.toUpperCase()}
          </span>
        )
      })}
      {subtitles.missing.map((lang) => (
        <span key={lang} className="sub-chip missing" title={`No ${languageName(lang)} subtitle yet`}>
          {lang.toUpperCase()}
        </span>
      ))}
    </span>
  )
}

/**
 * The search for a movie's or show's missing subtitles: the one the page
 * last loaded, or one started here, followed every second while it runs.
 * onProgress is called as items are done, for the page to show their new
 * subtitles.
 */
export function useSubtitleJob(mediaId: number | undefined, loaded: SubtitleJob | null | undefined, onProgress: () => void) {
  const [job, setJob] = useState<SubtitleJob | null>(loaded ?? null)
  const [message, setMessage] = useState<string>()
  const [error, setError] = useState<string>()
  const [starting, setStarting] = useState(false)
  const progress = useRef(onProgress)
  progress.current = onProgress

  // A search the page found, such as one started after an import.
  useEffect(() => {
    if (loaded && (!job || loaded.started !== job.started || (job.running && !loaded.running))) setJob(loaded)
  }, [loaded?.started, loaded?.running])

  useEffect(() => {
    if (!mediaId || !job?.running) return
    const timer = setInterval(() => {
      api.subtitleJob(mediaId).then(
        (r) => setJob(r.job),
        () => {},
      )
    }, 1000)
    return () => clearInterval(timer)
  }, [mediaId, job?.running, job?.started])

  // Each item done may have brought subtitles.
  const seen = useRef('')
  useEffect(() => {
    const key = job ? `${job.started}/${job.done}/${job.running}` : ''
    if (job && seen.current && key !== seen.current) progress.current()
    seen.current = key
  }, [job?.started, job?.done, job?.running])

  const start = async (only: { season?: number; item?: number } = {}) => {
    if (!mediaId) return
    setStarting(true)
    setError(undefined)
    setMessage(undefined)
    try {
      const r = await api.findMediaSubtitles(mediaId, only)
      if (r.job) setJob(r.job)
      else setMessage(r.message)
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setStarting(false)
    }
  }
  const busy = starting || Boolean(job?.running)
  return { job, message, error, busy, start }
}

/** How a search for missing subtitles is going, or how it went. */
export function SubtitleProgress({ job, message, error }: { job: SubtitleJob | null; message?: string; error?: string }) {
  if (error) return <p className="error-text subs-progress">{error}</p>
  if (message && !job?.running) return <p className="small muted subs-progress">{message}</p>
  if (!job) return null
  const percent = job.total ? (job.done / job.total) * 100 : 0
  const found = plural(job.found, 'subtitle')
  if (job.running) {
    return (
      <div className="subs-progress" role="status">
        <div className="small">
          <strong>Finding subtitles for {job.what}</strong>
          {job.total > 1 && (
            <>
              {' '}
              · {num(job.done)} of {num(job.total)} done
            </>
          )}{' '}
          · {found} found
        </div>
        <ProgressBar percent={job.total > 1 ? percent : 50} />
        {job.now && <div className="small muted">{job.now}…</div>}
      </div>
    )
  }
  return (
    <div className="subs-progress small" role="status">
      <span className={job.found > 0 ? 'ok' : 'muted'}>
        {job.found > 0 ? `Found ${found} for ${job.what}.` : `Found no subtitles for ${job.what}; unified looks again every day.`}
      </span>
      {job.failed > 0 && <div className="error-text">Could not search for some: {job.lastError}</div>}
    </div>
  )
}
