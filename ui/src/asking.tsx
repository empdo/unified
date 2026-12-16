import { useEffect, useRef, useState, type CSSProperties, type FormEvent } from 'react'
import { Plus } from 'lucide-react'
import { api, type Kind, type ShowSeasons } from './api'
import { Busy, Notice, Spinner } from './components'
import { bytes, num, plural } from './format'
import { useAction } from './hooks'
import { outOfSpace, useMe, useMeReload } from './me'
import { navigate } from './router'

/**
 * How much space what this person asked for takes, against their limit: an
 * ink meter that fills as it shows and turns torn red once full. Without a
 * limit, a plain line; for admins and the owner, nothing.
 */
export function SpaceMeter() {
  const me = useMe()
  const space = me.space
  if (!space || me.admin) return null
  if (space.limit === 0) {
    return space.used > 0 ? <p className="small muted space-plain">What you asked for takes {bytes(space.used)}.</p> : null
  }
  const share = Math.min(1, space.used / space.limit)
  const full = space.used >= space.limit
  return (
    <div className={full ? 'space space-full' : 'space'}>
      <div className="space-head">
        <span className="label">Your space</span>
        <span className="num">
          {bytes(space.used)} of {bytes(space.limit)}
        </span>
      </div>
      <div
        className="space-meter"
        role="meter"
        aria-label="Your space used"
        aria-valuemin={0}
        aria-valuemax={space.limit}
        aria-valuenow={space.used}
        aria-valuetext={`${bytes(space.used)} of ${bytes(space.limit)}`}
      >
        <span style={{ '--s': share } as CSSProperties} />
      </div>
      <p className="small muted">
        {full ? 'Full.' : `${bytes(space.limit - space.used)} left.`} Everything you asked for counts, also what others want
        too, until you withdraw from it.
      </p>
    </div>
  )
}

/** Says, for a member out of space, why nothing more comes and what to do. */
export function OutOfSpace() {
  const me = useMe()
  if (me.admin || !outOfSpace(me)) return null
  return (
    <Notice kind="warn">
      You're out of space. Nothing more is downloaded for you, and you can't ask for anything new, until you remove
      something only you asked for, or withdraw from something others want too.
    </Notice>
  )
}

const fullTitle = 'Make room first: remove or withdraw from something you asked for'

/**
 * For a member, a movie or show from TMDB to ask for: a movie at once, a
 * show by choosing its seasons. Once asked, its page opens.
 */
export function AskFor({ kind, tmdbId, title, small }: { kind: Kind; tmdbId: number; title: string; small?: boolean }) {
  const action = useAction()
  const reloadMe = useMeReload()
  const full = outOfSpace(useMe())
  const [picking, setPicking] = useState(false)
  const done = (id: number) => {
    reloadMe()
    navigate(`/media/${id}`)
  }
  const get = () => {
    if (kind === 'show') setPicking(true)
    else action.run(async () => done((await api.askFor('movie', tmdbId)).id))
  }
  return (
    <>
      <button
        type="button"
        className={small ? 'button ink small' : 'button ink'}
        onClick={get}
        disabled={action.busy || full}
        title={full ? fullTitle : undefined}
        aria-label={kind === 'show' ? `Choose seasons of ${title} to get` : `Get ${title}`}
      >
        <Plus size={16} aria-hidden="true" />
        <Busy on={action.busy} label="Asking…">
          {kind === 'show' ? 'Choose seasons' : 'Get it'}
        </Busy>
      </button>
      {action.error && <span className="error-text">{action.error}</span>}
      {picking && (
        <SeasonPicker
          tmdbId={tmdbId}
          title={title}
          onClose={(id) => {
            setPicking(false)
            if (id) done(id)
          }}
        />
      )}
    </>
  )
}

/** Whether a season of a show is wanted or in the library already, by anyone. */
function taken(show: ShowSeasons, season: number): boolean {
  const st = show.mediaInfo?.seasons.find((s) => s.seasonNumber === season)?.status ?? 1
  return st !== 1
}

/**
 * Asks which seasons of a show to get, in the confirm dialog's sheet: all
 * that nobody asked for yet, to start with. onClose gets the show's id in
 * the library once asked.
 */
export function SeasonPicker({ tmdbId, title, onClose }: { tmdbId: number; title: string; onClose: (id?: number) => void }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [show, setShow] = useState<ShowSeasons>()
  const [loadError, setLoadError] = useState<string>()
  const [chosen, setChosen] = useState<Set<number>>(new Set())
  const action = useAction()

  useEffect(() => {
    dialog.current?.showModal()
    api.showSeasons(tmdbId).then(
      (s) => {
        setShow(s)
        setChosen(new Set(s.seasons.filter((sn) => sn.seasonNumber > 0 && !taken(s, sn.seasonNumber)).map((sn) => sn.seasonNumber)))
      },
      (e: Error) => setLoadError(e.message),
    )
  }, [tmdbId])

  const close = (id?: number) => {
    dialog.current?.close()
    onClose(id)
  }
  const toggle = (n: number) =>
    setChosen((c) => {
      const next = new Set(c)
      if (next.has(n)) next.delete(n)
      else next.add(n)
      return next
    })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    let id = 0
    action
      .run(async () => {
        id = (await api.askFor('show', tmdbId, [...chosen].sort((a, b) => a - b))).id
      })
      .then((ok) => ok && close(id))
  }

  // unified leaves specials out of the library.
  const seasons = show?.seasons.filter((sn) => sn.seasonNumber > 0) ?? []
  const today = new Date().toISOString().slice(0, 10)
  const n = chosen.size
  return (
    <dialog
      ref={dialog}
      className="confirm pick-seasons"
      aria-labelledby={`pick-${tmdbId}`}
      onCancel={(e) => {
        e.preventDefault()
        close()
      }}
      onClick={(e) => {
        if (e.target === e.currentTarget) close()
      }}
    >
      <form onSubmit={submit}>
        <h2 id={`pick-${tmdbId}`}>Which seasons of {title}?</h2>
        <p>What you choose is downloaded for you to watch in Jellyfin, and counts towards your space.</p>
        {loadError && <Notice kind="error">{loadError}</Notice>}
        {!show && !loadError && <Spinner label="Looking up its seasons…" />}
        {show && (
          <ul className="pick-list stagger">
            {seasons.map((sn) => {
              const already = taken(show, sn.seasonNumber)
              const upcoming = !sn.airDate || sn.airDate > today
              return (
                <li key={sn.seasonNumber}>
                  <label className={already ? 'pick pick-done' : 'pick'}>
                    <input
                      type="checkbox"
                      checked={already || chosen.has(sn.seasonNumber)}
                      disabled={already}
                      onChange={() => toggle(sn.seasonNumber)}
                    />
                    <span className="pick-name">{sn.name || `Season ${sn.seasonNumber}`}</span>
                    <span className="small muted">
                      {already ? 'Already asked for' : upcoming ? 'Not out yet' : plural(sn.episodeCount, 'episode')}
                    </span>
                  </label>
                </li>
              )
            })}
          </ul>
        )}
        {show && seasons.length > 0 && seasons.every((sn) => taken(show, sn.seasonNumber)) && (
          <p>Every season has been asked for already. New episodes are downloaded as they come out.</p>
        )}
        {action.error && <p className="error-text">{action.error}</p>}
        <div className="actions">
          <button type="button" className="button" autoFocus onClick={() => close()}>
            Cancel
          </button>
          <button type="submit" className="button ink" disabled={n === 0 || action.busy}>
            <Busy on={action.busy} label="Asking…">
              {n === 0 ? 'Get seasons' : n === 1 ? `Get season ${[...chosen][0]}` : `Get ${num(n)} seasons`}
            </Busy>
          </button>
        </div>
      </form>
    </dialog>
  )
}
