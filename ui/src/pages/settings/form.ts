import type { DownloadFolder, Indexer, Naming, Profile, Quality, RequestLimits, Transfer } from '../../api'

/** The settings as they are being edited. The page holds it, and each tab
 * gets the parts it shows and the functions that change them. */
export interface Form {
  tmdbKey: string
  traktClientId: string
  indexers: Indexer[]
  quality: Quality
  profiles: Profile[]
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
  naming: Naming
  subtitles: { languages: string; openSubtitlesKey: string; openSubtitlesUser: string; openSubtitlesPassword: string; subdlKey: string }
  requests: RequestLimits
  transfer: Transfer
  newPassword: string
  removePassword: boolean
}

/** Changes some fields of a part of the form, leaving the rest as it was. */
export type Update<T> = (change: Partial<T>) => void

/** Counts and limits are whole numbers, never below 0. */
export const whole = (v: number) => Math.max(0, Math.round(v))
