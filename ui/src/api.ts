// Calls to the unified server's JSON API. The types of what it answers and
// reads are generated from the Go structs (api.gen.ts, by go generate
// ./internal/server); the calls are written here.

import type {
  Added,
  AddListRequest,
  AddMediaRequest,
  BlockEntry,
  BrowseList,
  CalendarResponse,
  Candidate,
  DiscoverResponse,
  FindResult,
  FoundSubtitles,
  FrontStory,
  HistoryResponse,
  Indexer,
  ItemSubtitles,
  JellyfinCheck,
  GrabRequest,
  JellyfinSignInRequest,
  JellyfinTestRequest,
  Kind,
  LibraryEntry,
  ListKind,
  ListsResponse,
  ListWant,
  MediaDetail,
  NotifyTestRequest,
  Me,
  Profile,
  ReleasesEvent,
  RequestUser,
  SavedSubtitle,
  ScanImportRequest,
  ScanResponse,
  ScanResult,
  ProwlarrCheck,
  ProwlarrSync,
  ProwlarrTestRequest,
  Settings,
  SetProfileRequest,
  SettingsUpdate,
  StatusResponse,
  StorageReport,
  StreamFiles,
  SubtitleJobResponse,
  SubtitleJobStart,
  SubtitleResult,
  SubtitleSearch,
  SyncResult,
  TestResult,
  UnblockRequest,
  Upgraded,
  UserLimits,
  WantRequest,
  Withdrawn,
} from './api.gen'

import { readNdjson } from './ndjson'

export type * from './api.gen'

// Signed out, or not set up yet: go to the page for it. The app is always at
// its root, so these relative paths work under any prefix. Anything else but
// success throws with the server's message.
async function check(res: Response): Promise<void> {
  const signIn = { oidc: 'auth/login', password: 'auth/password', setup: 'auth/setup', jellyfin: 'signin/' }[
    res.status === 401 ? (res.headers.get('X-Unified-Login') ?? '') : ''
  ]
  if (signIn) {
    window.location.href = signIn
    return new Promise<void>(() => {})
  }
  if (!res.ok) {
    let message = res.statusText
    try {
      const body = await res.json()
      // The app's API says error; the Seerr API, message.
      message = body.error ?? body.message ?? message
    } catch {
      // Not a JSON error body; keep the status text.
    }
    throw new Error(message)
  }
}

// Paths are relative, so the app works under any path prefix.
async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  await check(res)
  if (res.status === 204) return undefined as T
  return res.json() as Promise<T>
}

const q = (params: Record<string, string | number | undefined>) => {
  const s = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) if (v !== undefined) s.set(k, String(v))
  return s.toString()
}

export const api = {
  me: () => request<Me>('GET', 'api/me'),
  status: () => request<StatusResponse>('GET', 'api/status'),
  signOut: () => request<void>('POST', 'auth/logout'),
  itemSubtitles: (id: number) => request<ItemSubtitles>('GET', `api/items/${id}/subtitles`),
  searchSubtitles: (id: number, lang: string) =>
    request<SubtitleSearch>('GET', `api/items/${id}/subtitles/search?${q({ lang })}`),
  downloadSubtitle: (id: number, result: SubtitleResult) =>
    request<SavedSubtitle>('POST', `api/items/${id}/subtitles`, result),
  deleteSubtitle: (id: number, file: string) =>
    request<void>('DELETE', `api/items/${id}/subtitles/${encodeURIComponent(file)}`),
  findSubtitles: (id: number) =>
    request<FoundSubtitles>('POST', `api/items/${id}/subtitles/find`),
  /** Starts looking for the missing subtitles of a movie, a show, one season or one item. */
  findMediaSubtitles: (mediaId: number, only: { season?: number; item?: number } = {}) =>
    request<SubtitleJobStart>('POST', `api/media/${mediaId}/subtitles/find?${q(only)}`),
  subtitleJob: (mediaId: number) => request<SubtitleJobResponse>('GET', `api/media/${mediaId}/subtitles/job`),
  library: () => request<LibraryEntry[]>('GET', 'api/library'),
  media: (id: number) => request<MediaDetail>('GET', `api/media/${id}`),
  addMedia: (kind: Kind, tmdbId: number, wantAll: boolean, profile = '') =>
    request<Added>('POST', 'api/media', { kind, tmdbId, wantAll, profile } satisfies AddMediaRequest),
  /** A member asking for a movie, or seasons of a show as TMDB numbers them (showSeasons). */
  askFor: (kind: Kind, tmdbId: number, seasons?: number[]) =>
    request<Added>('POST', 'api/media', { kind, tmdbId, wantAll: kind === 'movie', ...(seasons ? { seasons } : {}) } satisfies AddMediaRequest),
  /** A show's seasons on TMDB, and which are wanted or in the library already, as asking for seasons numbers them. */
  showSeasons: (tmdbId: number) => request<ShowSeasons>('GET', `api/v1/tv/${tmdbId}`),
  /** Removes a season of a show, files and all (members: only one they alone asked for). */
  removeSeason: (id: number, season: number) => request<void>('DELETE', `api/media/${id}/seasons/${season}`),
  /** Takes back the viewer's request for everything of it others want too; nothing is deleted. */
  withdraw: (id: number) => request<Withdrawn>('DELETE', `api/media/${id}/request`),
  /** Takes back the viewer's request for a season others want too; nothing is deleted. */
  withdrawSeason: (id: number, season: number) =>
    request<Withdrawn>('DELETE', `api/media/${id}/seasons/${season}/request`),
  profiles: () => request<Profile[]>('GET', 'api/profiles'),
  setProfile: (mediaId: number, profile: string) => request<void>('PUT', `api/media/${mediaId}/profile`, { profile } satisfies SetProfileRequest),
  /** Wants files in the library again in the profile's best resolution; they stay until replaced. */
  upgradeMedia: (mediaId: number, season?: number) =>
    request<Upgraded>('POST', `api/media/${mediaId}/upgrade?${q({ season })}`),
  /** Removes from the library; with deleteFiles its files are deleted too. */
  removeMedia: (id: number, deleteFiles: boolean) =>
    request<void>('DELETE', `api/media/${id}${deleteFiles ? '?files=1' : ''}`),
  /** Deletes the files but keeps it in the library, no longer wanted. */
  deleteFiles: (id: number) => request<void>('DELETE', `api/media/${id}/files`),
  wantSeason: (id: number, season: number, want: boolean) =>
    request<void>('POST', `api/media/${id}/seasons/${season}`, { want } satisfies WantRequest),
  wantItem: (id: number, want: boolean) => request<void>('POST', `api/items/${id}`, { want } satisfies WantRequest),
  /** Deletes a season's episode files, stopping their downloads, and stops wanting them. */
  deleteSeasonFiles: (id: number, season: number) => request<void>('DELETE', `api/media/${id}/seasons/${season}/files`),
  /** Stops a season's downloads, deleting what they downloaded, and stops wanting its missing episodes. */
  cancelSeason: (id: number, season: number) => request<void>('POST', `api/media/${id}/seasons/${season}/cancel`),
  /** Deletes one episode's file, and stops wanting it. */
  deleteItemFiles: (id: number) => request<void>('DELETE', `api/items/${id}/files`),
  find: (kind: Kind, query: string) => request<FindResult[]>('GET', `api/find?${q({ kind, q: query })}`),
  /**
   * Searches the indexers for a movie, episode or season, calling onEvent as
   * each indexer answers, and resolves when the search is over. Indexers that
   * failed lately are skipped, except those named in anyway.
   */
  releases: async (
    media: number,
    season: number | undefined,
    episode: number | undefined,
    anyway: string[],
    onEvent: (event: ReleasesEvent) => void,
    signal?: AbortSignal,
  ): Promise<void> => {
    const asked = anyway.map((n) => `&anyway=${encodeURIComponent(n)}`).join('')
    const res = await fetch(`api/releases?${q({ media, season, episode })}${asked}`, { signal })
    await check(res)
    if (!res.body) throw new Error('This browser cannot read the releases as they arrive.')
    await readNdjson<ReleasesEvent>(res.body, onEvent)
  },
  /** Episode 0 grabs for a whole season; a movie needs neither. */
  grab: (media: number, season: number, episode: number, c: Candidate) =>
    request<void>('POST', 'api/releases/grab', {
      media,
      season,
      episode,
      title: c.title,
      link: c.link,
      indexer: c.indexer,
    } satisfies GrabRequest),
  searchNow: () => request<void>('POST', 'api/search'),
  failDownload: (id: number) => request<void>('POST', `api/downloads/${id}/fail`),
  /** A running download's video files, with links to play them while it downloads. */
  streamFiles: (id: number) => request<StreamFiles>('GET', `api/downloads/${id}/stream`),
  blocklist: () => request<BlockEntry[]>('GET', 'api/blocklist'),
  unblock: (names: string[]) => request<void>('POST', 'api/blocklist/remove', { names } satisfies UnblockRequest),
  settings: () => request<Settings>('GET', 'api/settings'),
  saveSettings: (s: SettingsUpdate) => request<void>('PUT', 'api/settings', s),
  users: () => request<RequestUser[]>('GET', 'api/users'),
  saveUser: (id: number, spaceGB: number | null) => request<void>('PUT', `api/users/${id}`, { spaceGB } satisfies UserLimits),
  testProwlarr: (url: string, apiKey: string) =>
    request<ProwlarrCheck>('POST', 'api/prowlarr/test', { url, apiKey } satisfies ProwlarrTestRequest),
  syncProwlarr: () => request<ProwlarrSync>('POST', 'api/prowlarr/sync'),
  testIndexer: (ix: Indexer) => request<TestResult>('POST', 'api/indexers/test', ix),
  storage: (fresh = false) => request<StorageReport>('GET', `api/storage${fresh ? '?fresh=1' : ''}`),
  testNotify: (url: string) => request<TestResult>('POST', 'api/notify/test', { url } satisfies NotifyTestRequest),
  setJellyfinSignIn: (on: boolean) => request<void>('PUT', 'api/login/jellyfin', { on } satisfies JellyfinSignInRequest),
  testJellyfin: (url: string, apiKey: string) => request<JellyfinCheck>('POST', 'api/jellyfin/test', { url, apiKey } satisfies JellyfinTestRequest),
  frontPage: () => request<FrontStory[]>('GET', 'api/frontpage'),
  /** The episodes airing from one date to another (2025-01-31), both included, in the order they air. */
  calendar: (from: string, to: string) =>
    request<CalendarResponse>('GET', `api/calendar?${q({ from, to })}`).then((r) => r.episodes),
  history: (p: { media?: number; before?: number; events?: string; limit?: number }) =>
    request<HistoryResponse>('GET', `api/history?${q(p)}`),
  /** Lists what the movie and TV folders hold, with TMDB matches; adds nothing. */
  scan: () => request<ScanResponse>('POST', 'api/scan'),
  scanImport: (choices: { kind: Kind; path: string; tmdbId: number }[], wantMissing: boolean) =>
    request<ScanResult[]>('POST', 'api/scan/import', { choices, wantMissing } satisfies ScanImportRequest),
  discover: (kind: Kind, list: BrowseList, page: number) =>
    request<DiscoverResponse>('GET', `api/discover?${q({ kind, list, page })}`),
  lists: () => request<ListsResponse>('GET', 'api/lists'),
  addList: (kind: ListKind, source: string, want: ListWant) =>
    request<SyncResult>('POST', 'api/lists', { kind, source, want } satisfies AddListRequest),
  removeList: (id: number) => request<void>('DELETE', `api/lists/${id}`),
  syncList: (id: number) => request<SyncResult>('POST', `api/lists/${id}/sync`),
}

/** A show's seasons as the Seerr API lists them; status 1 is neither wanted nor in the library. */
export interface ShowSeasons {
  seasons: { seasonNumber: number; name: string; episodeCount: number; airDate?: string | null }[]
  mediaInfo?: { id: number; seasons: { seasonNumber: number; status: number }[] } | null
}
