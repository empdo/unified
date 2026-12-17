import type { DownloadFolder, Indexer, NameMatch, Naming, Profile, Quality, Transfer } from '../../api'

/** The settings as they are being edited. The page holds it, and each tab
 * gets the parts it shows and the functions that change them. */
export interface Form {
  tmdbKey: string
  traktClientId: string
  indexers: Keyed<Indexer>[]
  prowlarrUrl: string
  prowlarrApiKey: string
  quality: Quality
  profiles: Keyed<Profile>[]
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
  episodeNumbering: 'tmdb' | 'tvdb'
  strmUrl: string
  naming: Naming
  subtitles: { languages: string; openSubtitlesKey: string; openSubtitlesUser: string; openSubtitlesPassword: string; subdlKey: string }
  transfer: Transfer
  newPassword: string
  removePassword: boolean
  /** The OIDC sign-in, with its users as typed: comma-separated. */
  oidc: {
    issuer: string
    clientId: string
    clientSecret: string
    users: string
    redirectUrl: string
    name: string
    jellyfinNames: Keyed<NameMatch>[]
  }
}

/** Whether a form's OIDC sign-in is on: it needs both an issuer and a client ID. */
export const oidcOn = (o: Form['oidc']) => !!o.issuer.trim() && !!o.clientId.trim()

/** A row of a list in the form, with a key of its own in the page: React
 * keys and the state of a row follow the row, not its place in the list.
 * Never sent to the server. */
export type Keyed<T> = T & { rowId: string }

/** The keys of rows as they were loaded, by place. */
export const keyRows = <T,>(rows: T[]): Keyed<T>[] => rows.map((row, i) => ({ ...row, rowId: `saved-${i}` }))

let added = 0
/** A key for a row added in the form. */
export const newRowId = () => `new-${++added}`

/** The rows without their keys, as the server takes them. */
export const unkeyRows = <T,>(rows: Keyed<T>[]): T[] => rows.map(({ rowId, ...row }) => row as T)

/** Changes some fields of a part of the form, leaving the rest as it was. */
export type Update<T> = (change: Partial<T>) => void

/** Counts and limits are whole numbers, never below 0. */
export const whole = (v: number) => Math.max(0, Math.round(v))
