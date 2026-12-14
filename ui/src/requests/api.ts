// The requests page talks only to unified's Seerr API (seerr.go and
// members.go), signed in with Jellyfin, never to the owner's API.

export interface Me {
  id: number
  displayName: string
  permissions: number
}

export const isAdmin = (me: Me) => (me.permissions & 2) !== 0

/** How people sign in here. */
export interface SignInOptions {
  /** This page is the way in to all of unified: Jellyfin's admins go on to it. */
  front: boolean
  /** Single sign-on, as the Jellyfin account of the same user name. */
  oidc: boolean
  /** unified's own password, for whoever runs it. */
  password: boolean
}

/** Someone Jellyfin shows on its login screen. */
export interface Person {
  id: string
  name: string
  hasImage: boolean
}

/** Where a movie, show or season stands for someone waiting to watch it. */
export interface Progress {
  state: 'ready' | 'partly' | 'downloading' | 'queued' | 'looking' | 'coming'
  percent?: number
  /** Episodes that can be watched, of those it has or wants. */
  have: number
  total: number
  /** What it still wants waits: whoever asked for it is out of space. */
  paused?: boolean
}

/** A season of a show that is wanted or in the library. */
export interface Season extends Omit<Progress, 'state'> {
  /** '' when nothing of it is wanted or in the library. */
  state: Progress['state'] | ''

  number: number
  /** This person asked for it. */
  asked: boolean
  canRemove: boolean
  /** Episodes neither wanted nor in the library, which asking for it gets. */
  notWanted: number
}

/** A movie or show in the library, as the requests page shows it. */
export interface Title extends Progress {
  id: number
  tmdbId: number
  kind: 'movie' | 'show'
  title: string
  year: number
  poster: string
  requestedAt?: string
  canRemove: boolean
  seasons?: Season[]
}

/** Bytes the files of what someone asked for take, and may take (0: no limit). */
export interface Space {
  used: number
  limit: number
}

export interface Library {
  mine: Title[]
  others: Title[]
  space: Space
}

/** Seerr's MediaStatus: 1 unknown, 3 processing, 4 partly available, 5 available. */
export interface MediaInfo {
  id: number
  status: number
  seasons: { seasonNumber: number; status: number }[]
}

export interface SearchResult {
  id: number
  mediaType: 'movie' | 'tv' | 'person'
  title?: string
  name?: string
  releaseDate?: string
  firstAirDate?: string
  posterPath?: string | null
  mediaInfo?: MediaInfo | null
}

export interface ShowDetails {
  id: number
  name: string
  seasons: { seasonNumber: number; name: string; episodeCount: number; airDate?: string | null }[]
  mediaInfo?: MediaInfo | null
}

/** The request failed: message is what unified said, in its own words. */
export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message)
  }
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response
  try {
    res = await fetch('../api/v1/' + path, {
      method,
      headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new ApiError("Can't reach unified. Check your connection and try again.", 0)
  }
  if (!res.ok) {
    let message = ''
    try {
      message = ((await res.json()) as { message?: string }).message ?? ''
    } catch {
      // not JSON
    }
    throw new ApiError(friendly(message, res.status), res.status)
  }
  if (res.status === 204) return undefined as T
  return res.json() as Promise<T>
}

/** Seerr's terse answers, said for someone who doesn't run the server. */
function friendly(message: string, status: number): string {
  if (/quota exceeded/i.test(message)) {
    return "You've asked for as much as you can for now. You can ask for more in a few days."
  }
  if (/already exists/i.test(message)) return "That's already been asked for."
  if (status === 401 && !message) return 'Sign in again to go on.'
  return message || `Something went wrong (${status}). Try again in a moment.`
}

export const posterURL = (path?: string | null) => (path ? `https://image.tmdb.org/t/p/w342${path}` : '')

export const api = {
  me: () => call<Me>('GET', 'auth/me'),
  signInOptions: () =>
    call<SignInOptions>('GET', 'unified/signin').catch(() => ({ front: false, oidc: false, password: false }) as SignInOptions),
  people: () => call<Person[]>('GET', 'unified/users').catch(() => [] as Person[]),
  personImage: (id: string) => `../api/v1/unified/users/${encodeURIComponent(id)}/image`,
  signIn: (username: string, password: string) => call<Me>('POST', 'auth/jellyfin', { username, password }),
  quickConnect: () => call<{ code: string; secret: string }>('POST', 'auth/jellyfin/quickconnect/initiate'),
  quickConnectDone: (secret: string) => call<Me>('POST', 'auth/jellyfin/quickconnect/authenticate', { secret }),
  signOut: () => call<void>('POST', 'auth/logout'),
  library: () => call<Library>('GET', 'unified/library'),
  remove: (id: number) => call<void>('DELETE', `unified/media/${id}`),
  wantSeason: (id: number, season: number) => call<void>('POST', `unified/media/${id}/seasons/${season}`),
  removeSeason: (id: number, season: number) => call<void>('DELETE', `unified/media/${id}/seasons/${season}`),
  search: (query: string) =>
    call<{ results: SearchResult[] }>('GET', `search?query=${encodeURIComponent(query)}&page=1`).then((r) =>
      r.results.filter((x) => x.mediaType !== 'person'),
    ),
  show: (tmdbId: number) => call<ShowDetails>('GET', `tv/${tmdbId}`),
  request: (mediaType: 'movie' | 'tv', mediaId: number, seasons?: number[]) =>
    call<unknown>('POST', 'request', { mediaType, mediaId, ...(seasons ? { seasons } : {}) }),
}
