import { api, type MediaDetail } from './api'
import { Busy } from './components'
import { useConfirm } from './confirm'
import { plural } from './format'
import { useAction } from './hooks'

/**
 * Looking for releases in the profile's best resolution to replace the files
 * in the library that are not in it, for the whole movie or show or one
 * season: how many files that is, the action's label, and the action, which
 * asks first.
 */
export function useUpgrade(m: MediaDetail, reload: () => void, season?: number) {
  const action = useAction()
  const confirm = useConfirm()
  const count = season === undefined ? Object.values(m.upgradable).reduce((a, b) => a + b, 0) : (m.upgradable[season] ?? 0)
  const what = m.kind === 'movie' ? 'the file' : plural(count, 'downloaded episode')
  const go = async () => {
    const ok = await confirm({
      title: `Replace ${what} with ${m.bestResolution}?`,
      body: `unified looks for ${m.bestResolution} releases. ${m.kind === 'movie' || count === 1 ? 'The file stays' : 'The files stay'} until better ones are downloaded.`,
      confirm: `Look for ${m.bestResolution}`,
    })
    if (ok) action.run(() => api.upgradeMedia(m.id, season)).then(reload)
  }
  return { count, label: `Replace ${what} with ${m.bestResolution}`, go, busy: action.busy, error: action.error }
}

/** Replaces the files in the library that are not in the profile's best resolution. */
export function UpgradeButton({ media: m, reload, season }: { media: MediaDetail; reload: () => void; season?: number }) {
  const upgrade = useUpgrade(m, reload, season)
  if (upgrade.count === 0) return <span className="small muted">Applies to what it downloads from now on.</span>
  return (
    <>
      <button className="button small" disabled={upgrade.busy} onClick={upgrade.go}>
        <Busy on={upgrade.busy} label="Starting…">
{upgrade.label}
</Busy>
      </button>
      {upgrade.error && <span className="error-text">{upgrade.error}</span>}
    </>
  )
}
