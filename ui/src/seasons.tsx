import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { Ellipsis } from 'lucide-react'
import { api, type Item, type MediaDetail, type Progress } from './api'
import { Busy, Notice } from './components'
import { useConfirm } from './confirm'
import { airDate, episodeCode, num, plural } from './format'
import { ItemStatus } from './itemstate'
import { useAction } from './hooks'
import { outOfSpace, useMe, useMeReload } from './me'
import { href, navigate } from './router'
import { SubtitleChips } from './subtitles'
import { useUpgrade } from './upgrade'

type Season = MediaDetail['seasons'][number]

const seasonName = (n: number) => (n === 0 ? 'Specials' : `Season ${n}`)

/** The season to open first: the latest one with anything wanted, else the latest regular one. */
function defaultSeason(seasons: Season[]): Season {
  const regular = seasons.filter((s) => s.number > 0)
  const active = regular.filter((s) => s.episodes.some((e) => e.state !== 'ignored'))
  return active.at(-1) ?? regular.at(-1) ?? seasons[0]
}

/**
 * Where TMDB's numbering of a season differs from the library's (TheTVDB's),
 * said once: "TMDB counts these as S01E29–S01E38".
 */
function tmdbNote(episodes: Item[]): string | undefined {
  const codes = episodes.flatMap((e) => (e.tmdb ? [e.tmdb] : []))
  if (codes.length === 0) return undefined
  const range = codes.length === 1 ? codes[0] : `${codes[0]}–${codes.at(-1)}`
  if (codes.length === episodes.length) return `TMDB counts ${codes.length === 1 ? 'it' : 'these'} as ${range}`
  return `TMDB counts ${codes.length} of these as ${range}`
}

/** Season buttons plus the chosen season's episodes. */
export function ShowSeasons(props: {
  media: MediaDetail
  downloads: Progress[]
  reload: () => void
  findSubtitles?: (season: number) => void
  subtitlesBusy?: boolean
}) {
  const { media, downloads, reload, findSubtitles, subtitlesBusy } = props
  const [picked, setPicked] = useState<number>()
  // A member's own seasons are marked, and the page opens on their latest.
  const mine = useMe().admin ? [] : media.mySeasons
  if (media.seasons.length === 0) return <p className="muted">TMDB lists no episodes for this show yet.</p>
  const current =
    media.seasons.find((s) => s.number === picked) ??
    media.seasons.find((s) => s.number === mine.at(-1)) ??
    defaultSeason(media.seasons)

  // Many seasons go by number alone, after one label, so they fit on a line or two.
  const compact = media.seasons.length > 6
  return (
    <>
      {media.seasons.length > 1 && (
        <div className={compact ? 'pills season-pills compact' : 'pills season-pills'} role="group" aria-label="Season">
          {compact && (
            <span className="label season-pills-label" aria-hidden="true">
              Season
            </span>
          )}
          {media.seasons.map((s) => (
            <button
              key={s.number}
              type="button"
              className={mine.includes(s.number) ? 'pill pill-mine' : 'pill'}
              aria-pressed={s.number === current.number}
              aria-label={
                mine.includes(s.number)
                  ? `${seasonName(s.number)}, which you asked for`
                  : compact
                    ? seasonName(s.number)
                    : undefined
              }
              title={mine.includes(s.number) ? 'You asked for this season' : undefined}
              onClick={() => setPicked(s.number)}
            >
              {compact && s.number > 0 ? s.number : seasonName(s.number)}
            </button>
          ))}
        </div>
      )}
      <SeasonPanel
        key={current.number}
        media={media}
        season={current}
        downloads={downloads}
        reload={reload}
        findSubtitles={findSubtitles}
        subtitlesBusy={subtitlesBusy}
      />
    </>
  )
}

function SeasonPanel(props: {
  media: MediaDetail
  season: Season
  downloads: Progress[]
  reload: () => void
  findSubtitles?: (season: number) => void
  subtitlesBusy?: boolean
}) {
  const { media, season, downloads, reload, findSubtitles, subtitlesBusy } = props
  const member = !useMe().admin
  const lackingSubs = season.episodes.filter((e) => (e.subtitles?.missing.length ?? 0) > 0).length
  const action = useAction()
  const confirm = useConfirm()
  const upgrade = useUpgrade(media, reload, season.number)
  const count = (state: string) => season.episodes.filter((e) => e.state === state).length
  const total = season.episodes.length
  const imported = count('imported')
  const downloading = count('downloading')
  const wanted = count('wanted')
  const ignored = count('ignored')
  const name = seasonName(season.number)
  const numbering = tmdbNote(season.episodes)

  const summary =
    total > 0 && imported === total
      ? total === 1
        ? 'The episode is in your library'
        : `All ${plural(total, 'episode')} in your library`
      : [
          `${num(imported)} of ${plural(total, 'episode')} in library`,
          downloading > 0 && `${num(downloading)} downloading`,
          wanted > 0 && `${num(wanted)} wanted`,
        ]
          .filter(Boolean)
          .join(' · ')

  const setSeason = (want: boolean) =>
    action.run(() => api.wantSeason(media.id, season.number, want), want ? 'want' : 'stop').then(reload)
  const setEpisode = (e: Item, want: boolean) => action.run(() => api.wantItem(e.id, want), `ep${e.id}`).then(reload)
  const doing = (key: string) => action.pending === key

  const onDisk = imported + downloading
  const deleteSeason = async () => {
    const what = [imported > 0 && plural(imported, 'episode file'), downloading > 0 && plural(downloading, 'download')]
      .filter(Boolean)
      .join(' and ')
    const ok = await confirm({
      title: `Delete ${what} of ${name}?`,
      body: `The episodes won't be downloaded again unless you ask for them. This can't be undone.`,
      confirm: 'Delete files',
      danger: true,
    })
    if (ok) action.run(() => api.deleteSeasonFiles(media.id, season.number), 'delete').then(reload)
  }
  const cancelSeason = async () => {
    const rest = wanted > 0 ? ` and stop wanting its other ${plural(wanted, 'missing episode')}` : ''
    const ok = await confirm({
      title: `Cancel the ${plural(downloading, 'download')} of ${name}?`,
      body: `This stops ${downloading === 1 ? 'it' : 'them'}${rest}. What was downloaded so far is deleted; episodes in your library stay.`,
      confirm: 'Cancel downloads',
      cancel: 'Keep downloading',
      danger: true,
    })
    if (ok) action.run(() => api.cancelSeason(media.id, season.number), 'cancel').then(reload)
  }
  const deleteEpisode = async (e: Item) => {
    const code = episodeCode(e.season, e.episode)
    const cancel = e.state === 'downloading'
    const ok = await confirm({
      title: cancel ? `Stop downloading ${code}?` : `Delete the file of ${code}?`,
      body: cancel
        ? `What was downloaded so far is deleted. It won't be downloaded again unless you ask for it.`
        : `${e.path ? e.path + '. ' : ''}It won't be downloaded again unless you ask for it. This can't be undone.`,
      confirm: cancel ? 'Stop downloading' : 'Delete file',
      cancel: cancel ? 'Keep downloading' : undefined,
      danger: true,
    })
    if (ok) action.run(() => api.deleteItemFiles(e.id), `ep${e.id}`).then(reload)
  }

  const more: ReactNode[] = []
  if (!member && upgrade.count > 0) {
    more.push(
      <button key="upgrade" type="button" onClick={upgrade.go}>
        {upgrade.label}
      </button>,
    )
  }
  if (findSubtitles && lackingSubs > 0) {
    more.push(
      <button key="subs" type="button" disabled={subtitlesBusy} onClick={() => findSubtitles(season.number)}>
        Find subtitles for {plural(lackingSubs, 'episode')}
      </button>,
    )
  }
  if (!member && downloading > 0) {
    more.push(
      <button key="cancel" type="button" className="danger" onClick={cancelSeason}>
        Cancel downloads
      </button>,
    )
  }
  if (!member && onDisk > 0) {
    more.push(
      <button key="delete" type="button" className="danger" onClick={deleteSeason}>
        Delete season files
      </button>,
    )
  }
  const menuBusy = ['cancel', 'delete'].some(doing) || upgrade.busy

  return (
    <div className="season">
      <div className="season-head">
        <div className="season-title">
          <h2>{name}</h2>
          <p className="season-summary">{summary}</p>
          {member && <p className="season-whose">{whose(media, season)}</p>}
          {numbering && <p className="season-numbering">{numbering}</p>}
        </div>
        <div className="season-actions">
          {member ? (
            <MemberSeasonActions media={media} season={season} ignored={ignored} reload={reload} />
          ) : (
            <>
              {ignored > 0 && (
                <button className="ticket" disabled={action.busy} aria-busy={doing('want')} onClick={() => setSeason(true)}>
                  <span className="ticket-stub" aria-hidden="true">
                    {season.number === 0 ? 'SP' : `S${String(season.number).padStart(2, '0')}`}
                  </span>
                  <span className="ticket-main">
                    <Busy on={doing('want')} label="Booking…">
                      Download whole season
                    </Busy>
                  </span>
                </button>
              )}
              {wanted > 0 && downloading === 0 && (
                <button className="button" disabled={action.busy} aria-busy={doing('stop')} onClick={() => setSeason(false)}>
                  <Busy on={doing('stop')}>Stop wanting season</Busy>
                </button>
              )}
              <a className="button" href={href(`/releases?media=${media.id}&season=${season.number}`)}>
                Season releases
              </a>
            </>
          )}
          {more.length > 0 && (
            <MoreMenu label={`More for ${name}`} text="More" busy={menuBusy}>
              {more}
            </MoreMenu>
          )}
        </div>
      </div>
      {(action.error || upgrade.error) && <Notice kind="error">{action.error ?? upgrade.error}</Notice>}
      <ul className="episodes stagger">
        {season.episodes.map((e) => {
          const code = episodeCode(e.season, e.episode)
          const date = airDate(e.airDate) || 'Date not announced'
          return (
            <li key={e.id} className="episode">
              <span className="ep-code" title={e.tmdb ? `${e.tmdb} on TMDB` : undefined}>
                {code}
              </span>
              <span className="ep-title">
                <span className="ep-name">{e.title || <span className="muted">Title not announced</span>}</span>
                <span className="ep-when" aria-hidden="true">
                  {date}
                </span>
              </span>
              <span className="ep-date">{date}</span>
              <span className="ep-status">
                <ItemStatus item={e} download={downloads.find((p) => p.id === e.downloadId)} />
                <SubtitleChips subtitles={e.subtitles} />
              </span>
              <span className="ep-actions">
                {member ? (
                  e.subtitles && (
                    <a className="button quiet small" href={href(`/subtitles/${e.id}`)}>
                      Subtitles
                    </a>
                  )
                ) : (
                  <>
                    {e.state === 'ignored' && (
                      <button className="button quiet small" disabled={action.busy} onClick={() => setEpisode(e, true)}>
                        <Busy on={doing(`ep${e.id}`)}>Download</Busy>
                      </button>
                    )}
                    {e.state === 'wanted' && (
                      <button className="button quiet small" disabled={action.busy} onClick={() => setEpisode(e, false)}>
                        <Busy on={doing(`ep${e.id}`)}>{e.path ? 'Keep this file' : 'Stop wanting'}</Busy>
                      </button>
                    )}
                    <MoreMenu label={`More for ${code}`} busy={(e.state === 'imported' || e.state === 'downloading') && doing(`ep${e.id}`)}>
                      <a href={href(`/releases?media=${media.id}&season=${e.season}&episode=${e.episode}`)}>Releases</a>
                      {e.subtitles && <a href={href(`/subtitles/${e.id}`)}>Subtitles</a>}
                      {(e.state === 'imported' || e.state === 'downloading') && (
                        <button type="button" className="danger" disabled={action.busy} onClick={() => deleteEpisode(e)}>
                          {e.state === 'downloading' ? 'Stop downloading' : 'Delete file'}
                        </button>
                      )}
                    </MoreMenu>
                  </>
                )}
              </span>
            </li>
          )
        })}
      </ul>
    </div>
  )
}

/** Whose a season is, for a member: theirs, theirs and others', or someone else's. */
function whose(media: MediaDetail, season: Season): string {
  const n = season.number
  if (media.withdrawableSeasons.includes(n)) return 'You and someone else asked for this season.'
  if (media.mySeasons.includes(n)) return 'You asked for this season, and nobody else has.'
  if (season.episodes.some((e) => e.state !== 'ignored' || e.path)) return 'Someone else asked for this season.'
  return 'Nobody has asked for this season yet.'
}

/**
 * What a member may do with a season: ask for it, or for the rest of it;
 * remove it, files and all, when only they asked for it; withdraw from it
 * when someone else wants it too, which deletes nothing. Each says first
 * what will happen.
 */
function MemberSeasonActions(props: { media: MediaDetail; season: Season; ignored: number; reload: () => void }) {
  const { media, season, ignored, reload } = props
  const me = useMe()
  const reloadMe = useMeReload()
  const action = useAction()
  const confirm = useConfirm()
  const n = season.number
  const name = seasonName(n)
  const full = outOfSpace(me)
  const has = season.episodes.some((e) => e.state !== 'ignored' || e.path)
  const files = season.episodes.filter((e) => e.state === 'imported' || e.path).length
  const done = () => {
    reload()
    reloadMe()
  }

  const ask = () => action.run(() => api.wantSeason(media.id, n, true), 'ask').then((ok) => ok && done())
  const remove = async () => {
    const ok = await confirm({
      title: `Remove ${name} of ${media.title}?`,
      body:
        files > 0
          ? `Its ${plural(files, 'episode file')} ${files === 1 ? 'is' : 'are'} deleted, so ${files === 1 ? 'it' : 'they'} can no longer be watched in Jellyfin, and nothing more of it is downloaded. Only you asked for it, so nobody else loses it. You can ask for it again later.`
          : 'Its downloads stop and it is no longer looked for. Only you asked for it. You can ask for it again later.',
      confirm: `Remove ${name}`,
      danger: true,
    })
    if (!ok) return
    // With nothing else of it left, the show goes from the library.
    const last = !media.seasons.some((s) => s.number !== n && s.episodes.some((e) => e.state !== 'ignored' || e.path))
    if (await action.run(() => api.removeSeason(media.id, n), 'remove')) {
      reloadMe()
      if (last) navigate('/')
      else reload()
    }
  }
  const withdraw = async () => {
    const ok = await confirm({
      title: `Withdraw your request for ${name}?`,
      body: `Someone else wants ${name} of ${media.title} too, so it stays in the library for them and nothing is deleted. It stops counting towards your space. You can ask for it again later.`,
      confirm: 'Withdraw',
    })
    if (ok && (await action.run(() => api.withdrawSeason(media.id, n), 'withdraw'))) done()
  }

  return (
    <>
      {ignored > 0 && (
        <button
          className="ticket"
          disabled={action.busy || full}
          title={full ? 'Make room first: remove or withdraw from something you asked for' : undefined}
          aria-busy={action.pending === 'ask'}
          onClick={ask}
        >
          <span className="ticket-stub" aria-hidden="true">
            {n === 0 ? 'SP' : `S${String(n).padStart(2, '0')}`}
          </span>
          <span className="ticket-main">
            <Busy on={action.pending === 'ask'} label="Asking…">
              {has ? 'Ask for the rest' : 'Ask for this season'}
            </Busy>
          </span>
        </button>
      )}
      {media.withdrawableSeasons.includes(n) && (
        <button className="button" disabled={action.busy} onClick={withdraw}>
          <Busy on={action.pending === 'withdraw'} label="Withdrawing…">
            Withdraw
          </Busy>
        </button>
      )}
      {media.removableSeasons.includes(n) && (
        <button className="button danger" disabled={action.busy} onClick={remove}>
          <Busy on={action.pending === 'remove'} label="Removing…">
            Remove season
          </Busy>
        </button>
      )}
      {action.error && <span className="error-text season-error">{action.error}</span>}
    </>
  )
}

/**
 * A button that opens a short list of less used actions under it. It closes
 * on Escape (focus goes back to the button), a click outside, tabbing away,
 * or once an action is picked. Opened from the keyboard, the first action has
 * the focus, and arrow keys move between them.
 */
export function MoreMenu(props: { label: string; text?: string; busy?: boolean; children: ReactNode }) {
  const { label, text, busy, children } = props
  const [open, setOpen] = useState(false)
  // How far to move the list right so it stays on the screen.
  const [shift, setShift] = useState(0)
  const root = useRef<HTMLDivElement>(null)
  const button = useRef<HTMLButtonElement>(null)
  const list = useRef<HTMLDivElement>(null)
  const id = useId()

  const items = () => [...(list.current?.querySelectorAll<HTMLElement>('a, button:not(:disabled)') ?? [])]

  useEffect(() => {
    if (!open) return
    const onDown = (e: PointerEvent) => {
      if (!root.current?.contains(e.target as Node)) setOpen(false)
    }
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key !== 'Escape') return
      setOpen(false)
      button.current?.focus()
    }
    document.addEventListener('pointerdown', onDown)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('pointerdown', onDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [open])

  // It hangs from the button's right edge, unless that runs off the screen.
  useLayoutEffect(() => {
    if (!open) {
      setShift(0)
      return
    }
    const r = list.current?.getBoundingClientRect()
    if (r && r.left < 8) setShift(8 - r.left)
  }, [open])

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp' && e.key !== 'Home' && e.key !== 'End') return
    const all = items()
    if (all.length === 0) return
    e.preventDefault()
    const at = all.indexOf(document.activeElement as HTMLElement)
    const next =
      e.key === 'Home' ? 0 : e.key === 'End' ? all.length - 1 : e.key === 'ArrowDown' ? (at + 1) % all.length : (at - 1 + all.length) % all.length
    all[next].focus()
  }

  /** Opens it; from the keyboard, with the first action focused. */
  const show = (focusFirst: boolean) => {
    setOpen(true)
    if (focusFirst) requestAnimationFrame(() => items()[0]?.focus())
  }

  return (
    <div
      className="more"
      ref={root}
      onKeyDown={open ? onKeyDown : undefined}
      onBlur={(e) => {
        // Tabbing out closes it; a click elsewhere is handled above.
        if (e.relatedTarget && !root.current?.contains(e.relatedTarget as Node)) setOpen(false)
      }}
    >
      <button
        ref={button}
        type="button"
        className={text ? 'button more-button' : 'button quiet small more-button'}
        aria-expanded={open}
        aria-controls={id}
        aria-label={label}
        onClick={(e) => (open ? setOpen(false) : show(e.detail === 0))}
        onKeyDown={(e) => {
          if (e.key === 'ArrowDown' && !open) {
            e.preventDefault()
            show(true)
          }
        }}
      >
        {busy ? <span className="spinner spinner-inline" aria-hidden="true" /> : <Ellipsis size={18} aria-hidden="true" />}
        {text}
      </button>
      <div
        ref={list}
        id={id}
        className="more-list"
        style={shift ? { transform: `translateX(${shift}px)` } : undefined}
        hidden={!open}
        onClick={(e) => {
          if (!(e.target as Element).closest('a, button')) return
          // Back on the button, so a dialog the action opens returns the focus there.
          setOpen(false)
          button.current?.focus()
        }}
      >
        {children}
      </div>
    </div>
  )
}
