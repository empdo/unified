import type { Settings } from '../../api'
import { Section } from './shared'

/** The settings only the config file can change, for reference. */
export default function SystemTab({ settings: s }: { settings: Settings }) {
  return (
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
          <dt>Backups</dt>
          <dd>
            {s.fixed.backupKeep === 0 ? (
              <span className="muted">off</span>
            ) : (
              <>
                {s.fixed.backupKeep} daily, in <code>{s.fixed.dataDir}/backups</code>
                <span className="muted small">
                  {' '}
                  (last: {s.fixed.lastBackup ? new Date(s.fixed.lastBackup).toLocaleString() : 'none yet'})
                </span>
              </>
            )}
          </dd>
          <dt>History</dt>
          <dd>{s.fixed.historyDays === 0 ? 'kept for good' : `kept for ${s.fixed.historyDays} days`}</dd>
        </dl>
      </Section>
    </>
  )
}
