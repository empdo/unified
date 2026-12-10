import { useContext, useEffect, useRef, useState } from 'react'
import { api, type Naming, type Quality, type RequestLimits, type Settings, type Transfer } from '../api'
import { Notice, Spinner } from '../components'
import { useAction, useData } from '../hooks'
import { StatusContext } from '../status'
import { href } from '../router'
import { keyRows, unkeyRows, type Form } from './settings/form'
import SourcesTab from './settings/SourcesTab'
import QualityTab from './settings/QualityTab'
import DownloadsTab from './settings/DownloadsTab'
import SubtitlesTab from './settings/SubtitlesTab'
import NotificationsTab from './settings/NotificationsTab'
import JellyfinTab from './settings/JellyfinTab'
import LoginTab from './settings/LoginTab'
import SystemTab from './settings/SystemTab'

const toForm = (s: Settings): Form => ({
  tmdbKey: s.tmdbKey,
  traktClientId: s.traktClientId,
  indexers: keyRows(s.indexers),
  quality: s.quality,
  profiles: keyRows(s.profiles),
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
  strmUrl: s.strmUrl,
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
  { id: 'jellyfin', label: 'Jellyfin', hint: 'Requests, library updates', keys: ['jellyfinUrl', 'jellyfinApiKey', 'strmUrl', 'episodeNumbering', 'naming', 'requests'] },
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

  const submit = async () => {
    const ok = await save.run(() =>
      api.saveSettings({
        tmdbKey: form.tmdbKey.trim(),
        traktClientId: form.traktClientId.trim(),
        indexers: unkeyRows(form.indexers).map((ix) => ({ ...ix, name: ix.name.trim(), url: ix.url.trim(), apiKey: ix.apiKey.trim() })),
        quality: {
          ...form.quality,
          resolutions: form.profiles[0]?.resolutions ?? [],
          maxMovieGB: form.profiles[0]?.maxMovieGB ?? 0,
          maxEpisodeGB: form.profiles[0]?.maxEpisodeGB ?? 0,
        },
        profiles: unkeyRows(form.profiles).map((p) => ({ ...p, name: p.name.trim() })),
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
        strmUrl: form.strmUrl.trim(),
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
          {tab.id === 'sources' && <SourcesTab form={form} update={update} />}
          {tab.id === 'quality' && <QualityTab form={form} update={update} updateQuality={updateQuality} />}
          {tab.id === 'downloads' && <DownloadsTab form={form} update={update} updateTransfer={updateTransfer} />}
          {tab.id === 'subtitles' && <SubtitlesTab form={form} updateSubs={updateSubs} />}
          {tab.id === 'notifications' && <NotificationsTab form={form} update={update} settings={s} />}
          {tab.id === 'jellyfin' && (
            <JellyfinTab
              form={form}
              update={update}
              updateNaming={updateNaming}
              updateRequests={updateRequests}
              settings={s}
            />
          )}
          {tab.id === 'login' && <LoginTab form={form} update={update} settings={s} user={user} />}
          {tab.id === 'system' && <SystemTab settings={s} />}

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
