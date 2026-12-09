import { api, type MediaDetail } from './api'
import { plural } from './format'
import { useAction } from './hooks'

/** Replaces the files in the library that are not in the profile's best resolution. */
export function UpgradeButton({ media: m, reload, season }: { media: MediaDetail; reload: () => void; season?: number }) {
  const action = useAction()
  const n = season === undefined ? Object.values(m.upgradable).reduce((a, b) => a + b, 0) : (m.upgradable[season] ?? 0)
  if (n === 0) return <span className="small muted">Applies to what it downloads from now on.</span>
  const what = m.kind === 'movie' ? 'the file' : plural(n, 'downloaded episode')
  const go = () => {
    if (!confirm(`Look for ${m.bestResolution} releases to replace ${what}? ${m.kind === 'movie' ? 'It stays' : 'They stay'} until better ones are downloaded.`)) return
    action.run(() => api.upgradeMedia(m.id, season)).then(reload)
  }
  return (
    <button className="button small" disabled={action.busy} onClick={go}>
      {action.busy ? 'Starting…' : `Replace ${what} with ${m.bestResolution}`}
    </button>
  )
}
