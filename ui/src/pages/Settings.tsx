import { useContext, useEffect, useRef, useState } from 'react'
import { api, type Naming, type Quality, type RequestLimits, type Settings, type Transfer } from '../api'
import { Busy, Notice, Spinner } from '../components'
import { useConfirm } from '../confirm'
import { useAction, useData, usePageTitle } from '../hooks'
import { StatusContext } from '../status'
import { plural } from '../format'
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
import { StorageContent } from './Storage'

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
  { id: 'downloads', label: 'Downloads', hint: 'Seeding, speed, free space', keys: ['seedRatio', 'seedWhileInLibrary', 'seedDays', 'minSeedHours', 'transfer', 'minFreeGB', 'downloadFolder'] },
  { id: 'subtitles', label: 'Subtitles', hint: 'Languages, sites', keys: ['subtitles'] },
  { id: 'notifications', label: 'Notifications', hint: 'ntfy, Discord, after import', keys: ['notifyURL', 'onImportUrl'] },
  { id: 'jellyfin', label: 'Jellyfin', hint: 'Requests, library updates', keys: ['jellyfinUrl', 'jellyfinApiKey', 'strmUrl', 'episodeNumbering', 'naming', 'requests'] },
  { id: 'login', label: 'Login', hint: 'Password, OIDC', keys: ['newPassword', 'removePassword'] },
  { id: 'storage', label: 'Storage', hint: 'Disk use, folders', keys: [] },
  { id: 'system', label: 'System', hint: 'Folders, ports', keys: [] },
] as const satisfies readonly { id: string; label: string; hint: string; keys: readonly (keyof Form)[] }[]

/** Edits kept while the question about leaving is asked, for the page to take up again. */
let stash: Form | undefined

export default function SettingsPage({ tab: tabId }: { tab?: string }) {
  const tab = TABS.find((t) => t.id === tabId) ?? TABS[0]
  const settings = useData(api.settings, [])
  const user = useContext(StatusContext)?.user ?? ''
  const [form, setForm] = useState<Form>()
  const [saved, setSaved] = useState(false)
  const save = useAction()
  const confirm = useConfirm()
  usePageTitle(`${tab.label} · Settings`)

  useEffect(() => {
    if (!settings.data) return
    // Back from a question about leaving: the edits are as they were.
    setForm(stash ?? toForm(settings.data))
    stash = undefined
  }, [settings.data])

  // The latest form, for the handlers below, which are set up once.
  const latest = useRef<{ dirty: boolean; form?: Form }>({ dirty: false })

  // Leaving the settings with edits not saved asks first. The page is gone
  // by the time the hash has changed, so the edits wait in stash for a
  // return to it: the hash is put back when they choose to stay.
  useEffect(() => {
    const leave = (e: HashChangeEvent) => {
      if (!latest.current.dirty || window.location.hash.startsWith('#/settings')) return
      stash = latest.current.form
      confirm({
        title: 'Leave with unsaved changes?',
        body: 'The changes to the settings are lost if you leave now.',
        confirm: 'Leave and lose changes',
        cancel: 'Stay and keep editing',
        danger: true,
      }).then((ok) => {
        if (ok) stash = undefined
        else window.location.replace(e.oldURL)
      })
    }
    const close = (e: BeforeUnloadEvent) => {
      if (!latest.current.dirty) return
      e.preventDefault()
      e.returnValue = ''
    }
    window.addEventListener('hashchange', leave)
    window.addEventListener('beforeunload', close)
    return () => {
      window.removeEventListener('hashchange', leave)
      window.removeEventListener('beforeunload', close)
    }
  }, [confirm])

  // The row of tabs on a phone fades out at the edge when more are off screen.
  const [more, setMore] = useState(false)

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
    const row = nav.current
    const measure = () => row && setMore(row.scrollLeft + row.clientWidth < row.scrollWidth - 4)
    measure()
    row?.addEventListener('scroll', measure, { passive: true })
    window.addEventListener('resize', measure)
    // The tabs widen once their font has loaded: center again then.
    const current = row?.querySelector('[aria-current="page"]')
    const watch = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(() => (center(), measure()))
    if (current) watch?.observe(current)
    return () => {
      row?.removeEventListener('scroll', measure)
      window.removeEventListener('resize', measure)
      watch?.disconnect()
    }
  }, [tab.id, form !== undefined])

  // "Saved" stays a moment, then the bar goes.
  useEffect(() => {
    if (!saved) return
    const timer = setTimeout(() => setSaved(false), 3000)
    return () => clearTimeout(timer)
  }, [saved])

  if (settings.error) return <Notice kind="error">{settings.error}</Notice>
  if (!form || !settings.data) return <Spinner label="Loading settings…" />
  const s = settings.data
  const saved0 = toForm(s)
  const dirty = JSON.stringify(form) !== JSON.stringify(saved0)
  latest.current = { dirty, form }
  const changes = TABS.map((t) => ({
    tab: t,
    count: t.keys.filter((k) => JSON.stringify(form[k]) !== JSON.stringify(saved0[k])).length,
  })).filter((c) => c.count > 0)
  const total = changes.reduce((n, c) => n + c.count, 0)
  // Here first: what is on the page is what the person is looking at.
  const where = [...changes].sort((a, b) => +(b.tab.id === tab.id) - +(a.tab.id === tab.id)).map((c) => c.tab.label)
  const summary = `${plural(total, 'unsaved change')} in ${where.length > 1 ? `${where.slice(0, -1).join(', ')} and ${where[where.length - 1]}` : where[0]}`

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
    <div className={`settings${dirty || saved || save.error ? ' with-savebar' : ''}`}>
      <div className="page-head">
        <h1>Settings</h1>
      </div>

      <div className="settings-layout">
        <div className={`settings-nav-wrap${more ? ' more' : ''}`}>
        <nav className="settings-nav" aria-label="Settings" ref={nav}>
          {TABS.map((t) => {
            const changed = t.keys.some((k) => JSON.stringify(form[k]) !== JSON.stringify(saved0[k]))
            return (
              <a key={t.id} href={href(`/settings/${t.id}`)} aria-current={t.id === tab.id ? 'page' : undefined}>
                <span className="settings-nav-label">
                  {t.label}
                  {changed && <span className="settings-dot" role="img" aria-label="unsaved changes" />}
                </span>
                <span className="settings-nav-hint">{t.hint}</span>
              </a>
            )
          })}
        </nav>
        </div>
        <div className="settings-content stagger">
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
          {tab.id === 'storage' && <StorageContent />}
          {tab.id === 'system' && <SystemTab settings={s} />}
        </div>
      </div>
      {(dirty || saved || save.error) && (
        <div className="savebar">
          <div className="savebar-inner">
            <span className="savebar-text" role="status">
              {dirty ? summary : saved ? 'Saved' : ''}
              {save.error && <span className="error-text"> {save.error}</span>}
            </span>
            {dirty && (
              <>
                <button className="button" disabled={save.busy} onClick={() => setForm(toForm(s))}>
                  Undo changes
                </button>
                <button className="button primary" disabled={save.busy} onClick={submit}>
                  <Busy on={save.busy} label="Saving…">
Save
</Busy>
                </button>
              </>
            )}
          </div>
        </div>
      )}
    </div>
  )
}
