import { useState, type FormEvent } from 'react'
import { ChevronLeft, ChevronRight, Plus } from 'lucide-react'
import {
  api,
  type BrowseList,
  type FindResult,
  type Kind,
  type ListKind,
  type ListWant,
  type MediaSummary,
  type Profile,
  type WatchList,
} from '../api'
import { Busy, Notice, Poster, Spinner, Stack, StateBadge } from '../components'
import { useConfirm } from '../confirm'
import { plural } from '../format'
import { useAction, useData, usePageTitle } from '../hooks'
import { href, navigate } from '../router'
import { useStatus } from '../status'
import { AskFor, OutOfSpace } from '../asking'
import { useMember } from '../me'

const BROWSE: { key: BrowseList; label: string; show?: string }[] = [
  { key: 'trending', label: 'Trending this week' },
  { key: 'popular', label: 'Popular' },
  { key: 'top_rated', label: 'Top rated' },
  { key: 'upcoming', label: 'Coming soon', show: 'On the air' },
]

const VIEWS = [
  { id: 'browse', to: '/discover', label: 'Browse' },
  { id: 'lists', to: '/discover/lists', label: 'Lists' },
] as const

export default function DiscoverPage({ view: asked, params }: { view: 'browse' | 'lists'; params: URLSearchParams }) {
  // Lists download what they bring by themselves, past anyone's space: they are for admins.
  const member = useMember()
  const view = member ? 'browse' : asked
  usePageTitle(view === 'lists' ? 'Lists · Discover' : 'Discover')
  return (
    <>
      <div className="page-head">
        <div>
          <h1>Discover</h1>
          <p className="muted">
            {view === 'lists'
              ? 'Lists you follow add their movies and shows to the library.'
              : member
                ? "What is popular right now. Ask for a movie or show and it's downloaded for you to watch in Jellyfin."
                : 'What is popular on TMDB. Add a movie or show to the library to start downloading it.'}
          </p>
        </div>
        {!member && (
          <nav className="pills" aria-label="Discover views">
            {VIEWS.map((v) => (
              <a key={v.id} className="pill" href={href(v.to)} aria-current={v.id === view ? 'page' : undefined}>
                {v.label}
              </a>
            ))}
          </nav>
        )}
      </div>
      {member && <OutOfSpace />}
      {view === 'browse' ? <Browse key={`${params.get('kind')}/${params.get('list')}`} params={params} /> : <Lists />}
    </>
  )
}

/** Discover can't browse without a TMDB key: say so, and where to put it. */
function NoKey() {
  if (useMember()) {
    return (
      <div className="empty">
        <h2>Discover isn't set up yet</h2>
        <p>Whoever runs unified needs to connect it to TMDB, where the lists of what is popular come from. Until then, search for what you want at the top of the page.</p>
      </div>
    )
  }
  return (
    <div className="empty">
      <h2>Discover needs a TMDB API key</h2>
      <p>
        The lists of what is popular and coming soon come from TMDB, which is free to use with a key of your own. Add
        the key in Settings and they appear here.
      </p>
      <div className="actions">
        <a className="button primary" href={href('/settings/sources')}>
          Add a TMDB key
        </a>
      </div>
    </div>
  )
}

/** Where a title already is in the library, as a ticket. */
function libraryState(m: MediaSummary | undefined): { state: string; label: string } | undefined {
  if (!m) return undefined
  const c = m.counts
  if (c.downloading) return { state: 'downloading', label: 'Downloading' }
  if (c.imported) return { state: 'imported', label: 'In library' }
  if (c.wanted) return { state: 'wanted', label: 'Wanted' }
  return { state: 'ignored', label: 'Not wanted' }
}

function Browse({ params }: { params: URLSearchParams }) {
  const status = useStatus()
  const member = useMember()
  const kind: Kind = params.get('kind') === 'show' ? 'show' : 'movie'
  const list = (BROWSE.find((b) => b.key === params.get('list'))?.key ?? 'trending') as BrowseList
  const page = Math.max(1, Number(params.get('page')) || 1)
  const keyMissing = status !== undefined && !status.tmdb
  // Browse is keyed by kind and list, so only the page changes within one
  // instance: the old page stays, dimmed, until the next arrives.
  const results = useData(
    () => (keyMissing ? Promise.resolve(undefined) : api.discover(kind, list, page)),
    [kind, list, page, keyMissing],
    undefined,
    { keep: true },
  )
  const library = useData(api.library, [])
  const profiles = useData(() => (member ? Promise.resolve([]) : api.profiles()), [member]).data ?? []
  const inLibrary = new Map((library.data ?? []).map((m) => [`${m.kind}/${m.tmdbId}`, m]))
  const to = (change: Record<string, string | number>) => {
    const next = new URLSearchParams({ kind, list, page: '1' })
    for (const [k, v] of Object.entries(change)) next.set(k, String(v))
    return href(`/discover?${next}`)
  }
  const pages = Math.min(results.data?.pages ?? 1, 500) // TMDB serves at most 500 pages

  if (keyMissing || (results.error && /tmdb_api_key/i.test(results.error))) return <NoKey />

  return (
    <>
      <div className="discover-controls">
        <nav className="pills" aria-label="Movies or shows">
          {(['movie', 'show'] as const).map((k) => (
            <a key={k} className="pill" aria-current={k === kind ? 'page' : undefined} href={to({ kind: k })}>
              {k === 'movie' ? 'Movies' : 'Shows'}
            </a>
          ))}
        </nav>
        <nav className="pills" aria-label="Which list">
          {BROWSE.map((b) => (
            <a key={b.key} className="pill" aria-current={b.key === list ? 'page' : undefined} href={to({ list: b.key })}>
              {(kind === 'show' && b.show) || b.label}
            </a>
          ))}
        </nav>
      </div>
      {results.error && (
        <Notice kind="error">
          Couldn't load this list from TMDB: {results.error}.{' '}
          {member ? (
            'Try again in a moment, then'
          ) : (
            <>
              Check that unified is online and that the TMDB key in <a href={href('/settings/sources')}>Settings</a> is still
              valid, then
            </>
          )}{' '}
          <button type="button" className="link" onClick={results.reload}>
            try again
          </button>
          .
        </Notice>
      )}
      {results.loading && !results.data && <Spinner label="Asking TMDB…" />}
      {results.data && results.data.results.length === 0 && (
        <p className="muted">TMDB has nothing on this list right now.</p>
      )}
      <ul className={`disc-grid stagger${results.loading ? ' reloading' : ''}`} aria-busy={results.loading}>
        {results.data?.results.map((r) => (
          <DiscoverCard key={r.tmdbId} kind={kind} result={r} media={inLibrary.get(`${kind}/${r.tmdbId}`)} profiles={profiles} />
        ))}
      </ul>
      {results.data && pages > 1 && (
        <nav className="pager" aria-label="Pages">
          {page > 1 ? (
            <a className="button" href={to({ page: page - 1 })}>
              <ChevronLeft size={16} aria-hidden="true" />
              Previous
            </a>
          ) : null}
          <span className="muted small">
            Page {page} of {pages}
          </span>
          {page < pages ? (
            <a className="button" href={to({ page: page + 1 })}>
              Next
              <ChevronRight size={16} aria-hidden="true" />
            </a>
          ) : null}
        </nav>
      )}
    </>
  )
}

/** One title from TMDB: its poster, whether it is in the library, and how to add it. */
function DiscoverCard(props: { kind: Kind; result: FindResult; media?: MediaSummary; profiles: Profile[] }) {
  const { kind, result, media, profiles } = props
  const member = useMember()
  const action = useAction()
  const [wantAll, setWantAll] = useState(true)
  const [profile, setProfile] = useState('')
  const libraryId = media?.id ?? result.libraryId
  const known = libraryState(media) ?? (libraryId ? { state: 'imported', label: 'In library' } : undefined)
  const add = async () => {
    let id = 0
    const ok = await action.run(async () => {
      id = (await api.addMedia(kind, result.tmdbId, kind === 'movie' || wantAll, profile)).id
    })
    if (ok) navigate(`/media/${id}`)
  }
  return (
    <li className="disc-card">
      <div className="disc-poster">
        <Poster src={result.poster} title={result.title} size="lg" />
      </div>
      <div className="disc-body">
        <h3 className="disc-title" title={result.title}>
          {libraryId ? (
            <a className="plain" href={href(`/media/${libraryId}`)}>
              {result.title}
            </a>
          ) : (
            result.title
          )}
        </h3>
        <p className="disc-meta">{result.year > 0 ? result.year : 'Year unknown'}</p>
        {known ? (
          <StateBadge state={known.state} label={known.label} />
        ) : member ? (
          <div className="disc-add">
            <AskFor kind={kind} tmdbId={result.tmdbId} title={result.title} small />
          </div>
        ) : (
          <div className="disc-add">
            {kind === 'show' && (
              <select
                aria-label={`What to download of ${result.title}`}
                value={wantAll ? 'all' : 'none'}
                onChange={(e) => setWantAll(e.target.value === 'all')}
              >
                <option value="all">Every episode</option>
                <option value="none">Choose later</option>
              </select>
            )}
            {profiles.length > 1 && (
              <select aria-label={`Quality profile for ${result.title}`} value={profile || profiles[0].id} onChange={(e) => setProfile(e.target.value)}>
                {profiles.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            )}
            <button className="button ink small" onClick={add} disabled={action.busy} aria-label={`Add ${result.title}`}>
              <Plus size={16} aria-hidden="true" />
              <Stack show={action.busy ? 1 : 0}>{['Add', 'Adding…']}</Stack>
            </button>
          </div>
        )}
        {action.error && <span className="error-text">{action.error}</span>}
      </div>
    </li>
  )
}

const KINDS: { key: ListKind; label: string; placeholder: string; help: string }[] = [
  {
    key: 'trakt-watchlist',
    label: 'Trakt watchlist',
    placeholder: 'Trakt user name',
    help: 'The user name, or the address of the watchlist. The profile must be public.',
  },
  {
    key: 'trakt-list',
    label: 'Trakt list',
    placeholder: 'https://trakt.tv/users/someone/lists/favourites',
    help: 'The address of the list, or user/list-name. The list must be public.',
  },
  {
    key: 'tmdb-list',
    label: 'TMDB list',
    placeholder: 'https://www.themoviedb.org/list/8123',
    help: 'The address of a public list on themoviedb.org, or its number.',
  },
]

const WANTS: { key: ListWant; label: string }[] = [
  { key: 'all', label: 'Download movies and every episode' },
  { key: 'first', label: 'Download movies and the first season of shows' },
  { key: 'none', label: "Add to the library, but don't download" },
]

function Lists() {
  const lists = useData(api.lists, [])
  const data = lists.data
  return (
    <>
      <p className="muted lists-intro">
        Movies and shows on these lists are added to the library as they appear on them: now, and then every six
        hours. Something you remove from the library is not added again.
      </p>
      {lists.error && <Notice kind="error">{lists.error}</Notice>}
      {!data && !lists.error && <Spinner label="Loading lists…" />}
      {data && (
        <>
          <section aria-labelledby="following-title">
            <div className="section-head">
              <h2 id="following-title">Lists you follow</h2>
              <span className="count">{data.lists.length}</span>
            </div>
            {data.lists.length === 0 ? (
              <p className="muted">You are not following any lists yet. Follow one below.</p>
            ) : (
              <ul className="list">
                {data.lists.map((l) => (
                  <ListRow key={l.id} list={l} reload={lists.reload} />
                ))}
              </ul>
            )}
          </section>
          <AddList trakt={data.trakt} reload={lists.reload} />
        </>
      )}
    </>
  )
}

function ListRow({ list: l, reload }: { list: WatchList; reload: () => void }) {
  const action = useAction()
  const [added, setAdded] = useState<string[]>()
  const sync = () =>
    action.run(async () => {
      const r = await api.syncList(l.id)
      setAdded(r.added)
      if (r.error) throw new Error(r.error)
    }, 'sync').then(reload)
  const confirm = useConfirm()
  const remove = async () => {
    const ok = await confirm({
      title: `Stop following ${l.name || l.source}?`,
      body: 'It stops adding new movies and shows. What it already added stays in the library.',
      confirm: 'Stop following',
      danger: true,
    })
    if (ok) action.run(() => api.removeList(l.id), 'remove').then(reload)
  }
  const kind = KINDS.find((k) => k.key === l.kind)?.label ?? l.kind
  const want = WANTS.find((w) => w.key === l.want)?.label ?? l.want
  const synced = l.syncedAt
    ? `synced ${new Date(l.syncedAt).toLocaleString('en-GB', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })}`
    : 'not synced yet'
  return (
    <li className="watchlist">
      <div className="watchlist-body">
        <h3 className="watchlist-name">{l.name || l.source}</h3>
        <span className="small muted">
          {kind} · {synced}
        </span>
        <span className="small muted">{want}</span>
        {l.lastError && <span className="error-text">{l.lastError}</span>}
        {added && (
          <span className="small ok">
            {added.length === 0 ? 'Nothing new.' : `Added ${added.join(', ')}.`}
          </span>
        )}
        {action.error && <span className="error-text">{action.error}</span>}
      </div>
      <div className="actions">
        <button className="button small" disabled={action.busy} onClick={sync}>
          <Busy on={action.pending === 'sync'} label="Syncing…">
            Sync now
          </Busy>
        </button>
        <button className="button small quiet danger" disabled={action.busy} onClick={remove}>
          <Busy on={action.pending === 'remove'}>Remove</Busy>
        </button>
      </div>
    </li>
  )
}

function AddList({ trakt, reload }: { trakt: boolean; reload: () => void }) {
  const [kind, setKind] = useState<ListKind>('trakt-watchlist')
  const [source, setSource] = useState('')
  const [want, setWant] = useState<ListWant>('all')
  const [added, setAdded] = useState<string[]>()
  const action = useAction()
  const k = KINDS.find((x) => x.key === kind)!
  const needsTrakt = kind.startsWith('trakt') && !trakt

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    const ok = await action.run(async () => {
      const r = await api.addList(kind, source, want)
      setAdded(r.added)
      if (r.error) throw new Error(r.error)
    })
    if (ok) setSource('')
    reload()
  }

  return (
    <form className="panel add-list" onSubmit={submit}>
      <h2>Follow a list</h2>
      <div className="field-row">
        <label className="field">
          <span className="field-label">Kind</span>
          <select value={kind} onChange={(e) => setKind(e.target.value as ListKind)}>
            {KINDS.map((x) => (
              <option key={x.key} value={x.key}>
                {x.label}
              </option>
            ))}
          </select>
        </label>
        <label className="field">
          <span className="field-label">What to do with new entries</span>
          <select value={want} onChange={(e) => setWant(e.target.value as ListWant)}>
            {WANTS.map((w) => (
              <option key={w.key} value={w.key}>
                {w.label}
              </option>
            ))}
          </select>
        </label>
      </div>
      <label className="field">
        <span className="field-label">List</span>
        <input value={source} onChange={(e) => setSource(e.target.value)} placeholder={k.placeholder} required />
        <span className="muted small">{k.help}</span>
      </label>
      {needsTrakt && (
        <Notice kind="warn">
          Trakt lists need a Trakt client ID. Add one in <a href={href('/settings/sources')}>Settings</a>.
        </Notice>
      )}
      {action.error && <Notice kind="error">{action.error}</Notice>}
      {added && !action.error && (
        <Notice>
          {added.length === 0
            ? 'Following it. Everything on it is in the library already.'
            : `Following it. Added ${plural(added.length, 'movie or show', 'movies and shows')}: ${added.join(', ')}.`}
        </Notice>
      )}
      <button className="button primary" type="submit" disabled={action.busy || needsTrakt || !source.trim()}>
        <Busy on={action.busy} label="Adding…">
          Follow
        </Busy>
      </button>
    </form>
  )
}
