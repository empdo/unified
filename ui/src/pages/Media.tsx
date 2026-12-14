import { useLayoutEffect, useRef, useState } from 'react'
import { ChevronLeft } from 'lucide-react'
import { api, type Item, type MediaDetail, type Profile, type Progress } from '../api'
import { Busy, Notice, Poster, Spinner } from '../components'
import { useConfirm } from '../confirm'
import { plural } from '../format'
import { useAction, useData, usePageTitle } from '../hooks'
import { useEntrance } from '../motion'
import { href, navigate } from '../router'
import { ItemStatus } from '../itemstate'
import { ShowSeasons } from '../seasons'
import { useActiveByMedia, useStatus } from '../status'
import { MediaHistory } from './History'
import { SubtitleChips, SubtitleProgress, useSubtitleJob } from '../subtitles'
import { UpgradeButton } from '../upgrade'
import { SpaceMeter } from '../asking'
import { askedByText, outOfSpace, useMe, useMeReload } from '../me'

export default function MediaPage({ id }: { id: number }) {
  const me = useMe()
  const member = !me.admin
  const media = useData(() => api.media(id), [id], 5000)
  // Loaded with the title, so the quality row is in place when the page first shows. Members have no choice of it.
  const profiles = useData(() => (member ? Promise.resolve([]) : api.profiles()), [member])
  const [removing, setRemoving] = useState(false)
  const status = useStatus()
  const downloads = useActiveByMedia().get(id) ?? []
  const subs = useSubtitleJob(media.data ? id : undefined, media.data?.subtitleJob, media.reload)
  usePageTitle(media.data?.title)
  const ready = !!media.data && !!status && !(profiles.loading && !profiles.data && !profiles.error)
  // Another title (a link from its page to another) comes in like a new page.
  const entering = useEntrance(ready && id)

  if (media.error && !media.data) return <Notice kind="error">{media.error}</Notice>
  // With the status too: a running download's progress and ticket are part of the first layout.
  if (!media.data || !status || (profiles.loading && !profiles.data && !profiles.error)) return <Spinner label="Loading…" />
  const m = media.data
  const movie = m.movie

  return (
    <div className="media-page" data-enter={entering || undefined}>
      <a className="back" href={href('/')}>
        <ChevronLeft size={16} aria-hidden="true" />
        Back to Library
      </a>
      <header className="hero">
        <div className="hero-poster enter">
          <Poster src={m.poster} title={m.title} size="lg" />
        </div>
        <div className="hero-head enter">
          <h1 className={m.title.length > 60 ? 'long' : undefined}>{m.title}</h1>
          <p className="hero-facts">{facts(m)}</p>
          {!member && m.requestedBy && m.requestedBy.length > 0 && (
            <p className="small muted asked-by">Asked for by {askedByText(m.requestedBy, me)}.</p>
          )}
        </div>
        <div className="hero-body enter">
          {m.overview && <Overview text={m.overview} />}
          {movie && <MovieStatus item={movie} download={downloads.find((p) => p.id === movie.downloadId) ?? downloads[0]} />}
          {!member && <ProfileSelect media={m} profiles={profiles.data ?? []} reload={media.reload} />}
          {member ? (
            <>
              <div className="actions hero-actions">
                {movie && <MemberMovieActions media={m} item={movie} reload={media.reload} />}
                <FindSubtitlesButton media={m} subs={subs} />
                <MemberTitleActions media={m} downloading={downloads.length} reload={media.reload} />
              </div>
              <SubtitleProgress job={subs.job} message={subs.message} error={subs.error} />
              <Yours media={m} />
            </>
          ) : (
            <>
              <div className="actions hero-actions">
                {movie && <MovieActions media={m} item={movie} reload={media.reload} />}
                <FindSubtitlesButton media={m} subs={subs} />
                <button
                  className="button danger remove-button"
                  onClick={() => setRemoving(!removing)}
                  aria-expanded={removing}
                  aria-controls="remove-panel"
                >
                  Remove…
                </button>
              </div>
              <SubtitleProgress job={subs.job} message={subs.message} error={subs.error} />
              {removing && <RemovePanel media={m} downloading={downloads.length} close={() => setRemoving(false)} reload={media.reload} />}
            </>
          )}
        </div>
      </header>
      {m.kind === 'show' && (
        <section className="media-seasons" aria-label="Seasons and episodes">
          <ShowSeasons
            media={m}
            downloads={downloads}
            reload={media.reload}
            findSubtitles={(season) => subs.start({ season })}
            subtitlesBusy={subs.busy}
          />
        </section>
      )}
      <MediaHistory media={m.id} title={m.title} />
    </div>
  )
}

/** The kind and year, and for a show how much there is: "TV show · 2023 · 2 seasons, 38 episodes". */
function facts(m: MediaDetail): string {
  if (m.kind === 'movie') return ['Movie', m.year > 0 && m.year].filter(Boolean).join(' · ')
  const seasons = m.seasons.filter((s) => s.number > 0)
  const episodes = seasons.reduce((n, s) => n + s.episodes.length, 0)
  return [
    'TV show',
    m.year > 0 && `from ${m.year}`,
    seasons.length > 0 && `${plural(seasons.length, 'season')}, ${plural(episodes, 'episode')}`,
  ]
    .filter(Boolean)
    .join(' · ')
}

/** The overview; on a phone clamped to three lines, with a button to read the rest. */
function Overview({ text }: { text: string }) {
  const [open, setOpen] = useState(false)
  const [clamped, setClamped] = useState(false)
  const ref = useRef<HTMLParagraphElement>(null)
  useLayoutEffect(() => {
    const measure = () => {
      const el = ref.current
      if (el && !open) setClamped(el.scrollHeight > el.clientHeight + 1)
    }
    measure()
    window.addEventListener('resize', measure)
    return () => window.removeEventListener('resize', measure)
  }, [text, open])
  return (
    <div className="overview-wrap">
      <p ref={ref} id="overview" className={open ? 'overview' : 'overview overview-clamp'}>
        {text}
      </p>
      {(clamped || open) && (
        <button type="button" className="link overview-more" aria-expanded={open} aria-controls="overview" onClick={() => setOpen(!open)}>
          {open ? 'Less' : 'More'}
        </button>
      )}
    </div>
  )
}

/**
 * A movie's actions, led by the one next step for its state: Download when
 * not wanted, Browse releases while wanted and not found. In the library
 * nothing is pressing, so nothing is red.
 */
function MovieActions({ media: m, item, reload }: { media: MediaDetail; item: Item; reload: () => void }) {
  const action = useAction()
  const releases = href(`/releases?media=${m.id}`)
  const want = (on: boolean) => action.run(() => api.wantItem(item.id, on)).then(reload)
  const missing = item.state === 'wanted' && !item.path
  return (
    <>
      {item.state === 'ignored' && (
        <button className="button primary" disabled={action.busy} onClick={() => want(true)}>
          <Busy on={action.busy}>Download</Busy>
        </button>
      )}
      <a className={missing ? 'button primary' : 'button'} href={releases}>
        Browse releases
      </a>
      {item.state === 'wanted' && (
        <button className="button" disabled={action.busy} onClick={() => want(false)}>
          <Busy on={action.busy}>{item.path ? 'Keep this file' : 'Stop wanting'}</Busy>
        </button>
      )}
      {item.subtitles && (
        <a className="button" href={href(`/subtitles/${item.id}`)}>
          Subtitles
        </a>
      )}
      {action.error && <span className="error-text">{action.error}</span>}
    </>
  )
}

/**
 * A member's actions for a movie: get it when nobody wants it, and its
 * subtitles once it is in the library.
 */
function MemberMovieActions({ media: m, item, reload }: { media: MediaDetail; item: Item; reload: () => void }) {
  const action = useAction()
  const reloadMe = useMeReload()
  const full = outOfSpace(useMe())
  const get = () =>
    action.run(() => api.askFor('movie', m.tmdbId)).then((ok) => {
      if (!ok) return
      reload()
      reloadMe()
    })
  return (
    <>
      {item.state === 'ignored' && !item.path && (
        <button
          className="button primary"
          disabled={action.busy || full}
          title={full ? 'Make room first: remove or withdraw from something you asked for' : undefined}
          onClick={get}
        >
          <Busy on={action.busy} label="Asking…">
            Get it
          </Busy>
        </button>
      )}
      {item.subtitles && (
        <a className="button" href={href(`/subtitles/${item.id}`)}>
          Subtitles
        </a>
      )}
      {action.error && <span className="error-text">{action.error}</span>}
    </>
  )
}

/** "seasons 1, 2 and 4", "season 3", "the specials". */
function seasonsText(list: number[]): string {
  const names = list.map((n) => (n === 0 ? 'the specials' : String(n)))
  const regular = list.filter((n) => n > 0)
  const head = regular.length === 1 ? 'season ' : regular.length > 1 ? 'seasons ' : ''
  if (names.length === 1) return head + names[0]
  return head + `${names.slice(0, -1).join(', ')} and ${names.at(-1)}`
}

/**
 * What of a movie or show is a member's, in words, and the space it takes.
 * A show's seasons each say whose they are below.
 */
function Yours({ media: m }: { media: MediaDetail }) {
  const has = m.movie
    ? m.movie.state !== 'ignored' || !!m.movie.path
    : m.seasons.some((s) => s.episodes.some((e) => e.state !== 'ignored' || e.path))
  let text: string
  if (!m.mine) {
    text = !has
      ? m.movie
        ? "Nobody has asked for it yet. Get it, and it's downloaded for you to watch in Jellyfin."
        : "Nobody has asked for any of it yet. Ask for a season below, and it's downloaded for you to watch in Jellyfin."
      : m.movie
        ? 'Someone else asked for it, so it is here for you to watch too.'
        : 'Someone else asked for it. Ask for more seasons below, and they count towards your space.'
  } else if (m.movie) {
    text = m.canRemove
      ? 'You asked for it, and nobody else has: removing it deletes its file.'
      : 'You asked for it, and so did someone else: withdrawing keeps it here for them.'
  } else {
    text = `You asked for ${seasonsText(m.mySeasons)}.`
    if (m.canRemove) text += ' Nobody else asked for any of it.'
    else if (m.canWithdraw)
      text +=
        m.mySeasons.length === 1
          ? ' Someone else wants that season too, so withdrawing keeps it in the library.'
          : ' Someone else wants those seasons too, so withdrawing keeps them in the library.'
  }
  return (
    <div className="yours">
      <p>{text}</p>
      <SpaceMeter />
    </div>
  )
}

/**
 * Removing a movie or show, for a member: what only they asked for goes,
 * files and all; from what others want too they withdraw, and it stays for
 * the others. Each says first what will happen.
 */
function MemberTitleActions(props: { media: MediaDetail; downloading: number; reload: () => void }) {
  const { media: m, downloading, reload } = props
  const action = useAction()
  const confirm = useConfirm()
  const reloadMe = useMeReload()
  // When all they asked for of a show is one season, that season's own
  // buttons below do the same, so they aren't shown twice.
  const one = !m.movie && m.mySeasons.length === 1 ? m.mySeasons[0] : undefined
  const canWithdraw = m.canWithdraw && !(one !== undefined && m.withdrawableSeasons.includes(one))
  const canRemove = m.canRemove && !(one !== undefined && m.removableSeasons.includes(one))
  if (!canRemove && !canWithdraw) return null
  const onDisk = onDiskOf(m, downloading)
  const remove = async () => {
    const files =
      onDisk.files === 0
        ? undefined
        : m.movie
          ? 'Its file is deleted, so it can no longer be watched in Jellyfin.'
          : `Its ${plural(onDisk.files, 'episode file')} ${onDisk.files === 1 ? 'is' : 'are'} deleted, so ${onDisk.files === 1 ? 'it' : 'they'} can no longer be watched in Jellyfin.`
    const ok = await confirm({
      title: `Remove ${m.title}?`,
      body: `${files ?? 'Its download stops and it is no longer looked for.'} Only you asked for it, so nobody else loses it. You can ask for it again later.`,
      confirm: 'Remove',
      danger: true,
    })
    if (ok && (await action.run(() => api.removeMedia(m.id, true), 'remove'))) {
      reloadMe()
      navigate('/')
    }
  }
  const withdraw = async () => {
    const ok = await confirm({
      title: `Withdraw your request for ${m.title}?`,
      body: `Someone else wants ${m.movie ? 'it' : 'what you asked for'} too, so it stays in the library for them and nothing is deleted. It stops counting towards your space and leaves For you. You can ask for it again later.`,
      confirm: 'Withdraw',
    })
    if (ok && (await action.run(() => api.withdraw(m.id), 'withdraw'))) {
      reload()
      reloadMe()
    }
  }
  return (
    <>
      {canWithdraw && (
        <button className="button remove-button" disabled={action.busy} onClick={withdraw}>
          <Busy on={action.pending === 'withdraw'} label="Withdrawing…">
            Withdraw
          </Busy>
        </button>
      )}
      {canRemove && (
        <button className="button danger remove-button" disabled={action.busy} onClick={remove}>
          <Busy on={action.pending === 'remove'} label="Removing…">
            Remove
          </Busy>
        </button>
      )}
      {action.error && <span className="error-text">{action.error}</span>}
    </>
  )
}

/** What of a movie or show is on disk: its files, and words for those and its running downloads. */
function onDiskOf(m: MediaDetail, downloading: number) {
  const items = m.movie ? [m.movie] : m.seasons.flatMap((s) => s.episodes)
  const files = items.filter((it) => it.state === 'imported' || (it.state === 'wanted' && it.path)).length
  const fileText = m.movie ? 'its file' : plural(files, 'episode file')
  const text = [files > 0 && fileText, downloading > 0 && plural(downloading, 'running download')].filter(Boolean).join(' and ')
  return { files, text }
}

/** The ways to remove a movie or show: its files, it from the library, or both. */
function RemovePanel(props: { media: MediaDetail; downloading: number; close: () => void; reload: () => void }) {
  const { media: m, downloading, close, reload } = props
  const action = useAction()
  const confirm = useConfirm()
  const what = m.kind === 'movie' ? 'the movie' : 'the show'
  const onDisk = onDiskOf(m, downloading)
  const path = m.movie?.path

  /** Asks before deleting what is on disk; with nothing there, there is nothing to ask. */
  const sure = (andRemove: boolean) => {
    if (!onDisk.text) return Promise.resolve(true)
    const files =
      onDisk.files === 0
        ? `the ${plural(downloading, 'running download')} of ${m.title}`
        : m.movie
          ? `the file of ${m.title}`
          : `${plural(onDisk.files, 'episode file')} of ${m.title}`
    const also = !m.movie && onDisk.files > 0 && downloading > 0 ? (downloading === 1 ? 'Its running download stops too. ' : `Its ${downloading} running downloads stop too. `) : ''
    return confirm({
      title: andRemove ? `Delete ${files} and remove it?` : `Delete ${files}?`,
      body: (
        <>
          {path && (
            <>
              <code>{path}</code>
              <br />
            </>
          )}
          {also}The copies in the download folder go too, so seeding stops.{' '}
          {andRemove ? `${m.title} is removed from unified. ` : ''}This can't be undone.
        </>
      ),
      confirm: andRemove ? 'Delete and remove' : 'Delete files',
      danger: true,
    })
  }

  const deleteFiles = async () => {
    if (!(await sure(false))) return
    if (await action.run(() => api.deleteFiles(m.id), 'files')) {
      close()
      reload()
    }
  }
  const remove = async (withFiles: boolean) => {
    if (withFiles && !(await sure(true))) return
    if (await action.run(() => api.removeMedia(m.id, withFiles), withFiles ? 'all' : 'keep')) navigate('/')
  }

  return (
    <div className="panel remove-panel opens" id="remove-panel" role="region" aria-labelledby="remove-title">
      <h2 id="remove-title">Remove {m.title}</h2>
      <p className="small muted">
        {onDisk.text ? `On disk: ${onDisk.text}.` : 'Nothing of it is on disk yet.'} Deleting files also removes the copies
        in the download folder, so seeding stops.
      </p>
      <ul className="remove-options">
        <li className="remove-option">
          <button className="button danger" disabled={action.busy} onClick={deleteFiles}>
            <Busy on={action.pending === 'files'} label="Deleting…">
              Delete files
            </Busy>
          </button>
          <p>Keep {what} in the library, with nothing wanted, so it isn't downloaded again.</p>
        </li>
        <li className="remove-option">
          <button className="button danger" disabled={action.busy} onClick={() => remove(true)}>
            <Busy on={action.pending === 'all'} label="Deleting…">
              Delete files and remove
            </Busy>
          </button>
          <p>Delete everything on disk and remove {what} from unified.</p>
        </li>
        <li className="remove-option">
          <button className="button" disabled={action.busy} onClick={() => remove(false)}>
            <Busy on={action.pending === 'keep'} label="Removing…">
              Remove, keep files
            </Busy>
          </button>
          <p>Remove {what} from unified and leave its files where they are.</p>
        </li>
      </ul>
      {action.error && <Notice kind="error">{action.error}</Notice>}
      <div>
        <button className="button small" onClick={close} disabled={action.busy}>
          Cancel
        </button>
      </div>
    </div>
  )
}

/** Looks for the missing subtitles of the movie or every episode, in the background. */
function FindSubtitlesButton({ media: m, subs }: { media: MediaDetail; subs: ReturnType<typeof useSubtitleJob> }) {
  const items = m.movie ? [m.movie] : m.seasons.flatMap((s) => s.episodes)
  const lacking = items.filter((it) => (it.subtitles?.missing.length ?? 0) > 0).length
  if (lacking === 0 && !subs.job?.running) return null
  return (
    <button className="button" disabled={subs.busy} onClick={() => subs.start()}>
      {subs.job?.running
        ? 'Finding subtitles…'
        : m.movie
          ? 'Find missing subtitles'
          : `Find missing subtitles (${plural(lacking, 'episode')})`}
    </button>
  )
}

/** A profile as its choice reads: "1080p, falls back to 720p"; "4K HDR: 2160p, falls back to 1080p". */
function profileText(p: Profile): string {
  const [best, ...rest] = p.resolutions
  if (!best) return p.name
  const name = p.name === best ? best : `${p.name}: ${best}`
  return rest.length > 0 ? `${name}, falls back to ${rest.join(', then ')}` : name
}

/** The movie's or show's quality profile, for what it downloads from now on. */
function ProfileSelect({ media: m, profiles: list, reload }: { media: MediaDetail; profiles: Profile[]; reload: () => void }) {
  const action = useAction()
  if (list.length < 2) return null
  const current = list.find((p) => p.id === m.profile) ?? list[0]
  return (
    <div className="profile-select">
      <label>
        <span className="profile-label">Quality</span>
        <select
          value={current.id}
          disabled={action.busy}
          onChange={(e) => action.run(() => api.setProfile(m.id, e.target.value)).then(reload)}
        >
          {list.map((p) => (
            <option key={p.id} value={p.id}>
              {profileText(p)}
            </option>
          ))}
        </select>
      </label>
      <UpgradeButton media={m} reload={reload} />
      {action.error && <span className="error-text">{action.error}</span>}
    </div>
  )
}

/** The movie's ticket, its download or file, and its subtitles. */
function MovieStatus({ item, download }: { item: Item; download?: Progress }) {
  // Members don't see release or file names.
  if (!useMe().admin) {
    return (
      <div className="movie-status">
        <div className="movie-state">
          <ItemStatus item={item} download={item.state === 'downloading' ? download : undefined} />
          <SubtitleChips subtitles={item.subtitles} />
        </div>
      </div>
    )
  }
  return (
    <div className="movie-status">
      <div className="movie-state">
        <ItemStatus item={item} download={item.state === 'downloading' ? download : undefined} />
        <SubtitleChips subtitles={item.subtitles} />
      </div>
      {item.state === 'downloading' && download ? (
        <span className="small muted release-name">{download.name}</span>
      ) : (
        item.path && <code className="path">{item.path}</code>
      )}
    </div>
  )
}
