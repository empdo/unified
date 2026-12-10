import { useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { api, type DownloadFolder, type Indexer, type JellyfinCheck, type Naming, type OwnLimits, type Profile, type Quality, type RequestLimits, type RequestUser, type Settings, type Transfer } from '../api'
import { Notice, Spinner } from '../components'
import { useAction, useData } from '../hooks'
import { StatusContext } from '../status'
import { href } from '../router'

const RESOLUTIONS = ['2160p', '1080p', '720p', '576p', '480p']

interface Form {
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

const toForm = (s: Settings): Form => ({
  tmdbKey: s.tmdbKey,
  traktClientId: s.traktClientId,
  indexers: s.indexers,
  quality: s.quality,
  profiles: s.profiles,
  seedRatio: s.seedRatio,
  seedWhileInLibrary: s.seedWhileInLibrary,
  seedDays: s.seedDays,
  minSeedHours: s.minSeedHours,
  minFreeGB: s.minFreeGB,
  downloadFolder: s.downloadFolder,
  notifyURL: s.notifyURL,
  onImportUrl: s.onImportUrl,
  jellyfinUrl: s.jellyfinUrl,
  jellyfinApiKey: s.jellyfinApiKey,
  episodeNumbering: s.episodeNumbering,
  naming: s.naming,
  subtitles: { ...s.subtitles, languages: s.subtitles.languages.join(', ') },
  requests: s.requests,
  transfer: s.transfer,
  newPassword: '',
  removePassword: false,
})

// The groups of settings, each on a page of its own, with the form fields
// whose changes it holds.
const TABS = [
  { id: 'sources', label: 'Sources', hint: 'Indexers, TMDB, Trakt', keys: ['indexers', 'tmdbKey', 'traktClientId'] },
  { id: 'quality', label: 'Quality', hint: 'Profiles, codecs, sizes', keys: ['quality', 'profiles'] },
  { id: 'downloads', label: 'Downloads', hint: 'Seeding, speed, storage', keys: ['seedRatio', 'seedWhileInLibrary', 'seedDays', 'minSeedHours', 'transfer', 'minFreeGB', 'downloadFolder'] },
  { id: 'subtitles', label: 'Subtitles', hint: 'Languages, sites', keys: ['subtitles'] },
  { id: 'notifications', label: 'Notifications', hint: 'ntfy, Discord, after import', keys: ['notifyURL', 'onImportUrl'] },
  { id: 'jellyfin', label: 'Jellyfin', hint: 'Requests, library updates', keys: ['jellyfinUrl', 'jellyfinApiKey', 'episodeNumbering', 'naming', 'requests'] },
  { id: 'login', label: 'Login', hint: 'Password, OIDC', keys: ['newPassword', 'removePassword'] },
  { id: 'system', label: 'System', hint: 'Folders, ports', keys: [] },
] as const satisfies readonly { id: string; label: string; hint: string; keys: readonly (keyof Form)[] }[]

export default function SettingsPage({ tab: tabId }: { tab?: string }) {
  const tab = TABS.find((t) => t.id === tabId) ?? TABS[0]
  const settings = useData(api.settings, [])
  const user = useContext(StatusContext)?.user ?? ''
  const [form, setForm] = useState<Form>()
  const [saved, setSaved] = useState(false)
  const save = useAction()

  useEffect(() => {
    if (settings.data) setForm(toForm(settings.data))
  }, [settings.data])

  // A new group starts at the top, not halfway down the last one, and its
  // tab is in view in the row of tabs on a phone.
  const firstTab = useRef(tab.id)
  const nav = useRef<HTMLElement>(null)
  useEffect(() => {
    if (tab.id !== firstTab.current) window.scrollTo({ top: 0 })
    firstTab.current = tab.id
    const center = () => {
      const row = nav.current
      const current = row?.querySelector<HTMLElement>('[aria-current="page"]')
      if (row && current && row.scrollWidth > row.clientWidth) {
        const offset = current.getBoundingClientRect().left - row.getBoundingClientRect().left
        row.scrollLeft += offset - (row.clientWidth - current.offsetWidth) / 2
      }
    }
    center()
    // The tabs widen once their font has loaded: center again then.
    const current = nav.current?.querySelector('[aria-current="page"]')
    if (!current || typeof ResizeObserver === 'undefined') return
    const watch = new ResizeObserver(center)
    watch.observe(current)
    return () => watch.disconnect()
  }, [tab.id, form !== undefined])

  if (settings.error) return <Notice kind="error">{settings.error}</Notice>
  if (!form || !settings.data) return <Spinner label="Loading settings…" />
  const s = settings.data
  const saved0 = toForm(s)
  const dirty = JSON.stringify(form) !== JSON.stringify(saved0)

  const update = (change: Partial<Form>) => {
    setForm({ ...form, ...change })
    setSaved(false)
  }
  const updateQuality = (change: Partial<Quality>) => update({ quality: { ...form.quality, ...change } })
  const updateTransfer = (change: Partial<Transfer>) => update({ transfer: { ...form.transfer, ...change } })
  const updateSubs = (change: Partial<Form['subtitles']>) => update({ subtitles: { ...form.subtitles, ...change } })
  const updateNaming = (change: Partial<Naming>) => update({ naming: { ...form.naming, ...change } })
  const updateRequests = (change: Partial<RequestLimits>) => update({ requests: { ...form.requests, ...change } })
  const whole = (v: number) => Math.max(0, Math.round(v))

  const submit = async () => {
    const ok = await save.run(() =>
      api.saveSettings({
        tmdbKey: form.tmdbKey.trim(),
        traktClientId: form.traktClientId.trim(),
        indexers: form.indexers.map((ix) => ({ ...ix, name: ix.name.trim(), url: ix.url.trim(), apiKey: ix.apiKey.trim() })),
        quality: {
          ...form.quality,
          resolutions: form.profiles[0]?.resolutions ?? [],
          maxMovieGB: form.profiles[0]?.maxMovieGB ?? 0,
          maxEpisodeGB: form.profiles[0]?.maxEpisodeGB ?? 0,
        },
        profiles: form.profiles.map((p) => ({ ...p, name: p.name.trim() })),
        seedRatio: form.seedRatio,
        seedWhileInLibrary: form.seedWhileInLibrary,
        seedDays: form.seedDays,
        minSeedHours: form.minSeedHours,
        minFreeGB: form.minFreeGB,
        downloadFolder: form.downloadFolder,
        notifyURL: form.notifyURL.trim(),
        onImportUrl: form.onImportUrl.trim(),
        jellyfinUrl: form.jellyfinUrl.trim(),
        jellyfinApiKey: form.jellyfinApiKey.trim(),
        episodeNumbering: form.episodeNumbering,
        naming: form.naming,
        subtitles: {
          ...form.subtitles,
          languages: form.subtitles.languages.split(/[\s,]+/).filter(Boolean),
          openSubtitlesKey: form.subtitles.openSubtitlesKey.trim(),
          openSubtitlesUser: form.subtitles.openSubtitlesUser.trim(),
          subdlKey: form.subtitles.subdlKey.trim(),
        },
        requests: form.requests,
        transfer: { ...form.transfer, altSchedule: form.transfer.altSchedule.trim() },
        password: form.removePassword ? '' : form.newPassword || undefined,
      }),
    )
    if (ok) {
      setSaved(true)
      settings.reload()
    }
  }

  return (
    <div className="settings">
      <div className="page-head">
        <h1>Settings</h1>
      </div>

      <div className="settings-layout">
        <nav className="settings-nav" aria-label="Settings" ref={nav}>
          {TABS.map((t) => {
            const changed = t.keys.some((k) => JSON.stringify(form[k]) !== JSON.stringify(saved0[k]))
            return (
              <a key={t.id} href={href(`/settings/${t.id}`)} aria-current={t.id === tab.id ? 'page' : undefined}>
                <span className="settings-nav-label">
                  {t.label}
                  {changed && <span className="settings-dot" title="Unsaved changes" aria-label="unsaved changes" />}
                </span>
                <span className="settings-nav-hint">{t.hint}</span>
              </a>
            )
          })}
        </nav>
        <div className="settings-content">
          {tab.id === 'sources' && (
            <>
            <Section title="Indexers" hint="Torznab indexers, for example one per site in Prowlarr: http://host:9696/<id>/api">
              {form.indexers.length === 0 && <p className="muted">No indexers yet.</p>}
              {form.indexers.map((ix, i) => (
                <IndexerRow
                  key={i}
                  indexer={ix}
                  onChange={(next) => update({ indexers: form.indexers.map((x, j) => (j === i ? next : x)) })}
                  onRemove={() => update({ indexers: form.indexers.filter((_, j) => j !== i) })}
                />
              ))}
              <button
                className="button"
                onClick={() => update({ indexers: [...form.indexers, { name: '', url: '', apiKey: '', timeoutSeconds: 0 }] })}
              >
                Add indexer
              </button>
            </Section>

            <Section title="Metadata" hint="Titles, episode lists and posters come from TMDB.">
              <Field label="TMDB API key" help="Free from themoviedb.org → Settings → API." group>
                <SecretInput label="TMDB API key" value={form.tmdbKey} onChange={(v) => update({ tmdbKey: v })} />
              </Field>
              <Field
                label="Trakt client ID"
                help={
                  <>
                    Only for importing Trakt watchlists and lists on the Discover page. Create a free API app at{' '}
                    <a href="https://trakt.tv/oauth/applications/new" target="_blank" rel="noreferrer">
                      trakt.tv/oauth/applications
                    </a>{' '}
                    (any redirect URI works, e.g. urn:ietf:wg:oauth:2.0:oob) and paste its Client ID.
                  </>
                }
                group
              >
                <SecretInput
                  label="Trakt client ID"
                  value={form.traktClientId}
                  onChange={(v) => update({ traktClientId: v })}
                />
              </Field>
            </Section>
            </>
          )}
          {tab.id === 'quality' && (
            <>
            <Section
              title="Quality profiles"
              hint="Each movie and show has one, chosen when adding it or on its page. The first is the default. A profile's resolutions are tried in order, so 2160p then 1080p takes 1080p when there is no 2160p."
            >
              {form.profiles.map((p, i) => (
                <ProfileEditor
                  key={i}
                  profile={p}
                  isDefault={i === 0}
                  onChange={(next) => update({ profiles: form.profiles.map((x, j) => (j === i ? next : x)) })}
                  onDefault={() => update({ profiles: [p, ...form.profiles.filter((_, j) => j !== i)] })}
                  onRemove={
                    form.profiles.length > 1
                      ? () => update({ profiles: form.profiles.filter((_, j) => j !== i) })
                      : undefined
                  }
                />
              ))}
              <button
                className="button"
                onClick={() =>
                  update({
                    profiles: [
                      ...form.profiles,
                      { id: '', name: '', resolutions: ['1080p'], upgradeUntil: '', upgradeToBluRay: false, upgradeToHDR: false, maxMovieGB: form.profiles[0]?.maxMovieGB ?? 0, maxEpisodeGB: form.profiles[0]?.maxEpisodeGB ?? 0 },
                    ],
                  })
                }
              >
                Add profile
              </button>
            </Section>

            <Section title="For every profile" hint="Which releases are preferred, whatever the profile.">
              <Field label="Preferred codecs" help="Comma-separated. Releases with one of these rank higher.">
                <input
                  value={form.quality.preferCodecs.join(', ')}
                  onChange={(e) =>
                    updateQuality({
                      preferCodecs: e.target.value
                        .split(',')
                        .map((c) => c.trim())
                        .filter(Boolean),
                    })
                  }
                />
              </Field>
              <Field
                label="Preferred release languages"
                help="Two-letter codes, such as sv. Releases naming one (NORDiC, SWEDiSH, Swesub …) rank just after resolution: they often have subtitles or audio in it."
              >
                <input
                  value={form.quality.preferLanguages.join(', ')}
                  onChange={(e) =>
                    updateQuality({
                      preferLanguages: e.target.value
                        .split(/[\s,]+/)
                        .map((l) => l.trim().toLowerCase())
                        .filter(Boolean),
                    })
                  }
                />
              </Field>
              <label className="check">
                <input
                  type="checkbox"
                  checked={form.quality.avoidDubbed}
                  onChange={(e) => updateQuality({ avoidDubbed: e.target.checked })}
                />
                Rank dubbed releases last
              </label>
              <Field
                label="Blocked release groups"
                help="Comma-separated. Their releases are never taken: add groups known for upscales. Releases tagged as upscaled or regraded are never taken either."
              >
                <input
                  value={form.quality.blockedGroups.join(', ')}
                  onChange={(e) =>
                    updateQuality({
                      blockedGroups: e.target.value
                        .split(',')
                        .map((g) => g.trim())
                        .filter(Boolean),
                    })
                  }
                />
              </Field>
              <label className="check">
                <input
                  type="checkbox"
                  checked={form.quality.allowUnverified4K}
                  onChange={(e) => updateQuality({ allowUnverified4K: e.target.checked })}
                />
                Take any 2160p release, also without a sign it was made in 4K (a 4K streaming service or UHD BluRay, or a second group with it)
              </label>
              <Field label="Min seeders">
                <NumberInput
                  value={form.quality.minSeeders}
                  step={1}
                  onChange={(minSeeders) => updateQuality({ minSeeders: Math.round(minSeeders) })}
                />
              </Field>
            </Section>
            </>
          )}
          {tab.id === 'downloads' && (
            <>
            <Section title="Seeding" hint="Finished downloads keep seeding after they are imported.">
              <Field
                label="Seed ratio"
                help="Stop seeding once a download has uploaded this many times its size. 0 seeds until unified stops."
              >
                <NumberInput value={form.seedRatio} onChange={(seedRatio) => update({ seedRatio })} />
              </Field>
              <label className="check">
                <input
                  type="checkbox"
                  checked={form.seedWhileInLibrary}
                  onChange={(e) => update({ seedWhileInLibrary: e.target.checked })}
                />
                Seed without limit while the files are hardlinked into the library
              </label>
              <Field
                label="Seed days"
                help="Also stop seeding after this many days. 0 sets no limit."
              >
                <NumberInput value={form.seedDays} onChange={(seedDays) => update({ seedDays })} />
              </Field>
              <Field
                label="Minimum seed hours"
                help="Never stop seeding, by ratio or days, before this many hours. 0 sets no minimum."
              >
                <NumberInput value={form.minSeedHours} onChange={(minSeedHours) => update({ minSeedHours })} />
              </Field>
            </Section>

            <Section
              title="Speed and connections"
              hint="Limits for all torrents together; 0 is no limit. A full upload is what slows the rest of the network down, so an upload limit a bit below your connection's upload speed helps most."
            >
              <div className="field-row">
                <Field label="Max download (KiB/s)" help="1000 KiB/s is about 8 Mbit/s.">
                  <NumberInput
                    value={form.transfer.maxDownloadKBps}
                    step={100}
                    onChange={(v) => updateTransfer({ maxDownloadKBps: whole(v) })}
                  />
                </Field>
                <Field label="Max upload (KiB/s)">
                  <NumberInput
                    value={form.transfer.maxUploadKBps}
                    step={50}
                    onChange={(v) => updateTransfer({ maxUploadKBps: whole(v) })}
                  />
                </Field>
              </div>
              <div className="field-row">
                <Field label="Alternative limits from–to" help="Daily, e.g. 08:00-23:00 while people are home. Empty turns them off.">
                  <input
                    value={form.transfer.altSchedule}
                    placeholder="08:00-23:00"
                    spellCheck={false}
                    onChange={(e) => updateTransfer({ altSchedule: e.target.value })}
                  />
                </Field>
                <Field label="Alt. download (KiB/s)">
                  <NumberInput
                    value={form.transfer.altDownloadKBps}
                    step={100}
                    onChange={(v) => updateTransfer({ altDownloadKBps: whole(v) })}
                  />
                </Field>
                <Field label="Alt. upload (KiB/s)">
                  <NumberInput
                    value={form.transfer.altUploadKBps}
                    step={50}
                    onChange={(v) => updateTransfer({ altUploadKBps: whole(v) })}
                  />
                </Field>
              </div>
              <div className="field-row">
                <Field label="Downloads at once" help="The rest wait in line.">
                  <NumberInput
                    value={form.transfer.maxActiveDownloads}
                    step={1}
                    onChange={(v) => updateTransfer({ maxActiveDownloads: whole(v) })}
                  />
                </Field>
                <Field label="Seeding at once">
                  <NumberInput
                    value={form.transfer.maxActiveSeeds}
                    step={1}
                    onChange={(v) => updateTransfer({ maxActiveSeeds: whole(v) })}
                  />
                </Field>
                <Field label="Peer connections" help="In total; too many can overwhelm a home router.">
                  <NumberInput
                    value={form.transfer.maxConnections}
                    step={10}
                    onChange={(v) => updateTransfer({ maxConnections: whole(v) })}
                  />
                </Field>
              </div>
            </Section>

            <Section title="Storage" hint="Free space where downloads go is checked before anything new is downloaded.">
              <Field
                label="Keep free (GB)"
                help="Releases that would leave less than this free are not grabbed. 0 turns the check off."
              >
                <NumberInput value={form.minFreeGB} step={5} onChange={(minFreeGB) => update({ minFreeGB })} />
              </Field>
              <Field
                label="Download folder limit (GB)"
                help="For downloads on their own disk, such as an SSD with the library on an HDD: finished downloads are copied to the library, seed from the download folder, and their copy there is deleted when they stop seeding. Room for new downloads is made by stopping seeding early, the most uploaded first. 0 is no limit."
              >
                <NumberInput
                  value={form.downloadFolder.maxGB}
                  step={50}
                  onChange={(maxGB) => update({ downloadFolder: { ...form.downloadFolder, maxGB } })}
                />
              </Field>
              <label className="check">
                <input
                  type="checkbox"
                  checked={form.downloadFolder.wait}
                  onChange={(e) => update({ downloadFolder: { ...form.downloadFolder, wait: e.target.checked } })}
                />
                When it is full, let new downloads wait instead of stopping seeding early (for private trackers with ratio rules)
              </label>
            </Section>
            </>
          )}
          {tab.id === 'subtitles' && (
            <>
            <Section
              title="Subtitles"
              hint="Subtitles for what is in your library: looked for right after each import, and again every day while missing. Subtitles inside a video file count."
            >
              <Field label="Languages" help="Two-letter codes, most wanted first: sv, en. Empty looks for none.">
                <input value={form.subtitles.languages} onChange={(e) => updateSubs({ languages: e.target.value })} />
              </Field>
              <Field
                label="OpenSubtitles.com API key"
                help={
                  <>
                    Tried first. Make a free API consumer at{' '}
                    <a href="https://www.opensubtitles.com/en/consumers" target="_blank" rel="noreferrer">
                      opensubtitles.com/consumers
                    </a>
                    . Downloads also need an account there: about 20 a day for free.
                  </>
                }
                group
              >
                <SecretInput
                  label="OpenSubtitles.com API key"
                  value={form.subtitles.openSubtitlesKey}
                  onChange={(v) => updateSubs({ openSubtitlesKey: v })}
                />
              </Field>
              <div className="field-row">
                <Field label="OpenSubtitles.com user name">
                  <input
                    autoComplete="off"
                    value={form.subtitles.openSubtitlesUser}
                    onChange={(e) => updateSubs({ openSubtitlesUser: e.target.value })}
                  />
                </Field>
                <Field label="Password" group>
                  <SecretInput
                    label="OpenSubtitles.com password"
                    value={form.subtitles.openSubtitlesPassword}
                    onChange={(v) => updateSubs({ openSubtitlesPassword: v })}
                  />
                </Field>
              </div>
              <Field
                label="Subdl API key"
                help={
                  <>
                    Used when OpenSubtitles has nothing or no downloads left. Free at{' '}
                    <a href="https://subdl.com" target="_blank" rel="noreferrer">
                      subdl.com
                    </a>
                    .
                  </>
                }
                group
              >
                <SecretInput label="Subdl API key" value={form.subtitles.subdlKey} onChange={(v) => updateSubs({ subdlKey: v })} />
              </Field>
            </Section>
            </>
          )}
          {tab.id === 'notifications' && (
            <>
            <Section
              title="Notifications"
              hint="A message when something is imported, a download fails, the VPN drops, or disk space runs low."
            >
              <Field
                label="Notification URL"
                help="An ntfy topic (https://ntfy.sh/your-topic), a Discord webhook URL, or any URL that accepts a plain text POST. Empty sends none."
                group
              >
                <NotifyInput value={form.notifyURL} onChange={(notifyURL) => update({ notifyURL })} />
              </Field>
            </Section>
            <Section
              title="After import"
              hint="Lets other tools act on each new file, for instance by setting its default audio and subtitle tracks."
            >
              <Field
                label="Command"
                help="Run with /bin/sh -c for each imported file. It runs with unified's rights, so it can only be set as on_import_command in the config file."
                group
              >
                <input type="text" value={settings.data?.onImportCommand ?? ''} readOnly placeholder="Not set" />
              </Field>
              <Field
                label="URL"
                help="Gets a POST with the same data as JSON (camelCase keys) for each imported file. Empty sends none."
                group
              >
                <input type="url" value={form.onImportUrl} onChange={(e) => update({ onImportUrl: e.target.value })} placeholder="https://example.com/hook" />
              </Field>
              <p className="muted">
                The command gets UNIFIED_EVENT (import or upgrade), UNIFIED_PATH, UNIFIED_PREVIOUS_PATH, UNIFIED_MEDIA_TYPE,
                UNIFIED_TITLE, UNIFIED_YEAR, UNIFIED_TMDB_ID, UNIFIED_SEASON, UNIFIED_EPISODE, UNIFIED_TVDB_SEASON,
                UNIFIED_TVDB_EPISODE, UNIFIED_EPISODE_TITLE, UNIFIED_RELEASE, UNIFIED_ORIGINAL_LANGUAGE and UNIFIED_PROFILE.
              </p>
            </Section>
            </>
          )}
          {tab.id === 'jellyfin' && (
            <>
            <Section title="Jellyfin server" hint="Where unified reaches Jellyfin.">
              <Field
                label="Address"
                help="Use an address unified reaches directly, such as http://192.168.1.10:8096 or http://jellyfin:8096, rather than a public domain. Empty turns requests off."
              >
                <input type="url" value={form.jellyfinUrl} onChange={(e) => update({ jellyfinUrl: e.target.value })} />
              </Field>
            </Section>

            <Section
              title="Library updates"
              hint="With an API key, unified tells Jellyfin about new movies and episodes, subtitles and deleted files, so they show up at once instead of at Jellyfin's next scan."
            >
              <Field label="API key" help="Make one in Jellyfin under Dashboard → API Keys. Empty leaves Jellyfin to find changes itself." group>
                <SecretInput label="Jellyfin API key" value={form.jellyfinApiKey} onChange={(v) => update({ jellyfinApiKey: v })} />
              </Field>
              <JellyfinTest url={form.jellyfinUrl.trim()} apiKey={form.jellyfinApiKey.trim()} />
            </Section>

            <Section
              title="Folders and file names"
              hint="Much anime is one long season on TMDB and split into seasons on TheTVDB: Frieren's 29th episode is S01E29 on one and S02E01 on the other. Files must be numbered as your Jellyfin numbers episodes, or it matches them to the wrong ones. Unified shows seasons the TheTVDB way either way."
            >
              <Field
                label="Number episode files as"
                help="Changing it applies to files imported from then on; files already in the library keep their names."
              >
                <select
                  value={form.episodeNumbering}
                  onChange={(e) => update({ episodeNumbering: e.target.value as 'tmdb' | 'tvdb' })}
                >
                  <option value="tmdb">TMDB: Show - S01E29 (Jellyfin's default)</option>
                  <option value="tvdb">TheTVDB: Show - S02E01 (Jellyfin with the TheTVDB plugin)</option>
                </select>
              </Field>
              <p className="small muted">
                Names are patterns of {'{Title}'}, {'{Year}'}, {'{Season}'}, {'{Episode}'} ({'{Season:00}'} for two digits),{' '}
                {'{EpisodeTitle}'}, {'{Quality}'}, {'{Resolution}'} and {'{Source}'}. Brackets and dashes an empty value leaves
                are dropped. A show or movie already in a folder stays in it, and a new season follows the style of the show's
                other season folders.
              </p>
              <div className="field-row">
                <Field label="Show folder">
                  <input value={form.naming.showFolder} onChange={(e) => updateNaming({ showFolder: e.target.value })} />
                </Field>
                <Field label="Season folder" help='"." for none'>
                  <input value={form.naming.seasonFolder} onChange={(e) => updateNaming({ seasonFolder: e.target.value })} />
                </Field>
              </div>
              <Field label="Episode file">
                <input value={form.naming.episodeFile} onChange={(e) => updateNaming({ episodeFile: e.target.value })} />
              </Field>
              <div className="field-row">
                <Field label="Movie folder">
                  <input value={form.naming.movieFolder} onChange={(e) => updateNaming({ movieFolder: e.target.value })} />
                </Field>
                <Field label="Movie file">
                  <input value={form.naming.movieFile} onChange={(e) => updateNaming({ movieFile: e.target.value })} />
                </Field>
              </div>
            </Section>

            <Section
              title="Requests"
              hint="Apps made for Seerr or Jellyseerr, such as mako and Streamyfin, can search and request movies and shows here."
            >
              <p className="small">
                Jellyfin's users sign in to request, as they would in Seerr; Jellyfin admins can also withdraw requests. In
                the app, enter this server's address where it asks for Seerr. Requests are on while a Jellyfin address is
                set.
              </p>
              <Field label="Movies" group help="How many movies each person may request within this many days. 0 is no limit.">
                <span className="quota-inputs">
                  <input
                    type="number"
                    min={0}
                    aria-label="Movie limit"
                    value={form.requests.movieLimit}
                    onChange={(e) => updateRequests({ movieLimit: whole(Number(e.target.value)) })}
                  />
                  <span>per</span>
                  <input
                    type="number"
                    min={1}
                    aria-label="Movie window in days"
                    value={form.requests.movieDays}
                    onChange={(e) => updateRequests({ movieDays: Math.max(1, whole(Number(e.target.value))) })}
                  />
                  <span>days</span>
                </span>
              </Field>
              <Field label="Seasons" group help="How many seasons of shows each person may request within this many days. 0 is no limit.">
                <span className="quota-inputs">
                  <input
                    type="number"
                    min={0}
                    aria-label="Season limit"
                    value={form.requests.seasonLimit}
                    onChange={(e) => updateRequests({ seasonLimit: whole(Number(e.target.value)) })}
                  />
                  <span>per</span>
                  <input
                    type="number"
                    min={1}
                    aria-label="Season window in days"
                    value={form.requests.seasonDays}
                    onChange={(e) => updateRequests({ seasonDays: Math.max(1, whole(Number(e.target.value))) })}
                  />
                  <span>days</span>
                </span>
              </Field>
              <UserLimits defaults={settings.data.requests} />
            </Section>
            </>
          )}
          {tab.id === 'login' && (
            <>

            <Section
              title="Login"
              hint={s.oidcIssuer ? 'Signing in goes through your OIDC provider.' : 'A password for this web interface. Any user name works.'}
            >
              {s.oidcIssuer ? (
                <>
                  <p className="muted small">
                    {user ? <>Signed in as {user} with </> : <>Signed in with </>}
                    <code>{s.oidcIssuer}</code>. The password is not used. Change this under [oidc] in the config file.
                  </p>
                  <button
                    className="button"
                    onClick={async () => {
                      await api.signOut()
                      window.location.href = './'
                    }}
                  >
                    Sign out
                  </button>
                </>
              ) : s.passwordFromEnv ? (
                <p className="muted">The password is set by the UNIFIED_PASSWORD environment variable.</p>
              ) : (
                <>
                  <p className="muted small">{s.passwordSet ? 'A password is set.' : 'No password: anyone on your network can open this page.'}</p>
                  <Field label={s.passwordSet ? 'New password' : 'Password'}>
                    <input
                      type="password"
                      autoComplete="new-password"
                      value={form.newPassword}
                      disabled={form.removePassword}
                      onChange={(e) => update({ newPassword: e.target.value })}
                    />
                  </Field>
                  {s.passwordSet && (
                    <label className="check">
                      <input
                        type="checkbox"
                        checked={form.removePassword}
                        onChange={(e) => update({ removePassword: e.target.checked, newPassword: '' })}
                      />
                      Remove the password
                    </label>
                  )}
                </>
              )}
            </Section>
            </>
          )}
          {tab.id === 'system' && (
            <>
            <Section title="System" hint="Change these in the config file, then restart.">
              <dl className="facts">
                <dt>Config file</dt>
                <dd>
                  <code>{s.fixed.configPath}</code>
                </dd>
                <dt>Downloads</dt>
                <dd>
                  <code>{s.fixed.downloadDir}</code>
                </dd>
                <dt>Movies</dt>
                <dd>
                  <code>{s.fixed.moviesDir}</code>
                </dd>
                <dt>TV</dt>
                <dd>
                  <code>{s.fixed.tvDir}</code>
                </dd>
                <dt>Data</dt>
                <dd>
                  <code>{s.fixed.dataDir}</code>
                </dd>
                <dt>Torrent port</dt>
                <dd>{s.fixed.listenPort}</dd>
                <dt>VPN interface</dt>
                <dd>
                  {s.fixed.vpnInterface ? <code>{s.fixed.vpnInterface}</code> : <span className="muted">none</span>}
                  {s.fixed.vpnFromEnv && <span className="muted small"> (set by the container)</span>}
                </dd>
              </dl>
            </Section>
            </>
          )}

        </div>
      </div>
      <div className="savebar">
        {save.error && <span className="error-text">{save.error}</span>}
        {saved && !dirty && <span className="ok">Saved</span>}
        <button className="button" disabled={!dirty || save.busy} onClick={() => setForm(toForm(s))}>
          Undo changes
        </button>
        <button className="button primary" disabled={!dirty || save.busy} onClick={submit}>
          {save.busy ? 'Saving…' : 'Save'}
        </button>
      </div>
    </div>
  )
}

function Section({ title, hint, children }: { title: string; hint?: string; children: ReactNode }) {
  return (
    <section className="panel">
      <h2>{title}</h2>
      {hint && <p className="muted small">{hint}</p>}
      {children}
    </section>
  )
}

/** A labelled control. Use group for several controls, since a <label>
 * forwards clicks on its text to the first control inside it. */
function Field(props: { label: string; help?: ReactNode; group?: boolean; children: ReactNode }) {
  const { label, help, group, children } = props
  const body = (
    <>
      <span className="field-label">{label}</span>
      {children}
      {help && <span className="muted small">{help}</span>}
    </>
  )
  return group ? (
    <div className="field" role="group" aria-label={label}>
      {body}
    </div>
  ) : (
    <label className="field">{body}</label>
  )
}

/** The people who requested, with limits of their own that replace the defaults; blank uses the default. */
function UserLimits({ defaults }: { defaults: RequestLimits }) {
  const users = useData(api.users, [defaults])
  if (users.error) return <Notice kind="error">{users.error}</Notice>
  if (!users.data) return <Spinner label="Loading people…" />
  if (users.data.length === 0) return <p className="muted small">Nobody has signed in through the Seerr API yet.</p>
  return (
    <div className="table-wrap">
      <table className="releases user-limits">
        <thead>
          <tr>
            <th>Person</th>
            <th>Movies</th>
            <th>Days</th>
            <th>Seasons</th>
            <th>Days</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {users.data.map((u) => (
            <UserLimitsRow key={u.id} user={u} defaults={defaults} reload={users.reload} />
          ))}
        </tbody>
      </table>
    </div>
  )
}

type OwnText = Record<keyof OwnLimits, string>

const toText = (o: OwnLimits): OwnText => ({
  movieLimit: o.movieLimit?.toString() ?? '',
  movieDays: o.movieDays?.toString() ?? '',
  seasonLimit: o.seasonLimit?.toString() ?? '',
  seasonDays: o.seasonDays?.toString() ?? '',
})

function UserLimitsRow({ user, defaults, reload }: { user: RequestUser; defaults: RequestLimits; reload: () => void }) {
  const [text, setText] = useState<OwnText>(toText(user.own))
  const save = useAction()
  const dirty = JSON.stringify(text) !== JSON.stringify(toText(user.own))
  const number = (v: string) => (v.trim() === '' ? null : Math.max(0, Math.round(Number(v))))
  const field = (key: keyof OwnLimits, label: string, fallback: number) => (
    <td>
      <input
        type="number"
        min={key.endsWith('Days') ? 1 : 0}
        aria-label={`${label} for ${user.name}`}
        placeholder={String(fallback)}
        disabled={user.admin && !key.endsWith('Days')}
        value={text[key]}
        onChange={(e) => setText({ ...text, [key]: e.target.value })}
      />
    </td>
  )
  const submit = async () => {
    const own: OwnLimits = {
      movieLimit: number(text.movieLimit),
      movieDays: number(text.movieDays),
      seasonLimit: number(text.seasonLimit),
      seasonDays: number(text.seasonDays),
    }
    if (await save.run(() => api.saveUser(user.id, own))) reload()
  }
  return (
    <tr>
      <td>
        <div className="release-name">{user.name}</div>
        <div className="muted small">
          {user.admin ? 'Admin, no limits. ' : ''}
          Used {user.movieUsed} movies, {user.seasonUsed} seasons
        </div>
        {save.error && <div className="error small">{save.error}</div>}
      </td>
      {field('movieLimit', 'Movie limit', defaults.movieLimit)}
      {field('movieDays', 'Movie days', defaults.movieDays)}
      {field('seasonLimit', 'Season limit', defaults.seasonLimit)}
      {field('seasonDays', 'Season days', defaults.seasonDays)}
      <td>
        <button type="button" className="button small" disabled={!dirty || save.busy} onClick={submit}>
          Save
        </button>
      </td>
    </tr>
  )
}

function SecretInput(props: { label: string; value: string; onChange: (v: string) => void }) {
  const { label, value, onChange } = props
  const [shown, setShown] = useState(false)
  return (
    <span className="secret">
      <input
        type={shown ? 'text' : 'password'}
        aria-label={label}
        value={value}
        // A key, not this site's password: browsers and password managers
        // should neither fill it in nor offer to save it.
        autoComplete="new-password"
        data-1p-ignore=""
        data-lpignore="true"
        data-bwignore=""
        spellCheck={false}
        onChange={(e) => onChange(e.target.value)}
      />
      <button type="button" className="button small" onClick={() => setShown(!shown)}>
        {shown ? 'Hide' : 'Show'}
      </button>
    </span>
  )
}

function NumberInput({ value, onChange, step = 0.5 }: { value: number; onChange: (v: number) => void; step?: number }) {
  return (
    <input
      type="number"
      min={0}
      step={step}
      value={value}
      onChange={(e) => onChange(e.target.value === '' ? 0 : Number(e.target.value))}
    />
  )
}

function NotifyInput({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  const test = useAction()
  const [result, setResult] = useState<{ ok: boolean; error?: string }>()
  const run = () => {
    setResult(undefined)
    test.run(async () => setResult(await api.testNotify(value.trim())))
  }
  return (
    <>
      <span className="secret">
        <input
          aria-label="Notification URL"
          value={value}
          placeholder="https://ntfy.sh/your-topic"
          spellCheck={false}
          onChange={(e) => {
            onChange(e.target.value)
            setResult(undefined)
          }}
        />
        <button type="button" className="button small" onClick={run} disabled={test.busy || !value.trim()}>
          {test.busy ? 'Sending…' : 'Send test'}
        </button>
      </span>
      {result?.ok && <span className="ok">Sent</span>}
      {result && !result.ok && <span className="error-text">{result.error}</span>}
      {test.error && <span className="error-text">{test.error}</span>}
    </>
  )
}

function IndexerRow(props: { indexer: Indexer; onChange: (ix: Indexer) => void; onRemove: () => void }) {
  const { indexer, onChange, onRemove } = props
  const test = useAction()
  const [result, setResult] = useState<{ ok: boolean; error?: string }>()
  const run = () => {
    setResult(undefined)
    test.run(async () => setResult(await api.testIndexer(indexer)))
  }
  return (
    <div className="indexer">
      <div className="field-row">
        <Field label="Name">
          <input value={indexer.name} onChange={(e) => onChange({ ...indexer, name: e.target.value })} />
        </Field>
        <Field label="URL">
          <input
            value={indexer.url}
            placeholder="http://192.168.1.10:9696/1/api"
            onChange={(e) => onChange({ ...indexer, url: e.target.value })}
          />
        </Field>
      </div>
      <Field label="Timeout (seconds)" help="How long to wait for an answer. 0 is the default, 90: enough for sites behind FlareSolverr, whose first search can take a minute.">
        <NumberInput
          value={indexer.timeoutSeconds ?? 0}
          step={10}
          onChange={(v) => onChange({ ...indexer, timeoutSeconds: Math.max(0, Math.round(v)) })}
        />
      </Field>
      <Field label="API key" group>
        <SecretInput label="API key" value={indexer.apiKey} onChange={(apiKey) => onChange({ ...indexer, apiKey })} />
      </Field>
      <div className="actions">
        <button className="button small" onClick={run} disabled={test.busy || !indexer.url}>
          {test.busy ? 'Testing…' : 'Test'}
        </button>
        <button className="button small danger" onClick={onRemove}>
          Remove
        </button>
        {result?.ok && <span className="ok">Works</span>}
        {result && !result.ok && <span className="error-text">{result.error}</span>}
        {test.error && <span className="error-text">{test.error}</span>}
      </div>
    </div>
  )
}

function ResolutionList({ value, onChange }: { value: string[]; onChange: (v: string[]) => void }) {
  const move = (i: number, by: number) => {
    const next = [...value]
    ;[next[i], next[i + by]] = [next[i + by], next[i]]
    onChange(next)
  }
  const unused = RESOLUTIONS.filter((r) => !value.includes(r))
  return (
    <div className="reslist">
      {value.map((r, i) => (
        <div className="res" key={r}>
          <span className="res-rank">{i + 1}</span>
          <span className="res-name">{r}</span>
          <button type="button" className="icon" aria-label={`Prefer ${r} more`} disabled={i === 0} onClick={() => move(i, -1)}>
            ↑
          </button>
          <button
            type="button"
            className="icon"
            aria-label={`Prefer ${r} less`}
            disabled={i === value.length - 1}
            onClick={() => move(i, 1)}
          >
            ↓
          </button>
          <button
            type="button"
            className="icon"
            aria-label={`Stop accepting ${r}`}
            disabled={value.length === 1}
            onClick={() => onChange(value.filter((x) => x !== r))}
          >
            ×
          </button>
        </div>
      ))}
      {unused.length > 0 && (
        <div className="res-add">
          {unused.map((r) => (
            <button type="button" key={r} className="button small" onClick={() => onChange([...value, r])}>
              + {r}
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

/** Checks the Jellyfin address and API key as entered, and shows where Jellyfin has unified's folders. */
function JellyfinTest({ url, apiKey }: { url: string; apiKey: string }) {
  const test = useAction()
  const [result, setResult] = useState<JellyfinCheck>()
  const run = () => {
    setResult(undefined)
    test.run(async () => setResult(await api.testJellyfin(url, apiKey)))
  }
  const folder = (what: string, path: string) =>
    path ? (
      <>
        {what} are at <code>{path}</code> in Jellyfin.
      </>
    ) : (
      <>No Jellyfin library matches unified's {what.toLowerCase()} folder; Jellyfin scans all libraries for those.</>
    )
  return (
    <div className="jellyfin-test">
      <button type="button" className="button small" onClick={run} disabled={test.busy || !url || !apiKey}>
        {test.busy ? 'Testing…' : 'Test'}
      </button>
      {test.error && <span className="error-text">{test.error}</span>}
      {result &&
        (result.ok ? (
          <div className="small">
            <span className="ok">
              Connected to {result.server || 'Jellyfin'} {result.version}
            </span>
            <div>{folder('Movies', result.movies)}</div>
            <div>{folder('Shows', result.tv)}</div>
          </div>
        ) : (
          <span className="error-text">{result.error}</span>
        ))}
    </div>
  )
}

/** One quality profile in the settings. */
function ProfileEditor(props: {
  profile: Profile
  isDefault: boolean
  onChange: (p: Profile) => void
  onDefault: () => void
  onRemove?: () => void
}) {
  const { profile: p, isDefault, onChange, onDefault, onRemove } = props
  const set = (change: Partial<Profile>) => onChange({ ...p, ...change })
  return (
    <div className="indexer profile">
      <div className="profile-head">
        <Field label="Name">
          <input value={p.name} onChange={(e) => set({ name: e.target.value })} />
        </Field>
        {isDefault ? (
          <span className="chip">Default</span>
        ) : (
          <button type="button" className="button small" onClick={onDefault}>
            Make default
          </button>
        )}
      </div>
      <Field label="Resolutions" help="Accepted resolutions, most preferred first." group>
        <ResolutionList
          value={p.resolutions}
          onChange={(resolutions) =>
            set({ resolutions, upgradeUntil: resolutions.includes(p.upgradeUntil) ? p.upgradeUntil : '' })
          }
        />
      </Field>
      <div className="field-row">
        <Field label="Max movie size (GB)" help="0 is no limit.">
          <NumberInput value={p.maxMovieGB} onChange={(maxMovieGB) => set({ maxMovieGB })} />
        </Field>
        <Field label="Max episode size (GB)" help="0 is no limit.">
          <NumberInput value={p.maxEpisodeGB} onChange={(maxEpisodeGB) => set({ maxEpisodeGB })} />
        </Field>
      </div>
      <Field
        label="Upgrade until"
        help="After a less preferred resolution was downloaded, keep looking for this one and replace the file when it comes."
      >
        <select value={p.upgradeUntil} onChange={(e) => set({ upgradeUntil: e.target.value })}>
          <option value="">Don't upgrade</option>
          {p.resolutions.map((r) => (
            <option key={r} value={r}>
              {r}
            </option>
          ))}
        </select>
      </Field>
      <label className="check">
        <input type="checkbox" checked={p.upgradeToBluRay} onChange={(e) => set({ upgradeToBluRay: e.target.checked })} />
        Replace a WEB file with a BluRay release of the same resolution
      </label>
      <label className="check">
        <input type="checkbox" checked={p.upgradeToHDR} onChange={(e) => set({ upgradeToHDR: e.target.checked })} />
        Replace a file without HDR with an HDR release of the same resolution
      </label>
      {onRemove && (
        <div className="actions">
          <button type="button" className="button small danger" onClick={onRemove}>
            Remove profile
          </button>
          <span className="small muted">Movies and shows with it get the default one.</span>
        </div>
      )}
    </div>
  )
}
