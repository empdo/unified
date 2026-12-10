import { useState } from 'react'
import { api } from '../api'
import { Busy, Notice, ProgressBar, RatioRing, Spinner, StateBadge, progressText, stuckReason } from '../components'
import { bytes, plural, rate } from '../format'
import { useAction, useData } from '../hooks'
import { href } from '../router'
import { useStatus } from '../status'

export default function Downloads() {
  const status = useStatus()
  const action = useAction()
  // The download whose play links are open.
  const [playing, setPlaying] = useState<number | null>(null)
  if (!status) return <Spinner label="Loading…" />
  const s = status.status

  const fail = (id: number) => {
    if (confirm('Blocklist this release and look for another one?')) action.run(() => api.failDownload(id), `fail${id}`)
  }

  return (
    <>
      <div className="page-head">
        <h1>Downloads</h1>
        <button className="button" disabled={action.busy} onClick={() => action.run(api.searchNow, 'search')}>
          <Busy on={action.pending === 'search'} label="Starting…">
            Search for wanted now
          </Busy>
        </button>
      </div>
      {s.vpnError ? (
        <Notice kind="error">{s.vpnError}. Torrents are paused until the VPN is back.</Notice>
      ) : s.vpn ? (
        <p className="vpn-line">
          <span className="dot dot-up" /> Torrent traffic is bound to {s.vpn}
        </p>
      ) : (
        <Notice kind="warn">
          Torrent traffic is not bound to a VPN. Set <code>vpn_interface</code> in the config file.
        </Notice>
      )}
      {action.error && <Notice kind="error">{action.error}</Notice>}
      <Totals />
      <Transfer />

      <section>
        <h2>Active</h2>
        {s.active.length === 0 && <p className="muted">Nothing downloading.</p>}
        {s.active.map((p) => (
          <div className="download" key={p.id}>
            <div className="download-head">
              <a href={href(`/media/${p.mediaId}`)} className="release-name">
                {p.name}
              </a>
              <div className="actions">
                {p.hasInfo && (
                  <button
                    className="button small"
                    aria-expanded={playing === p.id}
                    onClick={() => setPlaying(playing === p.id ? null : p.id)}
                  >
                    Play
                  </button>
                )}
                <button className="button small" onClick={() => fail(p.id)} disabled={action.busy}>
                  <Busy on={action.pending === `fail${p.id}`}>Fail</Busy>
                </button>
              </div>
            </div>
            <ProgressBar percent={p.percent} />
            <div className="small muted">{progressText(p)}</div>
            {stuckReason(p) && <div className="small stuck">{stuckReason(p)}</div>}
            {playing === p.id && <StreamLinks id={p.id} />}
          </div>
        ))}
      </section>

      {s.queued.length > 0 && (
        <section>
          <h2>Queued</h2>
          <p className="muted small">
            {s.limits.maxDownloads > 0
              ? `${plural(s.limits.maxDownloads, 'download')} run at a time; these start in this order as others finish.`
              : 'These start in this order.'}
          </p>
          <ul className="list">
            {s.queued.map((p) => (
              <li key={p.id}>
                <a href={href(`/media/${p.mediaId}`)} className="release-name">
                  {p.position}. {p.name}
                </a>
                <span className="small muted nowrap">{p.total > 0 && bytes(p.total)}</span>
                <button className="button small" onClick={() => fail(p.id)} disabled={action.busy}>
                  <Busy on={action.pending === `fail${p.id}`}>Fail</Busy>
                </button>
              </li>
            ))}
          </ul>
        </section>
      )}

      {s.seeding.length > 0 && (
        <section>
          <h2>Seeding</h2>
          <p className="muted small">
            {status.seedRatio > 0
              ? `Each stops seeding at ratio ${status.seedRatio}, also counting what it uploaded before a restart.`
              : 'These seed for as long as unified runs, and again after a restart. Set a seed ratio in the settings to stop sooner.'}
            {s.limits.maxSeeds > 0 && ` ${plural(s.limits.maxSeeds, 'download')} seed at a time; the rest wait their turn.`}
          </p>
          <ul className="list">
            {s.seeding.map((p) => (
              <li key={p.id} className="seed">
                <RatioRing ratio={p.ratio} target={status.seedRatio} paused={p.paused || !p.hasInfo} />
                <a href={href(`/media/${p.mediaId}`)} className="release-name">
                  {p.name}
                </a>
                <span className="small muted nowrap">
                  {!p.hasInfo
                    ? `starting · ratio ${p.ratio.toFixed(2)}`
                    : p.paused
                      ? `waiting to seed · ratio ${p.ratio.toFixed(2)}`
                      : [
                          p.upRate >= 1024 && `↑ ${rate(p.upRate)}`,
                          `ratio ${p.ratio.toFixed(2)}`,
                          `${bytes(p.uploaded)} up`,
                          plural(p.peers, 'peer'),
                        ]
                          .filter(Boolean)
                          .join(' · ')}
                </span>
              </li>
            ))}
          </ul>
        </section>
      )}

      <Retired />

      <Blocklist />

      {status.recent.length > 0 && (
        <section>
          <h2>Recent</h2>
          <ul className="list">
            {status.recent.map((d) => (
              <li key={d.id}>
                <span className="release-name">{d.name}</span>
                <StateBadge state={d.state} />
              </li>
            ))}
          </ul>
        </section>
      )}

      {s.log.length > 0 && (
        <section>
          <h2>Activity</h2>
          <pre className="log">{s.log.join('\n')}</pre>
        </section>
      )}
    </>
  )
}

/**
 * Links to play a download's video files while it downloads, in VLC, mpv, Infuse, Kodi or another player that opens
 * a network address. What isn't downloaded yet is fetched first when the player gets to it.
 */
function StreamLinks({ id }: { id: number }) {
  const links = useData(() => api.streamFiles(id), [id], 5000)
  const [copied, setCopied] = useState('')
  if (links.error) return <Notice kind="error">{links.error}</Notice>
  if (!links.data) return <Spinner label="Finding its video files…" />
  const { files, playlist } = links.data
  if (files.length === 0) return <p className="small muted">It has no video file to play.</p>
  const full = (url: string) => new URL(url, document.baseURI).href
  // The clipboard is only there on HTTPS and localhost; elsewhere the link is selected to copy by hand.
  const canCopy = window.isSecureContext && !!navigator.clipboard
  const copy = (url: string) =>
    navigator.clipboard.writeText(full(url)).then(
      () => setCopied(url),
      () => setCopied(''),
    )
  return (
    <div className="stream-links">
      <p className="small muted">
        Open a link in a player that plays network addresses (VLC: Media → Open Network Stream). It starts within
        seconds when the download is faster than the video; skipping ahead waits a moment for that part. Anyone with a
        link can play it, until the download stops seeding.
      </p>
      <ul className="list">
        {files.map((f) => (
          <li key={f.index} className="stream-file">
            <span className="stream-what">
              <span className="release-name">{f.name}</span>
              <span className="small muted">
                {f.size > 0 ? Math.floor((f.done / f.size) * 100) : 100}% of {bytes(f.size)}
              </span>
            </span>
            <input
              className="stream-url"
              readOnly
              value={full(f.url)}
              aria-label={`Link to ${f.name}`}
              onFocus={(e) => e.currentTarget.select()}
            />
            {canCopy && (
              <button className="button small" onClick={() => copy(f.url)}>
                {copied === f.url ? 'Copied' : 'Copy link'}
              </button>
            )}
          </li>
        ))}
      </ul>
      {files.length > 1 && (
        <div className="actions">
          <a className="button small" href={playlist} download>
            Download playlist (.m3u)
          </a>
          <span className="small muted">all {files.length} in one, for VLC or mpv</span>
        </div>
      )}
    </div>
  )
}

/** Seeds that reached the seed ratio lately. Those that did in the last minutes get a stamp. */
function Retired() {
  const retired = useData(() => api.history({ events: 'seeded', limit: 5 }), [], 15000)
  const events = retired.data?.events ?? []
  if (events.length === 0) return null
  return (
    <section>
      <h2>Retired</h2>
      <p className="muted small">Reached the seed ratio and stopped seeding. Their files stay in the library.</p>
      <ul className="list">
        {events.map((e) => {
          const fresh = Date.now() - Date.parse(e.at) < 10 * 60 * 1000
          // The detail reads "<release>: uploaded 4.20 GB, ratio 1.00".
          const [name, result] = (e.detail ?? '').split(/: (?=uploaded)/)
          const when = new Date(e.at).toLocaleString('en-GB', {
            day: 'numeric',
            month: 'short',
            hour: '2-digit',
            minute: '2-digit',
          })
          return (
            <li key={e.id} className={fresh ? 'seed seed-retired-now' : 'seed'}>
              <RatioRing ratio={1} target={1} done />
              <span className="seed-what">
                {e.inLibrary && e.mediaId ? (
                  <a href={href(`/media/${e.mediaId}`)} className="release-name">
                    {name || e.title}
                  </a>
                ) : (
                  <span className="release-name">{name || e.title}</span>
                )}
                {fresh && <span className="stamp">Retired</span>}
              </span>
              <span className="small muted nowrap">{[result, when].filter(Boolean).join(' · ')}</span>
            </li>
          )
        })}
      </ul>
    </section>
  )
}

/** How many blocklist entries show before "Show all". */
const blocklistShown = 10

/** Releases that failed and are not grabbed again by themselves, with a way to take them off the list. */
function Blocklist() {
  const list = useData(api.blocklist, [], 30000)
  const action = useAction()
  const [all, setAll] = useState(false)
  const entries = list.data ?? []
  if (entries.length === 0) return null
  const shown = all ? entries : entries.slice(0, blocklistShown)
  const day = (iso: string) => new Date(iso).toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })
  const unblock = (name: string) => action.run(() => api.unblock([name]).then(list.reload), `unblock:${name}`)
  // Entries from before reasons were kept may be old failures for want of peers, which would have been let go long ago.
  const unknown = entries.filter((e) => !e.reason).map((e) => e.name)
  const unblockUnknown = () => {
    if (confirm(`Remove the ${plural(unknown.length, 'release')} on the blocklist with no reason kept?`))
      action.run(() => api.unblock(unknown).then(list.reload), 'unblock-unknown')
  }
  return (
    <section>
      <h2>Blocklist</h2>
      <p className="muted small">
        Releases that failed, which are not grabbed again by themselves. Those that failed for want of peers are let go
        after a week; fakes and those marked as failed stay until removed. A release removed here can be grabbed when its
        movie or episode is next searched for, or now with “Search for wanted now”.
      </p>
      {action.error && <Notice kind="error">{action.error}</Notice>}
      <ul className="list">
        {shown.map((e) => (
          <li key={e.name}>
            <span className="release-name">{e.name}</span>
            <span className="small muted nowrap">
              {[e.reason || 'reason not kept', e.until ? `until ${day(e.until)}` : 'for good'].join(' · ')}
            </span>
            <button className="button small" disabled={action.busy} onClick={() => unblock(e.name)}>
              <Busy on={action.pending === `unblock:${e.name}`}>Remove</Busy>
            </button>
          </li>
        ))}
      </ul>
      <div className="actions">
        {entries.length > blocklistShown && (
          <button className="button small" onClick={() => setAll(!all)}>
            {all ? 'Show fewer' : `Show all ${entries.length}`}
          </button>
        )}
        {unknown.length > 0 && (
          <button className="button small" disabled={action.busy} onClick={unblockUnknown}>
            <Busy on={action.pending === 'unblock-unknown'}>Remove the {plural(unknown.length, 'one', 'ones')} with no reason</Busy>
          </button>
        )}
      </div>
    </section>
  )
}

/** How much has been downloaded and uploaded, and whether anything moves right now. */
function Totals() {
  const status = useStatus()
  if (!status) return null
  const { transfer: t, active, seeding } = status.status
  const ratio = t.downloaded > 0 ? (t.uploaded / t.downloaded).toFixed(2) : '–'
  return (
    <section className="totals" aria-label="Data transferred">
      <div className="total">
        <span className="total-label">Downloaded</span>
        <strong className="total-value">{bytes(t.downloaded)}</strong>
        <span className="small muted">{bytes(t.sessionDownloaded)} since unified started</span>
      </div>
      <div className="total">
        <span className="total-label">Uploaded</span>
        <strong className="total-value">{bytes(t.uploaded)}</strong>
        <span className="small muted">
          {bytes(t.sessionUploaded)} since unified started · overall ratio {ratio}
        </span>
      </div>
      <div className="total total-now">
        <span className="total-label">Right now</span>
        <NowMoving downloading={active.length} seeding={seeding.filter((p) => !p.paused).length} />
      </div>
    </section>
  )
}

/** Whether anything downloads or uploads now, and how fast. Rates below 1 KiB/s count as idle. */
export function NowMoving({ downloading, seeding }: { downloading: number; seeding: number }) {
  const t = useStatus()?.status.transfer
  if (!t) return null
  const down = t.downRate >= 1024
  const up = t.upRate >= 1024
  return (
    <span className="now-moving">
      <span className={down ? 'moving moving-down' : 'moving'}>
        ↓ {down ? rate(t.downRate) : 'idle'}
        {downloading > 0 && <span className="small muted"> · {plural(downloading, 'download')}</span>}
      </span>
      <span className={up ? 'moving moving-up' : 'moving'}>
        ↑ {up ? rate(t.upRate) : 'idle'}
        {seeding > 0 && <span className="small muted"> · {plural(seeding, 'seed')}</span>}
      </span>
    </span>
  )
}

/** The speed limits in force, and how peers are connected. */
function Transfer() {
  const status = useStatus()
  if (!status) return null
  const { limits, active, seeding } = status.status
  const running = [...active, ...seeding.filter((p) => !p.paused)]
  const utp = running.reduce((n, p) => n + p.utp, 0)
  const tcp = running.reduce((n, p) => n + p.tcp, 0)
  const limit = (n: number) => (n > 0 ? rate(n) : 'no limit')
  const speeds =
    limits.download > 0 || limits.upload > 0
      ? `${limits.alt ? 'Alternative speed limits' : 'Speed limits'}: download ${limit(limits.download)}, upload ${limit(limits.upload)}`
      : 'No speed limits'
  return (
    <p className="muted small transfer-line">
      {speeds} (<a href={href('/settings')}>change</a>) ·{' '}
      <a href="api/debug/peers" target="_blank" rel="noreferrer">
        Peer details
      </a>
      {utp + tcp > 0 && (
        <>
          {' · '}
          {plural(utp + tcp, 'peer connection')}: {utp} uTP, {tcp} TCP
        </>
      )}
    </p>
  )
}
