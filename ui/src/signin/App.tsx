import { useCallback, useEffect, useRef, useState, type CSSProperties, type FormEvent } from 'react'
import { ArrowLeft, Layers, LogOut, Plus, Search, Trash2, UserRound, X } from 'lucide-react'
import { Busy, Notice, Poster, Spinner, StateBadge } from '../components'
import { ConfirmProvider, useConfirm } from '../confirm'
import { bytes, num, plural } from '../format'
import { useAction, useData } from '../hooks'
import { EASE_OUT, reducedMotion, useEntrance, useOnChange } from '../motion'
import { api, ApiError, isAdmin, posterURL, type Me, type Person, type SignInOptions, type Progress, type SearchResult, type Season, type ShowDetails, type Space, type Title } from './api'

/**
 * The requests page: for people who watch through Jellyfin and want
 * something to watch. They sign in with Jellyfin, search, ask for a movie or
 * show, follow it while it downloads, and remove what they asked for.
 */
export default function RequestsApp() {
  // undefined while asking who is signed in; null when nobody is.
  const [me, setMe] = useState<Me | null>()
  const [off, setOff] = useState<string>()
  const [options, setOptions] = useState<SignInOptions>()

  useEffect(() => {
    api.me().then(setMe, (e: ApiError) => {
      if (e.status === 404) setOff(e.message)
      setMe(null)
    })
    api.signInOptions().then(setOptions)
  }, [])

  // Where this page is the way in to all of unified, Jellyfin's admins go
  // on to it once signed in.
  const front = !!options?.front
  const signedIn = useCallback(
    (me: Me) => {
      if (front && isAdmin(me)) window.location.href = '../'
      else setMe(me)
    },
    [front],
  )

  const signOut = async () => {
    await api.signOut().catch(() => undefined)
    setMe(null)
  }

  return (
    <ConfirmProvider>
      <header className="masthead req-masthead">
        <div className="masthead-top">
          <a className="brand" href="./">
            unified
          </a>
          <span className="dateline">Requests</span>
          {me && (
            <div className="req-who">
              <span className="muted small">{me.displayName}</span>
              {front && isAdmin(me) && (
                <a className="button quiet small" href="../">
                  Open unified
                </a>
              )}
              <button type="button" className="button quiet small" onClick={signOut}>
                <LogOut size={16} aria-hidden="true" />
                Sign out
              </button>
            </div>
          )}
        </div>
      </header>
      <main className="req" key={me ? 'home' : me === null ? 'signin' : 'wait'}>
        {off ? (
          <div className="empty">
            <h2>Requests aren't set up here yet</h2>
            <p>Ask whoever runs this server to connect it to Jellyfin. Then you can sign in with your Jellyfin account.</p>
          </div>
        ) : me === undefined || !options ? (
          <Spinner label="Loading…" />
        ) : me === null ? (
          <SignIn onSignedIn={signedIn} options={options} />
        ) : (
          <Home onSignedOut={() => setMe(null)} />
        )}
      </main>
    </ConfirmProvider>
  )
}

function SignIn({ onSignedIn, options }: { onSignedIn: (me: Me) => void; options: SignInOptions }) {
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const action = useAction()
  const qc = useAction()
  const [code, setCode] = useState<{ code: string; secret: string }>()
  const [qcError, setQcError] = useState<string>()
  // Who Jellyfin shows on its login screen, to pick from as there; without
  // them (or for someone not shown), a name is typed instead.
  const people = useData(api.people, [])
  const [picked, setPicked] = useState<Person | 'other'>()
  const entering = useEntrance(!people.loading)

  const pick = (p: Person | 'other' | undefined) => {
    setPicked(p)
    setPassword('')
    setName(p && p !== 'other' ? p.name : '')
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    action.run(async () => onSignedIn(await api.signIn(name, password)))
  }
  const list = people.data ?? []
  const choosing = list.length > 0 && picked === undefined

  const startQuickConnect = () =>
    qc.run(async () => {
      setQcError(undefined)
      setCode(await api.quickConnect())
    })

  // Asks every two seconds whether the code was entered in Jellyfin, for as
  // long as Jellyfin keeps a code (ten minutes).
  useEffect(() => {
    if (!code) return
    let stopped = false
    const until = Date.now() + 10 * 60_000
    const ask = async () => {
      while (!stopped && Date.now() < until) {
        try {
          const me = await api.quickConnectDone(code.secret)
          if (!stopped) onSignedIn(me)
          return
        } catch (e) {
          if ((e as ApiError).status !== 403) {
            if (!stopped) setQcError((e as Error).message)
            return
          }
        }
        await new Promise((r) => setTimeout(r, 2000))
      }
      if (!stopped) {
        setCode(undefined)
        setQcError('The code ran out. Get a new one to try again.')
      }
    }
    ask()
    return () => {
      stopped = true
    }
  }, [code, onSignedIn])

  const person = picked && picked !== 'other' ? picked : undefined
  if (people.loading) return <Spinner label="Loading…" />
  return (
    <div className="req-signin" data-enter={entering || undefined}>
      <div className="enter">
        <h1>{choosing ? "Who's watching?" : 'Sign in'}</h1>
        <p className="muted">
          {choosing
            ? 'Pick yourself, then enter your Jellyfin password.'
            : person
              ? 'Enter the password you use in Jellyfin.'
              : 'Use your Jellyfin account: the same name and password you watch with.'}
        </p>
      </div>
      {choosing ? (
        <ul className="req-people enter-each" aria-label="People on this Jellyfin">
          {list.map((p) => (
            <li key={p.id}>
              <button type="button" className="req-person" onClick={() => pick(p)}>
                <Avatar person={p} />
                <span className="req-person-name">{p.name}</span>
              </button>
            </li>
          ))}
          <li>
            <button type="button" className="req-person" onClick={() => pick('other')}>
              <span className="req-avatar req-avatar-empty" aria-hidden="true">
                <UserRound size={34} strokeWidth={1.75} />
              </span>
              <span className="req-person-name muted">Someone else</span>
            </button>
          </li>
        </ul>
      ) : (
        <form className="panel enter req-signin-form" onSubmit={submit} key={person?.id ?? 'other'}>
          {list.length > 0 && (
            <button type="button" className="button quiet small req-back" onClick={() => pick(undefined)}>
              <ArrowLeft size={16} aria-hidden="true" />
              {person ? 'Not you?' : 'Back'}
            </button>
          )}
          {person ? (
            <div className="req-picked">
              <Avatar person={person} />
              <h2>{person.name}</h2>
            </div>
          ) : (
            <label className="field">
              <span className="field-label">Name</span>
              <input value={name} onChange={(e) => setName(e.target.value)} autoComplete="username" autoCapitalize="none" autoFocus required />
            </label>
          )}
          <label className="field">
            <span className="field-label">Password</span>
            <input
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              autoComplete="current-password"
              autoFocus={!!person}
            />
          </label>
          {action.error && <p className="error-text">{action.error}</p>}
          <button className="button primary" disabled={action.busy}>
            <Busy on={action.busy} label="Signing in…">
              Sign in
            </Busy>
          </button>
        </form>
      )}
      {options.oidc && (
        <div className="panel enter req-qc">
          <h2>Sign in to Jellyfin with single sign-on?</h2>
          <p className="muted">Sign in here the same way, with the account you use for it.</p>
          <a className="button" href="../auth/login">
            Use single sign-on
          </a>
        </div>
      )}
      <div className="panel enter req-qc">
        {code ? (
          <>
            <h2>Enter this code in Jellyfin</h2>
            <p className="req-code" aria-label={`Code ${code.code.split('').join(' ')}`}>
              {code.code}
            </p>
            <p className="muted">
              In Jellyfin on your phone, TV or computer, open your profile, then Quick Connect, and type in the code. This page signs
              you in by itself.
            </p>
            {qcError ? <p className="error-text">{qcError}</p> : <Spinner label="Waiting for the code…" />}
            <button type="button" className="button quiet small" onClick={() => setCode(undefined)}>
              Cancel
            </button>
          </>
        ) : (
          <>
            <h2>Already signed in to Jellyfin?</h2>
            <p className="muted">Sign in with a code instead of your password, using Jellyfin's Quick Connect.</p>
            {(qcError ?? qc.error) && <p className="error-text">{qcError ?? qc.error}</p>}
            <button type="button" className="button" onClick={startQuickConnect} disabled={qc.busy}>
              <Busy on={qc.busy} label="Getting a code…">
                Use Quick Connect
              </Busy>
            </button>
          </>
        )}
      </div>
      {choosing && (
        <p className="muted small enter req-missing">
          Don't see yourself? Jellyfin only lists some people here. Choose{' '}
          <button type="button" className="link" onClick={() => pick('other')}>
            Someone else
          </button>{' '}
          and type your Jellyfin name, or use Quick Connect. To be listed, ask whoever runs Jellyfin to untick “Hide this
          user from login screens” for you.
        </p>
      )}
      {options.password && (
        <p className="muted small enter req-missing">
          Run this server? <a href="../auth/password">Sign in with unified's password</a>.
        </p>
      )}
    </div>
  )
}

/** Someone's Jellyfin profile picture, or their initial when they have none. */
function Avatar({ person }: { person: Person }) {
  const [failed, setFailed] = useState(false)
  if (!person.hasImage || failed) {
    const initial = person.name.match(/[\p{L}\p{N}]/u)?.[0]?.toUpperCase() ?? '?'
    return (
      <span className="req-avatar req-avatar-empty" aria-hidden="true">
        {initial}
      </span>
    )
  }
  return <img className="req-avatar" src={api.personImage(person.id)} alt="" onError={() => setFailed(true)} />
}

/** Waits until value has held still for ms before passing it on. */
function useSettledValue<T>(value: T, ms: number): T {
  const [settled, setSettled] = useState(value)
  useEffect(() => {
    const t = setTimeout(() => setSettled(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return settled
}

const busy = (t: Title) => t.state === 'downloading' || t.state === 'queued' || t.state === 'looking'

function Home({ onSignedOut }: { onSignedOut: () => void }) {
  const [query, setQuery] = useState('')
  const q = useSettledValue(query.trim(), 350)
  const [poll, setPoll] = useState(30_000)
  const library = useData(api.library, [], poll, { keep: true })
  const results = useData(() => (q ? api.search(q) : Promise.resolve(undefined)), [q], undefined, { keep: true })
  const entering = useEntrance(!!library.data)

  // Every few seconds while something is on its way, now and then otherwise.
  const anyBusy = !!library.data && [...library.data.mine, ...library.data.others].some(busy)
  useEffect(() => setPoll(anyBusy ? 4000 : 30_000), [anyBusy])

  // A sign-in that ran out, or was ended in Jellyfin, goes back to signing in.
  useEffect(() => {
    if (library.error && /sign in|permission|no longer sign/i.test(library.error)) onSignedOut()
  }, [library.error, onSignedOut])

  const changed = () => {
    library.reload()
    results.reload()
  }

  const [showAll, setShowAll] = useState(false)
  const others = library.data?.others ?? []
  const space = library.data?.space
  const full = !!space && space.limit > 0 && space.used >= space.limit
  const shownOthers = showAll ? others : others.slice(0, 12)
  const titleOf = (id: number) => [...(library.data?.mine ?? []), ...others].find((t) => t.id === id)

  return (
    <div data-enter={entering || undefined}>
      <div className="page-head enter">
        <div>
          <h1>What do you want to watch?</h1>
          <p className="muted">Search for it, press Get it, and it's downloaded for you to watch in Jellyfin.</p>
        </div>
        {space && <SpaceMeter space={space} />}
      </div>
      {full && (
        <Notice kind="warn">
          You're out of space. Nothing more is downloaded for you, and you can't ask for anything new, until you remove something
          you asked for below.
        </Notice>
      )}
      <div className="req-search enter">
        <Search size={20} className="req-search-icon" aria-hidden="true" />
        <input
          type="search"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Search for a movie or show"
          aria-label="Search for a movie or show"
          enterKeyHint="search"
        />
        {query && (
          <button type="button" className="icon-button req-search-clear" onClick={() => setQuery('')} aria-label="Clear the search">
            <X size={18} aria-hidden="true" />
          </button>
        )}
      </div>

      {q && (
        <section className="req-results" aria-live="polite">
          {results.error && <Notice kind="error">{results.error}</Notice>}
          {results.data && results.data.length === 0 && <p className="muted">Nothing found for “{q}”. Try another spelling, or its original title.</p>}
          {results.data && results.data.length > 0 && (
            <ul className={`disc-grid stagger${results.loading ? ' reloading' : ''}`} aria-busy={results.loading}>
              {results.data.map((r) => (
                <ResultCard key={`${r.mediaType}-${r.id}`} result={r} full={full} titleOf={titleOf} onRequested={changed} />
              ))}
            </ul>
          )}
          {!results.data && results.loading && <Spinner label="Searching…" />}
        </section>
      )}

      {library.error && !library.data && <Notice kind="error">{library.error}</Notice>}
      {!library.data && !library.error && <Spinner label="Loading…" />}
      {library.data && (
        <>
          <section className="req-section">
            <div className="section-head enter">
              <h2>What you asked for</h2>
              {library.data.mine.length > 0 && <span className="count">{num(library.data.mine.length)}</span>}
            </div>
            {library.data.mine.length === 0 ? (
              <p className="muted enter req-empty">
                Nothing yet. Search for a movie or show above and press <strong>Get it</strong>. It shows up here while it downloads,
                and you can watch it in Jellyfin once it's ready.
              </p>
            ) : (
              <ul className="tgrid stagger">
                {library.data.mine.map((t) => (
                  <TitleCard key={t.id} title={t} full={full} onChanged={changed} />
                ))}
              </ul>
            )}
          </section>
          {others.length > 0 && (
            <section className="req-section">
              <div className="section-head enter">
                <h2>Also here</h2>
                <span className="count">{num(others.length)}</span>
              </div>
              <ul className="tgrid enter-each">
                {shownOthers.map((t) => (
                  <TitleCard key={t.id} title={t} full={full} onChanged={changed} />
                ))}
              </ul>
              {others.length > shownOthers.length && (
                <button type="button" className="button req-more" onClick={() => setShowAll(true)}>
                  Show all {num(others.length)}
                </button>
              )}
            </section>
          )}
        </>
      )}
    </div>
  )
}

function ResultCard(props: { result: SearchResult; full: boolean; titleOf: (id: number) => Title | undefined; onRequested: () => void }) {
  const { result: r, full, onRequested } = props
  const title = r.title ?? r.name ?? ''
  const year = (r.releaseDate ?? r.firstAirDate ?? '').slice(0, 4)
  const show = r.mediaType === 'tv'
  const status = r.mediaInfo?.status ?? 1
  const action = useAction()
  const [picking, setPicking] = useState(false)
  // A show in the library is edited season by season, as on its card.
  const inLibrary = show && r.mediaInfo ? props.titleOf(r.mediaInfo.id) : undefined

  const get = () => {
    if (show) setPicking(true)
    else action.run(() => api.request('movie', r.id)).then((ok) => ok && onRequested())
  }

  return (
    <li className="disc-card">
      <div className="disc-poster">
        <Poster src={posterURL(r.posterPath)} title={title} />
      </div>
      <div className="disc-body">
        <h3 className="disc-title" title={title}>
          {title}
        </h3>
        <p className="disc-meta">
          {show ? 'TV' : 'Movie'}
          {year && ` · ${year}`}
        </p>
        {status === 5 && <StateBadge state="imported" label="Ready to watch" />}
        {status === 4 && <StateBadge state="imported" label="Some ready" />}
        {status === 3 && <StateBadge state="wanted" label="On its way" />}
        {inLibrary ? (
          <button type="button" className="button quiet small req-get" onClick={get} aria-label={`Seasons of ${title}`}>
            <Layers size={15} aria-hidden="true" />
            Seasons
          </button>
        ) : (
          (status === 1 || show) && (
            <button
              type="button"
              className={status === 1 ? 'button ink small req-get' : 'button quiet small req-get'}
              onClick={get}
              disabled={action.busy || full}
              title={full ? 'Make room first: remove something you asked for' : undefined}
              aria-label={status === 1 ? `Get ${title}` : `Get more seasons of ${title}`}
            >
              <Busy on={action.busy} label="Asking…">
                <Plus size={16} aria-hidden="true" />
                {status === 1 ? 'Get it' : 'More seasons'}
              </Busy>
            </button>
          )
        )}
        {action.error && <span className="error-text">{action.error}</span>}
      </div>
      {picking && inLibrary && <SeasonsSheet title={inLibrary} full={full} onChanged={onRequested} onClose={() => setPicking(false)} />}
      {picking && !inLibrary && (
        <SeasonPicker
          tmdbId={r.id}
          title={title}
          onClose={(asked) => {
            setPicking(false)
            if (asked) onRequested()
          }}
        />
      )}
    </li>
  )
}

/** Asks which seasons of a show to get: all that aren't asked for yet, to start with. */
function SeasonPicker({ tmdbId, title, onClose }: { tmdbId: number; title: string; onClose: (asked: boolean) => void }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [show, setShow] = useState<ShowDetails>()
  const [loadError, setLoadError] = useState<string>()
  const [chosen, setChosen] = useState<Set<number>>(new Set())
  const action = useAction()

  useEffect(() => {
    dialog.current?.showModal()
    api.show(tmdbId).then((s) => {
      setShow(s)
      setChosen(new Set(s.seasons.filter((sn) => sn.seasonNumber > 0 && !asked(s, sn.seasonNumber)).map((sn) => sn.seasonNumber)))
    }, (e: Error) => setLoadError(e.message))
  }, [tmdbId])

  const close = (done: boolean) => {
    dialog.current?.close()
    onClose(done)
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
    action.run(() => api.request('tv', tmdbId, [...chosen].sort((a, b) => a - b))).then((ok) => ok && close(true))
  }

  const seasons = show?.seasons.filter((sn) => sn.seasonNumber > 0) ?? []
  const today = new Date().toISOString().slice(0, 10)
  const n = chosen.size
  return (
    <dialog
      ref={dialog}
      className="confirm req-seasons"
      aria-labelledby={`seasons-${tmdbId}`}
      onCancel={(e) => {
        e.preventDefault()
        close(false)
      }}
      onClick={(e) => {
        if (e.target === e.currentTarget) close(false)
      }}
    >
      <form onSubmit={submit}>
        <h2 id={`seasons-${tmdbId}`}>Which seasons of {title}?</h2>
        {loadError && <Notice kind="error">{loadError}</Notice>}
        {!show && !loadError && <Spinner label="Looking up its seasons…" />}
        {show && (
          <ul className="req-season-list">
            {seasons.map((sn) => {
              const already = asked(show, sn.seasonNumber)
              const upcoming = !sn.airDate || sn.airDate > today
              return (
                <li key={sn.seasonNumber}>
                  <label className={already ? 'req-season req-season-done' : 'req-season'}>
                    <input
                      type="checkbox"
                      checked={already || chosen.has(sn.seasonNumber)}
                      disabled={already}
                      onChange={() => toggle(sn.seasonNumber)}
                    />
                    <span className="req-season-name">{sn.name || `Season ${sn.seasonNumber}`}</span>
                    <span className="muted small">
                      {already ? 'Already asked for' : upcoming ? 'Not out yet' : plural(sn.episodeCount, 'episode')}
                    </span>
                  </label>
                </li>
              )
            })}
          </ul>
        )}
        {show && seasons.length > 0 && seasons.every((sn) => asked(show, sn.seasonNumber)) && (
          <p>Every season has been asked for already. New episodes are downloaded as they come out.</p>
        )}
        {action.error && <p className="error-text">{action.error}</p>}
        <div className="actions">
          <button type="button" className="button" autoFocus onClick={() => close(false)}>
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

/** Whether a season of a show is wanted or in the library already. */
function asked(show: ShowDetails, season: number): boolean {
  const st = show.mediaInfo?.seasons.find((s) => s.seasonNumber === season)?.status ?? 1
  return st !== 1
}

// Which ticket, and which tint of stub, each state gets.
const TICKET: Record<Title['state'], string> = {
  ready: 'imported',
  partly: 'wanted',
  downloading: 'downloading',
  queued: 'queued',
  looking: 'searching',
  coming: 'wanted',
}
const STUB: Record<Title['state'], string> = {
  ready: 'imported',
  partly: 'wanted',
  downloading: 'downloading',
  queued: 'wanted',
  looking: 'wanted',
  coming: 'wanted',
}

function ticketLabel(t: Progress): string {
  if (t.paused && t.state !== 'partly') return 'Paused · no space'
  switch (t.state) {
    case 'ready':
      return 'Ready to watch'
    case 'partly':
      return `${num(t.have)} of ${num(t.total)} ready${t.paused ? ' · paused' : ''}`
    case 'downloading':
      return t.percent ? `Downloading ${Math.floor(t.percent)}%` : 'Downloading'
    case 'queued':
      return 'Waiting its turn'
    case 'looking':
      return 'Looking for it'
    case 'coming':
      return 'Not out yet'
  }
}

function meta(t: Title): string {
  if (t.kind === 'movie') return t.year > 0 ? `Movie · ${t.year}` : 'Movie'
  const from = t.year > 0 ? `TV · from ${t.year}` : 'TV'
  if (t.total === 0) return from
  return `${from} · ${plural(t.total, 'episode')}`
}

/** A movie or show in the library, as a ticket: its state, and for what they asked for, a way to remove it. */
function TitleCard({ title: t, full, onChanged }: { title: Title; full: boolean; onChanged: () => void }) {
  const confirm = useConfirm()
  const action = useAction()
  const card = useRef<HTMLLIElement>(null)

  // Arriving while in view, the card thumps down as its ticket is punched.
  useOnChange(t.state, (now) => {
    if (now !== 'ready' || !card.current) return
    card.current.animate(
      reducedMotion()
        ? [{ opacity: 0.6 }, { opacity: 1 }]
        : [{ scale: 1 }, { scale: 1.03, offset: 0.3 }, { scale: 0.995, offset: 0.65 }, { scale: 1 }],
      { duration: 420, easing: EASE_OUT },
    )
  })

  const remove = async () => {
    const ok = await confirm({
      title: `Remove ${t.title}?`,
      body:
        t.state === 'ready' || t.state === 'partly'
          ? 'Its files are deleted, so it can no longer be watched in Jellyfin. You can ask for it again later.'
          : 'Its download stops and it is no longer looked for. You can ask for it again later.',
      confirm: 'Remove',
      danger: true,
    })
    if (!ok) return
    const done = await action.run(async () => {
      // Shrinks away before the list closes the gap.
      const el = card.current
      await api.remove(t.id)
      if (el && !reducedMotion()) {
        await el.animate([{ opacity: 1, scale: 1 }, { opacity: 0, scale: 0.96 }], { duration: 200, easing: EASE_OUT, fill: 'forwards' }).finished
      }
    })
    if (done) onChanged()
  }

  const [seasons, setSeasons] = useState(false)
  const downloading = t.state === 'downloading' && t.percent !== undefined
  return (
    <li ref={card} className={`tcard tcard-${STUB[t.state]}`}>
      <div className="tcard-stub" aria-hidden="true">
        <Poster src={t.poster} title={t.title} size="stub" />
      </div>
      <div className="tcard-body">
        <h3 className="tcard-title">{t.title}</h3>
        <p className="tcard-meta">{meta(t)}</p>
        <div className="tcard-foot">
          <Ticket progress={t} />
          {t.kind === 'show' && (
            <button type="button" className="button quiet small" onClick={() => setSeasons(true)} aria-label={`Seasons of ${t.title}`}>
              <Layers size={15} aria-hidden="true" />
              Seasons
            </button>
          )}
          {t.canRemove && (
            <button type="button" className="button quiet small danger" onClick={remove} disabled={action.busy} aria-label={`Remove ${t.title}`}>
              <Busy on={action.busy} label="Removing…">
                <Trash2 size={15} aria-hidden="true" />
                Remove
              </Busy>
            </button>
          )}
        </div>
        {action.error && <span className="error-text">{action.error}</span>}
      </div>
      {downloading && (
        <span className="tcard-progress" aria-hidden="true">
          <span style={{ '--p': `${t.percent}%` } as CSSProperties} />
        </span>
      )}
      {seasons && <SeasonsSheet title={t} full={full} onChanged={onChanged} onClose={() => setSeasons(false)} />}
    </li>
  )
}

/** The state ticket of a title or a season. */
function Ticket({ progress }: { progress: Progress | Season }) {
  if (!progress.state) return <StateBadge state="ignored" label="Not asked for" />
  const p = progress as Progress
  const downloading = p.state === 'downloading' && p.percent !== undefined
  const state = p.paused && p.state !== 'partly' && p.state !== 'downloading' ? 'queued' : TICKET[p.state]
  return <StateBadge state={state} label={ticketLabel(p)} percent={downloading ? p.percent : undefined} />
}

/**
 * A show's seasons, each with where it stands, to get those nobody asked for
 * yet and remove those only this person asked for: at any time, also while
 * they are wanted or downloading.
 */
function SeasonsSheet(props: { title: Title; full: boolean; onChanged: () => void; onClose: () => void }) {
  const { title: t, full, onChanged, onClose } = props
  const dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    dialog.current?.showModal()
  }, [])
  const close = () => {
    dialog.current?.close()
    onClose()
  }
  const seasons = t.seasons ?? []
  return (
    <dialog
      ref={dialog}
      className="confirm req-seasons"
      aria-labelledby={`sheet-${t.id}`}
      onCancel={(e) => {
        e.preventDefault()
        close()
      }}
      onClick={(e) => {
        if (e.target === e.currentTarget) close()
      }}
    >
      <form method="dialog" onSubmit={(e) => e.preventDefault()}>
        <h2 id={`sheet-${t.id}`}>Seasons of {t.title}</h2>
        {full && <p>You're out of space: remove something before you get more.</p>}
        {seasons.length === 0 ? (
          <p>TMDB lists no seasons of it yet.</p>
        ) : (
          <ul className="req-season-list req-season-sheet">
            {seasons.map((sn) => (
              <SeasonRow key={sn.number} show={t} season={sn} full={full} onChanged={onChanged} />
            ))}
          </ul>
        )}
        <div className="actions">
          <button type="button" className="button" autoFocus onClick={close}>
            Close
          </button>
        </div>
      </form>
    </dialog>
  )
}

function SeasonRow({ show, season: sn, full, onChanged }: { show: Title; season: Season; full: boolean; onChanged: () => void }) {
  const confirm = useConfirm()
  const action = useAction()
  const name = sn.number === 0 ? 'Specials' : `Season ${sn.number}`
  const remove = async () => {
    const ok = await confirm({
      title: `Remove ${name} of ${show.title}?`,
      body:
        sn.have > 0
          ? 'Its files are deleted, so it can no longer be watched in Jellyfin, and it is no longer downloaded. You can ask for it again later.'
          : 'Its download stops and it is no longer looked for. You can ask for it again later.',
      confirm: `Remove ${name}`,
      danger: true,
    })
    if (ok && (await action.run(() => api.removeSeason(show.id, sn.number), 'remove'))) onChanged()
  }
  const get = async () => {
    if (await action.run(() => api.wantSeason(show.id, sn.number), 'get')) onChanged()
  }
  // Episodes counted: what it has or wants, and what asking would get.
  const episodes = sn.total + sn.notWanted
  return (
    <li className="req-season-row">
      <span className="req-season-name">
        {name}
        <span className="muted small">
          {episodes > 0 ? ` · ${plural(episodes, 'episode')}` : ''}
          {sn.asked ? ' · you asked for it' : ''}
        </span>
      </span>
      <Ticket progress={sn} />
      <span className="req-season-actions">
        {sn.notWanted > 0 && (
          <button
            type="button"
            className="button ink small"
            onClick={get}
            disabled={action.busy || full}
            title={full ? 'Make room first: remove something you asked for' : undefined}
            aria-label={`Get ${name}`}
          >
            <Busy on={action.pending === 'get'} label="Asking…">
              <Plus size={15} aria-hidden="true" />
              {sn.state ? 'Get the rest' : 'Get'}
            </Busy>
          </button>
        )}
        {sn.canRemove && (
          <button type="button" className="button quiet small danger" onClick={remove} disabled={action.busy} aria-label={`Remove ${name}`}>
            <Busy on={action.pending === 'remove'} label="Removing…">
              <Trash2 size={15} aria-hidden="true" />
              Remove
            </Busy>
          </button>
        )}
      </span>
      {action.error && <span className="error-text req-season-error">{action.error}</span>}
    </li>
  )
}

/** How much space what this person asked for takes, against their limit. */
function SpaceMeter({ space }: { space: Space }) {
  if (space.limit === 0) {
    return space.used > 0 ? <p className="muted small req-space-plain">What you asked for takes {bytes(space.used)}.</p> : null
  }
  const share = Math.min(1, space.used / space.limit)
  const full = space.used >= space.limit
  return (
    <div className={full ? 'req-space req-space-full' : 'req-space'}>
      <div className="req-space-head">
        <span className="label">Your space</span>
        <span className="num">
          {bytes(space.used)} of {bytes(space.limit)}
        </span>
      </div>
      <div
        className="req-meter"
        role="meter"
        aria-label="Your space used"
        aria-valuemin={0}
        aria-valuemax={space.limit}
        aria-valuenow={space.used}
        aria-valuetext={`${bytes(space.used)} of ${bytes(space.limit)}`}
      >
        <span style={{ '--s': share } as CSSProperties} />
      </div>
      <p className="muted small">
        {full ? 'Full.' : `${bytes(space.limit - space.used)} left.`} Everything you asked for counts, even what others want too.
      </p>
    </div>
  )
}
