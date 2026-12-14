import { useState } from 'react'
import { api, type FindResult, type Kind } from '../api'
import { Busy, Notice, Poster, Spinner } from '../components'
import { useAction, useData, usePageTitle } from '../hooks'
import { href, navigate } from '../router'
import { useStatus } from '../status'
import { AskFor, OutOfSpace, SpaceMeter } from '../asking'
import { useMember } from '../me'

const KINDS: { id: Kind; label: string }[] = [
  { id: 'movie', label: 'Movies' },
  { id: 'show', label: 'Shows' },
]

export default function Add({ kind, query }: { kind: Kind; query: string }) {
  const member = useMember()
  const results = useData(() => (query ? api.find(kind, query) : Promise.resolve([])), [kind, query])
  usePageTitle(query ? `${member ? 'Ask for' : 'Add'} · ${query}` : member ? 'Ask for' : 'Add')
  const noun = kind === 'movie' ? 'movies' : 'shows'
  const other = KINDS.find((k) => k.id !== kind)!
  const found = results.data?.length ?? 0
  const noTMDB = useStatus()?.tmdb === false

  return (
    <>
      <div className="page-head">
        <div>
          <h1>{member ? 'Ask for a movie or show' : 'Add a movie or show'}</h1>
          {query && !noTMDB && !results.error && (
            <p className="muted">
              {results.loading
                ? `Searching TMDB for “${query}”`
                : `${found === 0 ? 'No' : found} ${found === 1 ? noun.slice(0, -1) : noun} on TMDB ${found === 1 ? 'matches' : 'match'} “${query}”`}
            </p>
          )}
        </div>
        <SpaceMeter />
      </div>
      <OutOfSpace />
      {query && !noTMDB && (
        <div className="pills add-kinds" role="group" aria-label="Kind">
          {KINDS.map((k) => (
            <a
              key={k.id}
              className="pill"
              href={href(`/add?kind=${k.id}&q=${encodeURIComponent(query)}`)}
              aria-current={k.id === kind ? 'page' : undefined}
            >
              {k.label}
            </a>
          ))}
        </div>
      )}
      {noTMDB ? (
        member ? (
          <div className="empty">
            <h2>Searching isn't set up yet</h2>
            <p>Whoever runs unified needs to connect it to TMDB, where movies and shows are looked up, before you can ask for something.</p>
          </div>
        ) : (
          <div className="empty">
            <h2>TMDB isn't set up</h2>
            <p>unified looks movies and shows up on TMDB, which needs a free API key. Add yours, then search again.</p>
            <div className="actions">
              <a className="button primary" href={href('/settings/sources')}>
                Add a TMDB key
              </a>
            </div>
          </div>
        )
      ) : (
        results.error && <Notice kind="error">Could not search TMDB: {results.error}</Notice>
      )}
      {results.loading && !noTMDB && <Spinner label="Searching TMDB…" />}
      {!query && !noTMDB && (
        <div className="empty">
          <h2>Search for a title</h2>
          <p>
            {member
              ? "Type a movie or show in the search at the top of the page, then pick it here to ask for it. It's downloaded for you to watch in Jellyfin."
              : 'Type a movie or show in the search at the top of the page, then pick it here to add it to your library.'}
          </p>
          <div className="actions">
            <a className="button" href={href('/discover')}>
              Browse Discover
            </a>
          </div>
        </div>
      )}
      {query && results.data?.length === 0 && (
        <div className="empty">
          <h2>
            No {noun} match “{query}”
          </h2>
          <p>Check the spelling, or try the original title or fewer words.</p>
          <div className="actions">
            <a className="button" href={href(`/add?kind=${other.id}&q=${encodeURIComponent(query)}`)}>
              Search {other.label.toLowerCase()} instead
            </a>
          </div>
        </div>
      )}
      {found > 0 && (
        <div className="results">
          {results.data!.map((r) => (
            <Result key={r.tmdbId} kind={kind} result={r} />
          ))}
        </div>
      )}
    </>
  )
}

/** A movie or show from TMDB as a card, with what to add it with. */
export function Result({ kind, result }: { kind: Kind; result: FindResult }) {
  const member = useMember()
  const action = useAction()
  const [wantAll, setWantAll] = useState(true)
  // Members get the default profile, whatever they say: they aren't asked.
  const profiles = useData(() => (member ? Promise.resolve([]) : api.profiles()), [member])
  const [profile, setProfile] = useState('')
  const add = async () => {
    let id = 0
    const ok = await action.run(async () => {
      id = (await api.addMedia(kind, result.tmdbId, kind === 'movie' || wantAll, profile)).id
    })
    if (ok) navigate(`/media/${id}`)
  }
  return (
    <article className="result">
      <Poster src={result.poster} title={result.title} />
      <div className="result-body">
        <h2>
          {result.libraryId ? (
            <a className="plain" href={href(`/media/${result.libraryId}`)}>
              {result.title}
            </a>
          ) : (
            result.title
          )}
        </h2>
        <p className="result-year">
          {[kind === 'movie' ? 'Movie' : 'TV show', result.year > 0 && result.year].filter(Boolean).join(' · ')}
        </p>
        {result.overview && <p className="overview">{result.overview}</p>}
        <div className="actions">
          {result.libraryId ? (
            <>
              <span className="small muted">{member ? 'In the library.' : 'In your library.'}</span>
              <a className="button small" href={href(`/media/${result.libraryId}`)}>
                Open
              </a>
            </>
          ) : member ? (
            <AskFor kind={kind} tmdbId={result.tmdbId} title={result.title} />
          ) : (
            <>
              {(profiles.data?.length ?? 0) > 1 && (
                <select aria-label="Quality profile" value={profile || profiles.data![0].id} onChange={(e) => setProfile(e.target.value)}>
                  {profiles.data!.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              )}
              {kind === 'show' && (
                <select aria-label="Episodes to download" value={wantAll ? 'all' : 'none'} onChange={(e) => setWantAll(e.target.value === 'all')}>
                  <option value="all">Download every episode</option>
                  <option value="none">Choose seasons after adding</option>
                </select>
              )}
              <button className="button ink" onClick={add} disabled={action.busy}>
                <Busy on={action.busy} label="Adding…">
Add
</Busy>
              </button>
            </>
          )}
        </div>
        {action.error && <Notice kind="error">{action.error}</Notice>}
      </div>
    </article>
  )
}
