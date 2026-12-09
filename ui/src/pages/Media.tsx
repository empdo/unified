import { useState } from 'react'
import { api, type Item, type MediaDetail } from '../api'
import { Busy, Notice, Poster, ProgressBar, Spinner, progressText } from '../components'
import { plural } from '../format'
import { useAction, useData } from '../hooks'
import { href, navigate } from '../router'
import { ItemStatus } from '../itemstate'
import { ShowSeasons } from '../seasons'
import { useActiveByMedia } from '../status'
import { MediaHistory } from './History'
import { SubtitleChips, SubtitleProgress, useSubtitleJob } from '../subtitles'
import { UpgradeButton } from '../upgrade'

export default function MediaPage({ id }: { id: number }) {
  const media = useData(() => api.media(id), [id], 5000)
  const [removing, setRemoving] = useState(false)
  const downloads = useActiveByMedia().get(id) ?? []
  const subs = useSubtitleJob(media.data ? id : undefined, media.data?.subtitleJob, media.reload)

  if (media.error && !media.data) return <Notice kind="error">{media.error}</Notice>
  if (!media.data) return <Spinner label="Loading…" />
  const m = media.data

  return (
    <>
      <p>
        <a className="back" href={href('/')}>
          ← Library
        </a>
      </p>
      <section className="hero">
        <Poster src={m.poster} title={m.title} size="lg" />
        <div className="hero-body">
          <div className="eyebrow">{m.kind === 'movie' ? 'Movie' : 'TV show'}</div>
          <h1>
            {m.title} {m.year > 0 && <span className="muted">{m.year}</span>}
          </h1>
          {m.overview && <p className="overview">{m.overview}</p>}
          <ProfileSelect media={m} reload={media.reload} />
          {m.movie && <MovieStatus item={m.movie} />}
          {m.movie && downloads.map((p) => (
            <div className="download-inline" key={p.id}>
              <div className="small muted">{p.name}</div>
              <ProgressBar percent={p.percent} />
              <div className="small muted">{progressText(p)}</div>
            </div>
          ))}
          <div className="actions">
            {m.movie && <MovieWantButton media={media} item={m.movie} />}
            {m.movie && (
              <a className="button" href={href(`/releases?media=${m.id}`)}>
                Browse releases
              </a>
            )}
            {m.movie?.subtitles && (
              <a className="button" href={href(`/subtitles/${m.movie.id}`)}>
                Subtitles
              </a>
            )}
            <FindSubtitlesButton media={m} subs={subs} />
            <button className="button danger" onClick={() => setRemoving(!removing)} aria-expanded={removing}>
              Remove…
            </button>
          </div>
          <SubtitleProgress job={subs.job} message={subs.message} error={subs.error} />
          {removing && <RemovePanel media={m} downloading={downloads.length} close={() => setRemoving(false)} reload={media.reload} />}
        </div>
      </section>
      {m.kind === 'show' && (
        <section className="media-seasons">
          <ShowSeasons
            media={m}
            downloads={downloads}
            reload={media.reload}
            findSubtitles={(season) => subs.start({ season })}
            subtitlesBusy={subs.busy}
          />
        </section>
      )}
      <MediaHistory media={m.id} />
    </>
  )
}

/** The ways to remove a movie or show: its files, it from the library, or both. */
function RemovePanel(props: { media: MediaDetail; downloading: number; close: () => void; reload: () => void }) {
  const { media: m, downloading, close, reload } = props
  const action = useAction()
  const items = m.movie ? [m.movie] : m.seasons.flatMap((s) => s.episodes)
  const files = items.filter((it) => it.state === 'imported').length
  const what = m.kind === 'movie' ? 'the movie' : 'the show'

  const onDisk = [
    files > 0 && (m.movie ? 'its file' : plural(files, 'episode file')),
    downloading > 0 && plural(downloading, 'running download'),
  ]
    .filter(Boolean)
    .join(' and ')

  const deleteFiles = async () => {
    if (await action.run(() => api.deleteFiles(m.id), 'files')) {
      close()
      reload()
    }
  }
  const remove = async (withFiles: boolean) => {
    if (await action.run(() => api.removeMedia(m.id, withFiles), withFiles ? 'all' : 'keep')) navigate('/')
  }

  return (
    <div className="remove-panel" role="region" aria-label={`Remove ${m.title}`}>
      <h3>Remove {m.title}</h3>
      <p className="small muted">
        {onDisk ? `On disk: ${onDisk}.` : 'Nothing of it is on disk yet.'} Deleting files also removes the copies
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

/** The movie's or show's quality profile, for what it downloads from now on. */
function ProfileSelect({ media: m, reload }: { media: MediaDetail; reload: () => void }) {
  const profiles = useData(api.profiles, [])
  const action = useAction()
  const list = profiles.data ?? []
  if (list.length < 2) return null
  const current = list.find((p) => p.id === m.profile) ?? list[0]
  return (
    <div className="profile-select">
      <label>
        <span className="small muted">Quality</span>{' '}
        <select
          value={current.id}
          disabled={action.busy}
          onChange={(e) => action.run(() => api.setProfile(m.id, e.target.value)).then(reload)}
        >
          {list.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name === p.resolutions.join(', ') ? p.name : `${p.name} (${p.resolutions.join(', ')})`}
            </option>
          ))}
        </select>
      </label>
      <UpgradeButton media={m} reload={reload} />
      {action.error && <span className="error-text">{action.error}</span>}
    </div>
  )
}

function MovieStatus({ item }: { item: Item }) {
  return (
    <div className="movie-status">
      <ItemStatus item={item} />
      <SubtitleChips subtitles={item.subtitles} />
      {item.path && <code className="path">{item.path}</code>}
    </div>
  )
}

function MovieWantButton({ media, item }: { media: { reload: () => void }; item: Item }) {
  const action = useAction()
  if (item.state !== 'ignored' && item.state !== 'wanted') return null
  const want = item.state === 'ignored'
  return (
    <button
      className={want ? 'button primary' : 'button'}
      disabled={action.busy}
      onClick={() => action.run(() => api.wantItem(item.id, want)).then(media.reload)}
    >
      <Busy on={action.busy}>{want ? 'Download' : item.path ? 'Keep this file' : 'Stop wanting'}</Busy>
    </button>
  )
}
