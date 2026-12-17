// Types and calls for the unified server's JSON API (api.go).

export type Kind = 'movie' | 'show'
export type ItemState = 'ignored' | 'wanted' | 'downloading' | 'imported'

export interface Progress {
  id: number
  mediaId: number
  name: string
  status: string
  hasInfo: boolean
  percent: number
  done: number
  total: number
  peers: number
  rate: number
  /** Bytes per second uploaded to peers. */
  upRate: number
  /** Bytes uploaded over all runs, and that as a multiple of the size. */
  uploaded: number
  ratio: number
  /** Peer connections over uTP and TCP. */
  utp: number
  tcp: number
  /** Connected peers with the whole torrent. */
  seeders: number
  /** Peers known of, connected or not. */
  known: number
  /** The largest share of the torrent (0 to 1) any connected peer has. */
  best: number
  /** When it started downloading (not while queued). */
  started?: string
  /** When it is given up on, and another release tried, unless it makes progress. */
  givesUpAt?: string
  /** A queued download's place in line, from 1. */
  position?: number
  /** A seed waiting for a seeding slot. */
  paused?: boolean
}

/** A video file of a running download that can be played before it finishes. */
export interface StreamFile {
  /** Its place in the torrent's files. */
  index: number
  name: string
  size: number
  /** Bytes downloaded so far. */
  done: number
  /** The link a player opens, relative to the app; it needs no sign-in. */
  url: string
}

/** A download's playable files, and all of them as an .m3u playlist (relative to the app). */
export interface StreamFiles {
  files: StreamFile[]
  playlist: string
}

/** A release never grabbed by itself while it is on the blocklist. */
export interface BlockEntry {
  name: string
  /** Why it failed; empty for entries from before reasons were kept. */
  reason: string
  /** When it was blocked, if known. */
  at?: string
  /** When it is let go, as peers may have it by then; absent when blocked for good. */
  until?: string
}

export interface Volume {
  /** The directories on this filesystem: Downloads, Movies, TV. */
  labels: string[]
  free: number
  total: number
  error?: string
}

export interface DiskStatus {
  volumes: Volume[]
  /** Free space for downloads once the active ones have finished. */
  available: number
  /** Space kept free; 0 when not checked. */
  minFree: number
  /** New downloads are held back for lack of space. */
  low: boolean
  /** With a limit on the download folder: the limit, and what it holds, in bytes. */
  downloadLimit?: number
  downloadUsed?: number
  error?: string
}

export interface FolderUsage {
  label: string
  path: string
  /** Bytes the folder takes on disk. */
  size: number
  /** Of size, files hardlinked elsewhere too (stored once). */
  linked: number
  files: number
  /** Top-level entries, largest first. */
  entries: { name: string; size: number }[]
  /** The disk the folder is on. */
  free: number
  total: number
  sameDiskAs: string[]
  error?: string
}

export interface StorageReport {
  folders: FolderUsage[]
  disk: DiskStatus
  measuredAt: string
}

export interface Status {
  active: Progress[]
  seeding: Progress[]
  log: string[]
  vpn: string
  vpnError: string
  /** The database's error while it can't be written to; unified keeps running and tries again. */
  dbError: string
  disk: DiskStatus
  /** What is being searched for on the indexers, and how many wanted items wait for a search. */
  search: { current: { mediaId: number; label: string } | null; queued: number }
  /** Downloads waiting for a slot, in order. */
  queued: Progress[]
  limits: {
    /** Bytes per second; 0 is no limit. */
    download: number
    upload: number
    /** The alternative limits are in force. */
    alt: boolean
    maxDownloads: number
    maxSeeds: number
  }
  transfer: TransferTotals
}

/** Torrent data moved: over all runs, since unified started, and how fast now. */
export interface TransferTotals {
  downloaded: number
  uploaded: number
  sessionDownloaded: number
  sessionUploaded: number
  /** Bytes per second, over all torrents. */
  downRate: number
  upRate: number
}

export type HistoryEventKind =
  | 'added'
  | 'scanned'
  | 'grabbed'
  | 'imported'
  | 'failed'
  | 'cancelled'
  | 'deleted'
  | 'removed'
  | 'seeded'
  | 'subtitle'
  | 'withdrawn'

export interface HistoryEvent {
  id: number
  at: string
  event: HistoryEventKind
  mediaId?: number
  /** What it was about: "Severance S02E03 - Who Is Alive?". */
  title: string
  /** The release, file or reason. */
  detail?: string
  /** The movie or show is still in the library. */
  inLibrary: boolean
}

export interface ScanMatch {
  tmdbId: number
  title: string
  year: number
  poster: string
  libraryId?: number
}

export interface ScanEntry {
  kind: Kind
  path: string
  name: string
  title: string
  year: number
  files: number
  size: number
  /** Shows: episodes told apart by file name, and files whose episode could not be told. */
  episodes: number
  unknown: string[]
  /** Video files the library has already. */
  known: number
  /** TMDB matches, best first. */
  matches: ScanMatch[]
  error?: string
}

export interface ScanResult {
  path: string
  mediaId?: number
  title?: string
  imported: number
  error?: string
}

export type ListKind = 'trakt-watchlist' | 'trakt-list' | 'tmdb-list'
export type ListWant = 'all' | 'first' | 'none'
export type BrowseList = 'trending' | 'popular' | 'top_rated' | 'upcoming'

export interface WatchList {
  id: number
  kind: ListKind
  source: string
  name: string
  want: ListWant
  syncedAt?: string
  lastError?: string
}

export interface SyncResult {
  id: number
  /** Titles added to the library. */
  added: string[]
  error?: string
}

export interface StatusResponse {
  status: Status
  recent: { id: number; name: string; state: string }[]
  tmdb: boolean
  indexers: number
  seedRatio: number
  /** Movies and episodes imported since midnight. */
  arrivedToday: number
  /** Who is signed in with OIDC or Jellyfin; empty with the password or none. */
  user: string
}

/** A movie or show that arrived recently, for the library's front page. */
export interface FrontStory extends MediaSummary {
  /** When the newest of it arrived. */
  at: string
  /** What arrived, newest first, as the history names it ("Severance S02E03 - Who Is Alive?"). */
  arrived: string[]
}

/** An episode of a show in the library, with the show, for the calendar. */
export interface CalendarEpisode extends Item {
  show: { id: number; title: string; poster: string }
}

/** Who is signed in to the web UI. */
export interface Me {
  /** Their users.id; 0 for the owner (the password, OIDC without Jellyfin accounts, or no sign-in). */
  id: number
  name: string
  /** All of unified is theirs to use; members only what is for them. */
  admin: boolean
  via: 'jellyfin' | 'password' | 'oidc' | ''
  /** For those signed in with Jellyfin, the space what they asked for takes; null for the owner. */
  space: Space | null
}

/** Bytes the files of what someone asked for take, and may take (0: no limit). */
export interface Space {
  used: number
  limit: number
}

/** What of a movie or show is the viewer's: what they asked for, and what they may remove or withdraw from. */
export interface Yours {
  /** They asked for some or all of it. */
  mine: boolean
  /** The seasons they asked for, numbered as the library numbers them. */
  mySeasons: number[]
  /** They may remove it, files and all: admins anything, members what only they asked for. */
  canRemove: boolean
  removableSeasons: number[]
  /** Seasons they asked for that others want too: withdrawing keeps them for the others. */
  withdrawableSeasons: number[]
  /** Everything of it they asked for, others want too: they may withdraw from all of it. */
  canWithdraw: boolean
  /** For admins alone, who asked for any of it; the owner is id 0, with no name. */
  requestedBy?: { id: number; name: string }[]
}

export interface MediaSummary {
  id: number
  kind: Kind
  tmdbId: number
  title: string
  year: number
  poster: string
  overview?: string
  counts: Partial<Record<ItemState, number>>
  /** Its quality profile's id; empty for the default one. */
  profile: string
  /** When something of it was last imported, if within the last week. */
  arrivedAt?: string
}

export interface Item {
  id: number
  /** In TheTVDB's numbering, which splits into seasons what TMDB keeps in one. */
  season: number
  episode: number
  /** TMDB's numbering, "S01E29", when it differs. */
  tmdb?: string
  title: string
  airDate: string
  state: ItemState
  path?: string
  /** The download bringing it, while it is downloading. */
  downloadId?: number
  /** Where the search for it stands, while it is wanted. */
  search?: { state: 'queued' | 'searching' | 'notFound'; at: string; note?: string }
  /** Its subtitles, once in the library. */
  subtitles?: Subtitles
}

/** A subtitle a video has: a file next to it, or a track inside it (no file). */
export interface SubtitleTrack {
  /** ISO 639-1, e.g. "sv"; empty when unknown. */
  language: string
  hearingImpaired: boolean
  forced: boolean
  file?: string
}

export interface Subtitles {
  tracks: SubtitleTrack[]
  /** Wanted languages it has no subtitle in. */
  missing: string[]
}

export interface ItemSubtitles extends Subtitles {
  title: string
  mediaId: number
  file: string
  /** Where the library expects the video when it is not there; empty when it is. */
  fileGone: string
  /** The wanted languages. */
  languages: string[]
  /** The subtitle sites set up, in the order they are tried. */
  providers: string[]
}

/** A subtitle a site has. */
export interface SubtitleResult {
  provider: string
  id: string
  language: string
  release: string
  hearingImpaired: boolean
  forced: boolean
  /** Made for a file identical to this one, so in sync with it. */
  hashMatch: boolean
  downloads: number
  season?: number
  episode?: number
  /** Below zero: for another episode, or forced. */
  score: number
}

export interface SubtitleSettings {
  languages: string[]
  openSubtitlesKey: string
  openSubtitlesUser: string
  openSubtitlesPassword: string
  subdlKey: string
}

/** Someone who signed in through the Seerr API, with their space limit and use. */
export interface RequestUser {
  id: number
  name: string
  admin: boolean
  /** GB the files of what they asked for may take; null for no limit. Admins have none. */
  spaceGB: number | null
  /** Bytes the files of what they asked for take. */
  spaceUsed: number
}

/** A movie or show as the library lists it. */
export type LibraryEntry = MediaSummary & Yours

export interface MediaDetail extends MediaSummary, Yours {
  movie?: Item
  seasons: { number: number; episodes: Item[] }[]
  /** The latest search for its missing subtitles, while running and a while after. */
  subtitleJob: SubtitleJob | null
  /** Files in the library not in the resolution its profile prefers most, by season (0 for a movie). */
  upgradable: Record<number, number>
  /** The resolution its profile prefers most. */
  bestResolution: string
}

/** A search for missing subtitles of a movie, a show, a season or one episode. */
export interface SubtitleJob {
  mediaId: number
  /** "the movie", "the show", "season 2", "S01E02", "3 new episodes" */
  what: string
  total: number
  done: number
  /** Subtitles saved. */
  found: number
  /** Items the sites could not be asked for. */
  failed: number
  /** What it does now: "S01E03: searching OpenSubtitles". */
  now?: string
  lastError?: string
  running: boolean
  started: string
  finished?: string
}

export interface FindResult {
  tmdbId: number
  title: string
  year: number
  poster: string
  overview: string
  libraryId?: number
}

export interface Candidate {
  title: string
  indexer: string
  size: number
  seeders: number
  resolution: string
  source: string
  codec: string
  group: string
  /** "HDR", "DV HDR" or "DV". */
  hdr?: string
  /** Languages it names ("SV"), "DUBBED", "PROPER". */
  tags: string[]
  reject?: string
  link: string
}

export interface Releases {
  query: string
  errors: string[]
  candidates: Candidate[]
}

export interface Indexer {
  name: string
  url: string
  apiKey: string
  /** Seconds to wait for an answer; 0 is the default (90). */
  timeoutSeconds: number
  /** Seed ratio of its own; null uses the global one. */
  seedRatio: number | null
  /** Hours to seed at least, of its own; null uses the global ones. */
  minSeedHours: number | null
}

/** A quality profile: resolutions, most preferred first, and the largest releases accepted. */
export interface Profile {
  /** Empty for a new one: the server makes it from the name. */
  id: string
  name: string
  resolutions: string[]
  maxMovieGB: number
  maxEpisodeGB: number
  /** Largest release in MB per minute of runtime; 0 is none. Used instead of the GB sizes where the runtime is known. */
  maxMovieMBPerMinute: number
  maxEpisodeMBPerMinute: number
  /** A resolution to keep looking for after one less preferred was downloaded; empty: none. */
  upgradeUntil: string
  /** Replace a WEB file of the preferred resolution with a BluRay release. */
  upgradeToBluRay: boolean
  /** Replace a file without HDR with an HDR release of its resolution. */
  upgradeToHDR: boolean
}

export interface Quality {
  resolutions: string[]
  preferCodecs: string[]
  maxMovieGB: number
  maxEpisodeGB: number
  minSeeders: number
  /** ISO 639-1 codes; releases naming one (NORDiC, SWEDiSH, Swesub …) rank higher. */
  preferLanguages: string[]
  /** Rank dubbed releases below all others. */
  avoidDubbed: boolean
  /** Release groups never taken, such as those known for upscales. */
  blockedGroups: string[]
  /** Take any 2160p release, not only those with a sign they were made in 4K. */
  allowUnverified4K: boolean
}

/** Speed limits in KiB/s and counts; 0 is no limit. */
export interface Transfer {
  maxDownloadKBps: number
  maxUploadKBps: number
  altDownloadKBps: number
  altUploadKBps: number
  /** "08:00-23:00", or empty for none. */
  altSchedule: string
  maxActiveDownloads: number
  maxActiveSeeds: number
  maxConnections: number
}

export interface Settings {
  profiles: Profile[]
  tmdbKey: string
  traktClientId: string
  indexers: Indexer[]
  quality: Quality
  /** 0 means no limit. */
  seedRatio: number
  seedWhileInLibrary: boolean
  /** 0 means no limit. */
  seedDays: number
  /** 0 means no minimum. */
  minSeedHours: number
  /** 0 turns the free space check off. */
  minFreeGB: number
  downloadFolder: DownloadFolder
  notifyURL: string
  /** Shell command run after each import; set in the config file only, so read-only here. */
  onImportCommand: string
  /** Receives a JSON POST about each imported file; empty: none. */
  onImportUrl: string
  /** Jellyfin server whose users may request through the Seerr API; empty: off. */
  jellyfinUrl: string
  /** Lets unified tell Jellyfin about new and deleted files; empty: it doesn't. */
  jellyfinApiKey: string
  /** Web apps on other sites that may call the Seerr API from a browser, e.g. "https://mako.example.com". */
  seerrOrigins: string[]
  /** How episode files are numbered: as TMDB (Jellyfin's default) or TheTVDB. */
  episodeNumbering: 'tmdb' | 'tvdb'
  /** unified's address as Jellyfin and its apps reach it, for .strm files of what is downloading; empty: none. */
  strmUrl: string
  naming: Naming
  subtitles: SubtitleSettings
  transfer: Transfer
  passwordSet: boolean
  passwordFromEnv: boolean
  /** People sign in with Jellyfin: its admins get all of unified, everyone else what members may. */
  jellyfinSignIn: boolean
  /** The OIDC provider the web UI signs in with; empty when the password is used. */
  oidcIssuer: string
  /** The OIDC sign-in as the config file has it. */
  oidc: OIDCSettings
  fixed: {
    dataDir: string
    downloadDir: string
    moviesDir: string
    tvDir: string
    listenPort: number
    vpnInterface: string
    vpnFromEnv: boolean
    configPath: string
    /** How many daily backups of the database are kept; 0: backups are off. */
    backupKeep: number
    /** When the newest backup was made, RFC 3339; empty: none yet. */
    lastBackup: string
    /** Events older than this many days are deleted from the history; 0: kept for good. */
    historyDays: number
  }
}

/** Signing in with an OpenID Connect provider, such as Pocket ID. Off unless both issuer and client ID are set. */
export interface OIDCSettings {
  issuer: string
  clientId: string
  clientSecret: string
  /** Who may sign in, by email or user name; empty: anyone the provider signs in. */
  users: string[]
  /** Where the provider sends people back; empty: the address unified is opened at, plus /auth/callback. */
  redirectUrl: string
  /** Optional: the provider's name on the sign-in page ("Sign in with Pocket ID"); empty says "single sign-on". */
  name: string
  /** With Jellyfin accounts: provider user names and the Jellyfin account each signs in as, where they differ. */
  jellyfinNames: NameMatch[]
}

/** A provider's user name and the Jellyfin account it signs in as. */
export interface NameMatch {
  provider: string
  jellyfin: string
}

export interface SettingsUpdate {
  profiles: Profile[]
  tmdbKey: string
  traktClientId: string
  indexers: Indexer[]
  quality: Quality
  seedRatio: number
  seedWhileInLibrary: boolean
  seedDays: number
  minSeedHours: number
  minFreeGB: number
  downloadFolder: DownloadFolder
  notifyURL: string
  onImportUrl: string
  jellyfinUrl: string
  jellyfinApiKey: string
  /** Omitted: unchanged. */
  seerrOrigins?: string[]
  episodeNumbering: 'tmdb' | 'tvdb'
  /** unified's address as Jellyfin and its apps reach it, for .strm files of what is downloading; empty: none. */
  strmUrl: string
  naming: Naming
  subtitles: SubtitleSettings
  transfer: Transfer
  /** Omitted: unchanged. Empty string: remove the password. */
  password?: string
  /** Omitted: unchanged. An empty issuer and client ID turn OIDC off. */
  oidc?: OIDCSettings
}

// Paths are relative, so the app works under any path prefix.
async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  // Signed out, or not set up yet: go to the page for it. The app is always
  // at its root, so these relative paths work under any prefix.
  const signIn = { oidc: 'auth/login', password: 'auth/password', setup: 'auth/setup', jellyfin: 'signin/' }[
    res.status === 401 ? (res.headers.get('X-Unified-Login') ?? '') : ''
  ]
  if (signIn) {
    window.location.href = signIn
    return new Promise<T>(() => {})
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
    request<{ results: SubtitleResult[]; errors: string[] }>('GET', `api/items/${id}/subtitles/search?${q({ lang })}`),
  downloadSubtitle: (id: number, result: SubtitleResult) =>
    request<{ file: string }>('POST', `api/items/${id}/subtitles`, result),
  deleteSubtitle: (id: number, file: string) =>
    request<void>('DELETE', `api/items/${id}/subtitles/${encodeURIComponent(file)}`),
  findSubtitles: (id: number) =>
    request<{ found: string[]; missing: string[] }>('POST', `api/items/${id}/subtitles/find`),
  /** Starts looking for the missing subtitles of a movie, a show, one season or one item. */
  findMediaSubtitles: (mediaId: number, only: { season?: number; item?: number } = {}) =>
    request<{ job: SubtitleJob | null; message?: string }>('POST', `api/media/${mediaId}/subtitles/find?${q(only)}`),
  subtitleJob: (mediaId: number) => request<{ job: SubtitleJob | null }>('GET', `api/media/${mediaId}/subtitles/job`),
  library: () => request<LibraryEntry[]>('GET', 'api/library'),
  media: (id: number) => request<MediaDetail>('GET', `api/media/${id}`),
  addMedia: (kind: Kind, tmdbId: number, wantAll: boolean, profile = '') =>
    request<{ id: number }>('POST', 'api/media', { kind, tmdbId, wantAll, profile }),
  /** A member asking for a movie, or seasons of a show as TMDB numbers them (showSeasons). */
  askFor: (kind: Kind, tmdbId: number, seasons?: number[]) =>
    request<{ id: number }>('POST', 'api/media', { kind, tmdbId, wantAll: kind === 'movie', ...(seasons ? { seasons } : {}) }),
  /** A show's seasons on TMDB, and which are wanted or in the library already, as asking for seasons numbers them. */
  showSeasons: (tmdbId: number) => request<ShowSeasons>('GET', `api/v1/tv/${tmdbId}`),
  /** Removes a season of a show, files and all (members: only one they alone asked for). */
  removeSeason: (id: number, season: number) => request<void>('DELETE', `api/media/${id}/seasons/${season}`),
  /** Takes back the viewer's request for everything of it others want too; nothing is deleted. */
  withdraw: (id: number) => request<{ done: 'withdrawn' }>('DELETE', `api/media/${id}/request`),
  /** Takes back the viewer's request for a season others want too; nothing is deleted. */
  withdrawSeason: (id: number, season: number) =>
    request<{ done: 'withdrawn' }>('DELETE', `api/media/${id}/seasons/${season}/request`),
  profiles: () => request<Profile[]>('GET', 'api/profiles'),
  setProfile: (mediaId: number, profile: string) => request<void>('PUT', `api/media/${mediaId}/profile`, { profile }),
  /** Wants files in the library again in the profile's best resolution; they stay until replaced. */
  upgradeMedia: (mediaId: number, season?: number) =>
    request<{ items: number }>('POST', `api/media/${mediaId}/upgrade?${q({ season })}`),
  /** Removes from the library; with deleteFiles its files are deleted too. */
  removeMedia: (id: number, deleteFiles: boolean) =>
    request<void>('DELETE', `api/media/${id}${deleteFiles ? '?files=1' : ''}`),
  /** Deletes the files but keeps it in the library, no longer wanted. */
  deleteFiles: (id: number) => request<void>('DELETE', `api/media/${id}/files`),
  wantSeason: (id: number, season: number, want: boolean) =>
    request<void>('POST', `api/media/${id}/seasons/${season}`, { want }),
  wantItem: (id: number, want: boolean) => request<void>('POST', `api/items/${id}`, { want }),
  /** Deletes a season's episode files, stopping their downloads, and stops wanting them. */
  deleteSeasonFiles: (id: number, season: number) => request<void>('DELETE', `api/media/${id}/seasons/${season}/files`),
  /** Stops a season's downloads, deleting what they downloaded, and stops wanting its missing episodes. */
  cancelSeason: (id: number, season: number) => request<void>('POST', `api/media/${id}/seasons/${season}/cancel`),
  /** Deletes one episode's file, and stops wanting it. */
  deleteItemFiles: (id: number) => request<void>('DELETE', `api/items/${id}/files`),
  find: (kind: Kind, query: string) => request<FindResult[]>('GET', `api/find?${q({ kind, q: query })}`),
  releases: (media: number, season?: number, episode?: number) =>
    request<Releases>('GET', `api/releases?${q({ media, season, episode })}`),
  /** Episode 0 grabs for a whole season; a movie needs neither. */
  grab: (media: number, season: number, episode: number, c: Candidate) =>
    request<void>('POST', 'api/releases/grab', { media, season, episode, title: c.title, link: c.link, indexer: c.indexer }),
  searchNow: () => request<void>('POST', 'api/search'),
  failDownload: (id: number) => request<void>('POST', `api/downloads/${id}/fail`),
  /** A running download's video files, with links to play them while it downloads. */
  streamFiles: (id: number) => request<StreamFiles>('GET', `api/downloads/${id}/stream`),
  blocklist: () => request<BlockEntry[]>('GET', 'api/blocklist'),
  unblock: (names: string[]) => request<void>('POST', 'api/blocklist/remove', { names }),
  settings: () => request<Settings>('GET', 'api/settings'),
  saveSettings: (s: SettingsUpdate) => request<void>('PUT', 'api/settings', s),
  users: () => request<RequestUser[]>('GET', 'api/users'),
  saveUser: (id: number, spaceGB: number | null) => request<void>('PUT', `api/users/${id}`, { spaceGB }),
  testIndexer: (ix: Indexer) => request<{ ok: boolean; error?: string }>('POST', 'api/indexers/test', ix),
  storage: (fresh = false) => request<StorageReport>('GET', `api/storage${fresh ? '?fresh=1' : ''}`),
  testNotify: (url: string) => request<{ ok: boolean; error?: string }>('POST', 'api/notify/test', { url }),
  setJellyfinSignIn: (on: boolean) => request<void>('PUT', 'api/login/jellyfin', { on }),
  testJellyfin: (url: string, apiKey: string) => request<JellyfinCheck>('POST', 'api/jellyfin/test', { url, apiKey }),
  frontPage: () => request<FrontStory[]>('GET', 'api/frontpage'),
  /** The episodes airing from one date to another (2025-01-31), both included, in the order they air. */
  calendar: (from: string, to: string) =>
    request<{ episodes: CalendarEpisode[] }>('GET', `api/calendar?${q({ from, to })}`).then((r) => r.episodes),
  history: (p: { media?: number; before?: number; events?: string; limit?: number }) =>
    request<{ events: HistoryEvent[]; more: boolean }>('GET', `api/history?${q(p)}`),
  /** Lists what the movie and TV folders hold, with TMDB matches; adds nothing. */
  scan: () => request<{ entries: ScanEntry[]; moviesDir: string; tvDir: string }>('POST', 'api/scan'),
  scanImport: (choices: { kind: Kind; path: string; tmdbId: number }[], wantMissing: boolean) =>
    request<ScanResult[]>('POST', 'api/scan/import', { choices, wantMissing }),
  discover: (kind: Kind, list: BrowseList, page: number) =>
    request<{ results: FindResult[]; pages: number }>('GET', `api/discover?${q({ kind, list, page })}`),
  lists: () => request<{ lists: WatchList[]; trakt: boolean }>('GET', 'api/lists'),
  addList: (kind: ListKind, source: string, want: ListWant) =>
    request<SyncResult>('POST', 'api/lists', { kind, source, want }),
  removeList: (id: number) => request<void>('DELETE', `api/lists/${id}`),
  syncList: (id: number) => request<SyncResult>('POST', `api/lists/${id}/sync`),
}

/** A show's seasons as the Seerr API lists them; status 1 is neither wanted nor in the library. */
export interface ShowSeasons {
  seasons: { seasonNumber: number; name: string; episodeCount: number; airDate?: string | null }[]
  mediaInfo?: { id: number; seasons: { seasonNumber: number; status: number }[] } | null
}

/** Whether a Jellyfin address and API key work, and where Jellyfin has unified's folders. */
export interface JellyfinCheck {
  ok: boolean
  error?: string
  server?: string
  version?: string
  /** Jellyfin's folder for unified's movies, or shows; empty when it can't tell. */
  movies: string
  tv: string
}

/** A limit on the download folder, as when it is on an SSD and the library on an HDD. */
export interface DownloadFolder {
  /** GB; 0 is no limit. */
  maxGB: number
  /** When full, new downloads wait rather than seeding stopping early. */
  wait: boolean
}

/** How library folders and files are named, as patterns of {Title}, {Year}, {Season:00} … */
export interface Naming {
  showFolder: string
  seasonFolder: string
  episodeFile: string
  movieFolder: string
  movieFile: string
}
