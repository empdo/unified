import { useMemo, useState } from 'react'
import { ArrowDown, ArrowUp, Play, ShieldCheck } from 'lucide-react'
import { api, type BlockEntry, type Progress } from '../api'
import { Busy, Notice, ProgressBar, RatioRing, Spinner, Stack, StateBadge, stuckReason } from '../components'
import { useConfirm } from '../confirm'
import { bytes, num, plural, rate, timeLeft } from '../format'
import { useAction, useData, usePageTitle, useSettled, type Data } from '../hooks'
import { CountUp, useEntrance } from '../motion'
import { href } from '../router'
import { useStatus } from '../status'
import { useMember } from '../me'
import { failureWords, tidy } from './History'

/**
 * What runs now: downloads, the queue, seeds, and seeds that just retired.
 * Members see what downloads and what waits, in plain words, and may play
 * a download; giving up on one, the machinery and seeding are for admins.
 */
export default function NowView() {
  usePageTitle('Activity')
  const member = useMember()
  const status = useStatus()
  const action = useAction()
  const confirm = useConfirm()
  const library = useData(api.library, [], 30000)
  const titles = useMemo(() => new Map((library.data ?? []).map((m) => [m.id, m.title])), [library.data])
  // The download whose play links are open.
  const [playing, setPlaying] = useState<number | null>(null)
  const settled = useSettled()
  // What runs comes in as the view opens; the status polled in after that changes in place.
  const entering = useEntrance(!!status)
  if (!status) return <Spinner label="Loading…" />
  const s = status.status
  const title = (p: Progress) => titles.get(p.mediaId) ?? tidy(p.name)

  const giveUp = async (p: Progress) => {
    const ok = await confirm({
      title: `Give up on this release of ${title(p)}?`,
      body: `${tidy(p.name)} goes on the blocklist until you allow it again, and unified searches for another release.`,
      confirm: 'Give up on it',
    })
    if (ok) action.run(() => api.failDownload(p.id), `fail${p.id}`)
  }
  const giveUpButton = (p: Progress) =>
    !member && (
      <button
        className="button quiet small"
        onClick={() => giveUp(p)}
        disabled={action.busy}
        title="Blocks this release and searches for another one"
      >
        <Busy on={action.pending === `fail${p.id}`}>Give up on this release</Busy>
      </button>
    )

  const idle = s.active.length === 0 && s.queued.length === 0 && (member || s.seeding.length === 0) && !s.search.current

  return (
    <div className="activity-now" data-enter={entering || undefined}>
      {member ? null : s.vpnError ? (
        <Notice kind="error">
          The VPN is down: {s.vpnError}. Torrents are stopped until it is back, so nothing leaks outside it.
        </Notice>
      ) : (
        !s.vpn && (
          <Notice kind="warn">
            Torrent traffic is not bound to a VPN, so it goes out over your own connection. Name the VPN's network
            interface as <code>vpn_interface</code> in the config file.
          </Notice>
        )
      )}
      {!member && s.dbError && (
        <Notice kind="error">
          unified can't save to its database: {s.dbError}. Downloads keep running, but nothing new is grabbed and
          finished downloads wait to be imported until it can; it keeps trying by itself. Check that the disk with the
          data folder has free space.
        </Notice>
      )}
      {action.error && <Notice kind="error">{action.error}</Notice>}
      {!member && <Wire />}

      {idle ? (
        <div className="empty">
          <h2>Nothing is downloading</h2>
          <p>
            {member
              ? 'What you ask for shows up here while it downloads. Search for a movie or show at the top of the page, or browse Discover, to ask for something.'
              : 'Wanted movies and episodes are searched for every 30 minutes. Mark something as wanted in the library, or search for what is wanted now.'}
          </p>
          <div className="actions">
            <a className="button" href={href('/')}>
              Open the library
            </a>
            <a className="button" href={href('/activity/history?show=downloads')}>
              See what happened
            </a>
          </div>
        </div>
      ) : (
        <section aria-labelledby="downloading-title">
          <div className="section-head">
            <h2 id="downloading-title">Downloading</h2>
            {s.active.length > 0 && (
              <span className="count">
                <CountUp value={s.active.length} />
              </span>
            )}
          </div>
          {s.active.length === 0 && !s.search.current && <p className="muted">Nothing is downloading right now.</p>}
          {(s.active.length > 0 || s.search.current) && (
            <ul className="downloads enter-each" data-settled={settled || undefined}>
              {s.search.current && (
                <li className="dl">
                  <div className="dl-head">
                    <div className="dl-what">
                      <StateBadge state="searching" label="Searching" />
                      <h3>
                        <a className="plain" href={href(`/media/${s.search.current.mediaId}`)}>
                          {s.search.current.label}
                        </a>
                      </h3>
                    </div>
                  </div>
                  <div className="bar bar-indeterminate" aria-hidden="true">
                    <div />
                  </div>
                  <p className="dl-meta">
                    {member ? 'Looking for it' : 'Looking for releases on the indexers'}
                    {s.search.queued > 0 && ` · ${num(s.search.queued)} more wanted ${s.search.queued === 1 ? 'waits' : 'wait'} their turn`}
                  </p>
                </li>
              )}
              {s.active.map((p) => {
                const stuck = member ? stuckReason(p) && memberStuck : stuckReason(p)
                return (
                  <li className="dl" key={p.id}>
                    <div className="dl-head">
                      <div className="dl-what">
                        <StateBadge state="downloading" percent={p.hasInfo ? p.percent : 0} label={ticketLabel(p)} />
                        <h3>
                          <a className="plain" href={href(`/media/${p.mediaId}`)}>
                            {title(p)}
                          </a>
                        </h3>
                        {!member && <span className="release-name dl-release">{tidy(p.name)}</span>}
                      </div>
                      <div className="actions dl-actions">
                        {p.hasInfo && p.status !== 'importing' && (
                          <button
                            className="button small"
                            aria-expanded={playing === p.id}
                            onClick={() => setPlaying(playing === p.id ? null : p.id)}
                            title="Links to play it in VLC or another player while it downloads"
                          >
                            <Play size={16} aria-hidden="true" />
                            Play
                          </button>
                        )}
                        {p.status !== 'importing' && giveUpButton(p)}
                      </div>
                    </div>
                    {p.status === 'importing' ? (
                      <div className="bar bar-indeterminate" aria-hidden="true">
                        <div />
                      </div>
                    ) : (
                      <ProgressBar percent={p.hasInfo ? p.percent : 0} live={p.rate > 0} label={`${title(p)} downloaded`} />
                    )}
                    <p className="dl-meta">{progressWords(p, member)}</p>
                    {stuck && <p className="dl-stuck">{stuck}</p>}
                    {playing === p.id && <StreamLinks id={p.id} />}
                  </li>
                )
              })}
            </ul>
          )}
        </section>
      )}

      {s.queued.length > 0 && (
        <section aria-labelledby="queued-title">
          <div className="section-head">
            <h2 id="queued-title">Queued</h2>
            <span className="count">
              <CountUp value={s.queued.length} />
            </span>
          </div>
          <p className="section-intro">
            {s.limits.maxDownloads > 0
              ? `${s.limits.maxDownloads === 1 ? 'One download runs' : `${num(s.limits.maxDownloads)} downloads run`} at a time; these start in this order as others finish.`
              : 'These start in this order.'}
          </p>
          <ol className="list rows enter-each" data-settled={settled || undefined}>
            {s.queued.map((p, i) => (
              <li key={p.id} className="row queue-row">
                <span className="row-pos" aria-hidden="true">
                  {p.position ?? i + 1}
                </span>
                <span className="row-main">
                  <a className="plain row-title" href={href(`/media/${p.mediaId}`)}>
                    {title(p)}
                  </a>
                  {!member && <span className="release-name row-release">{tidy(p.name)}</span>}
                </span>
                <span className="row-side">
                  <StateBadge state="queued" label={(p.position ?? i + 1) === 1 ? 'Queued, next' : 'Queued'} />
                  {p.total > 0 && <span className="small muted num">{bytes(p.total)}</span>}
                  {giveUpButton(p)}
                </span>
              </li>
            ))}
          </ol>
        </section>
      )}

      {!member && s.seeding.length > 0 && (
        <section aria-labelledby="seeding-title">
          <div className="section-head">
            <h2 id="seeding-title">Seeding</h2>
            <span className="count">
              <CountUp value={s.seeding.length} />
            </span>
          </div>
          <p className="section-intro">
            {status.seedRatio > 0
              ? `Each stops seeding at ratio ${status.seedRatio}, also counting what it uploaded before a restart.`
              : 'These seed for as long as unified runs, and again after a restart. Set a seed ratio in the settings to stop sooner.'}
            {s.limits.maxSeeds > 0 && ` ${s.limits.maxSeeds === 1 ? 'One download seeds' : `${num(s.limits.maxSeeds)} downloads seed`} at a time; the rest wait their turn.`}
          </p>
          <ul className="list rows enter-each">
            {s.seeding.map((p) => (
              <li key={p.id} className="row seed">
                <RatioRing ratio={p.ratio} target={status.seedRatio} paused={p.paused || !p.hasInfo} />
                <span className="row-main">
                  <a className="plain row-title" href={href(`/media/${p.mediaId}`)}>
                    {title(p)}
                  </a>
                  <span className="release-name row-release">{tidy(p.name)}</span>
                  <span className="row-facts">{seedWords(p)}</span>
                </span>
              </li>
            ))}
          </ul>
        </section>
      )}

      {!member && <Retired />}
    </div>
  )
}

/** A download that hasn't started, for members: what happens next, without the swarm. */
const memberStuck = "Nothing has arrived yet. If it doesn't start soon, unified tries another copy by itself."

/** The words on a running download's ticket. */
function ticketLabel(p: Progress): string {
  if (p.status === 'importing') return 'Copying'
  if (!p.hasInfo) return 'Starting'
  return `Downloading ${Math.floor(p.percent)}%`
}

/**
 * A running download's progress in words: "1.20 GB of 2.80 GB · 3.4 MB/s · 12 min left · 12 peers, 2 seeders";
 * for members, without the peers.
 */
function progressWords(p: Progress, member: boolean): string {
  if (p.status === 'importing') return `Downloaded. Copying ${bytes(p.total)} into the library…`
  if (!p.hasInfo) return member ? 'Starting' : `Asking peers for the list of files · ${plural(p.peers, 'peer')}`
  return [
    `${bytes(p.done)} of ${bytes(p.total)}`,
    rate(p.rate),
    timeLeft(p.done, p.total, p.rate),
    !member && `${plural(p.peers, 'peer')}, ${plural(p.seeders, 'seeder')}`,
  ]
    .filter(Boolean)
    .join(' · ')
}

/** A seed in words: "uploading at 310 KB/s · ratio 0.42 · 1.20 GB uploaded · 3 peers". */
function seedWords(p: Progress): string {
  if (!p.hasInfo) return `Starting · ratio ${p.ratio.toFixed(2)}`
  if (p.paused) return `Waiting for a seeding slot · ratio ${p.ratio.toFixed(2)}`
  return [
    p.upRate >= 1024 ? `uploading at ${rate(p.upRate)}` : 'nobody is downloading from it',
    `ratio ${p.ratio.toFixed(2)}`,
    `${bytes(p.uploaded)} uploaded`,
    plural(p.peers, 'peer'),
  ].join(' · ')
}

/**
 * The machinery in one quiet line: whether torrents go through the VPN, what
 * moves now, what has moved in all, the speed limits and the peer details.
 */
function Wire() {
  const status = useStatus()
  if (!status) return null
  const { transfer: t, limits, vpn, vpnError } = status.status
  const down = t.downRate >= 1024
  const up = t.upRate >= 1024
  const ratio = t.downloaded > 0 ? (t.uploaded / t.downloaded).toFixed(2) : undefined
  const limit = (n: number) => (n > 0 ? rate(n) : 'none')
  const speeds =
    limits.download > 0 || limits.upload > 0
      ? `${limits.alt ? 'Alternative speed limits' : 'Speed limits'}: ${limit(limits.download)} down, ${limit(limits.upload)} up`
      : 'No speed limits'
  return (
    <p className="wire enter">
      {vpn && !vpnError && (
        <span className="wire-vpn">
          <ShieldCheck size={16} aria-hidden="true" />
          Torrent traffic is bound to {vpn}
        </span>
      )}
      <span className={down || up ? 'wire-rates moving' : 'wire-rates'}>
        {down || up ? (
          <>
            <span>
              <ArrowDown size={15} aria-hidden="true" />
              <span className="visually-hidden">Downloading at</span>
              {down ? rate(t.downRate) : 'idle'}
            </span>
            <span>
              <ArrowUp size={15} aria-hidden="true" />
              <span className="visually-hidden">Uploading at</span>
              {up ? rate(t.upRate) : 'idle'}
            </span>
          </>
        ) : (
          'Idle'
        )}
      </span>
      {t.downloaded + t.uploaded > 0 ? (
        <span title={`${bytes(t.sessionDownloaded)} down and ${bytes(t.sessionUploaded)} up since unified started`}>
          {bytes(t.downloaded)} down and {bytes(t.uploaded)} up in all{ratio && `, ratio ${ratio}`}
        </span>
      ) : (
        <span>Nothing transferred yet</span>
      )}
      <span>
        {speeds} (<a href={href('/settings/downloads')}>change</a>)
      </span>
      <span>
        <a href="api/debug/peers" target="_blank" rel="noreferrer">
          Peer details
        </a>
      </span>
    </p>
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
                <Stack show={copied === f.url ? 1 : 0}>{['Copy link', 'Copied']}</Stack>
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
    <section aria-labelledby="retired-title">
      <div className="section-head">
        <h2 id="retired-title">Retired</h2>
      </div>
      <p className="section-intro">Reached the seed ratio and stopped seeding. Their files stay in the library.</p>
      <ul className="list rows">
        {events.map((e) => {
          const fresh = Date.now() - Date.parse(e.at) < 10 * 60 * 1000
          // The detail reads "<release>: uploaded 4.20 GB, ratio 1.00".
          const [name, result] = tidy(e.detail ?? '').split(/: (?=uploaded)/)
          const when = new Date(e.at).toLocaleString('en-GB', {
            day: 'numeric',
            month: 'short',
            hour: '2-digit',
            minute: '2-digit',
          })
          return (
            <li key={e.id} className={fresh ? 'row seed seed-retired-now' : 'row seed'}>
              <RatioRing ratio={1} target={1} done />
              <span className="row-main">
                <span className="seed-what">
                  {e.inLibrary && e.mediaId ? (
                    <a href={href(`/media/${e.mediaId}`)} className="plain row-title">
                      {e.title}
                    </a>
                  ) : (
                    <span className="row-title">{e.title}</span>
                  )}
                  {fresh && <span className="stamp">Retired</span>}
                </span>
                {name && <span className="release-name row-release">{name}</span>}
                <span className="row-facts">{[result, when].filter(Boolean).join(' · ')}</span>
              </span>
            </li>
          )
        })}
      </ul>
    </section>
  )
}

/** How many blocklist entries show before "Show all". */
const blocklistShown = 25

/** Releases that failed and are not grabbed again by themselves, with ways to allow them again. */
export function BlocklistView({ list }: { list: Data<BlockEntry[]> }) {
  usePageTitle('Blocklist · Activity')
  const action = useAction()
  const confirm = useConfirm()
  const [all, setAll] = useState(false)
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState<Set<string>>(new Set())
  if (list.error && !list.data) return <Notice kind="error">{list.error}</Notice>
  if (!list.data) return <Spinner label="Loading the blocklist…" />
  const entries = list.data

  const intro = (
    <p className="section-intro measure">
      A release that failed is not grabbed again by itself. Those that nobody was sharing are let go after a week;
      fakes and releases given up on stay until you allow them again. A release allowed again can be grabbed the next
      time its movie or episode is searched for, or now with “Search for wanted now”.
    </p>
  )
  if (entries.length === 0)
    return (
      <div className="empty">
        <h2>The blocklist is empty</h2>
        <p>When a release fails, it is put here so that it isn't grabbed again, and another release is tried.</p>
      </div>
    )

  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean)
  const matching = words.length
    ? entries.filter((e) => words.every((w) => tidy(e.name).toLowerCase().includes(w)))
    : entries
  const shown = all || words.length ? matching : matching.slice(0, blocklistShown)
  const chosen = entries.filter((e) => selected.has(e.name)).map((e) => e.name)
  const day = (iso: string) => new Date(iso).toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })

  const allow = (names: string[], key: string) =>
    action.run(async () => {
      await api.unblock(names)
      setSelected((s) => new Set([...s].filter((n) => !names.includes(n))))
      list.reload()
    }, key)
  // Entries from before reasons were kept may be old failures for want of peers, which would have been let go long ago.
  const unknown = entries.filter((e) => !e.reason).map((e) => e.name)
  const allowUnknown = async () => {
    const ok = await confirm({
      title: `Allow ${plural(unknown.length, 'release')} without a reason again?`,
      body: 'They were blocked before unified kept reasons, so most are likely old failures for want of peers. Each can be grabbed again the next time its movie or episode is searched for.',
      confirm: `Allow ${num(unknown.length)} again`,
    })
    if (ok) allow(unknown, 'unknown')
  }
  const toggle = (name: string) =>
    setSelected((s) => {
      const next = new Set(s)
      if (next.has(name)) next.delete(name)
      else next.add(name)
      return next
    })

  return (
    <>
      {intro}
      {action.error && <Notice kind="error">{action.error}</Notice>}
      <div className="block-tools">
        <label className="block-filter">
          <span className="visually-hidden">Filter the blocklist by name</span>
          <input
            type="search"
            placeholder={`Filter ${plural(entries.length, 'release')} by name`}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
        </label>
        <div className="actions">
          {words.length > 0 && matching.some((e) => !selected.has(e.name)) && (
            <button
              className="button"
              onClick={() => setSelected((s) => new Set([...s, ...matching.map((e) => e.name)]))}
            >
              Select the {matching.length} shown
            </button>
          )}
          {chosen.length > 0 ? (
            <>
              <button className="button ink" disabled={action.busy} onClick={() => allow(chosen, 'selected')}>
                <Busy on={action.pending === 'selected'}>Allow {chosen.length} selected</Busy>
              </button>
              <button className="button quiet" onClick={() => setSelected(new Set())}>
                Clear selection
              </button>
            </>
          ) : (
            unknown.length > 0 && (
              <button className="button" disabled={action.busy} onClick={allowUnknown}>
                <Busy on={action.pending === 'unknown'}>Allow {unknown.length} without a reason</Busy>
              </button>
            )
          )}
        </div>
      </div>
      {shown.length === 0 ? (
        <p className="muted block-none">
          No release on the blocklist has “{query.trim()}” in its name.{' '}
          <button type="button" className="link" onClick={() => setQuery('')}>
            Clear the filter
          </button>
        </p>
      ) : (
        <ul className="list blocklist" aria-label="Blocked releases">
          {shown.map((e) => (
            <li key={e.name} className={selected.has(e.name) ? 'block selected' : 'block'}>
              <input
                type="checkbox"
                id={`block-${encodeURIComponent(e.name)}`}
                checked={selected.has(e.name)}
                onChange={() => toggle(e.name)}
              />
              <label className="release-name block-name" htmlFor={`block-${encodeURIComponent(e.name)}`}>
                {tidy(e.name)}
              </label>
              <span className="row-facts block-facts" title={e.at ? `Blocked ${day(e.at)}` : undefined}>
                {capitalise(e.reason ? failureWords(e.reason) : 'reason not kept')} ·{' '}
                <span className="nowrap">{e.until ? `until ${day(e.until)}` : 'until allowed again'}</span>
              </span>
              <button
                className="button quiet small"
                disabled={action.busy}
                onClick={() => allow([e.name], `one:${e.name}`)}
                aria-label={`Allow again: ${tidy(e.name)}`}
              >
                <Busy on={action.pending === `one:${e.name}`}>Allow again</Busy>
              </button>
            </li>
          ))}
        </ul>
      )}
      {!words.length && matching.length > blocklistShown && (
        <div className="actions block-more">
          <button className="button small" onClick={() => setAll(!all)}>
            {all ? 'Show fewer' : `Show all ${num(entries.length)}`}
          </button>
        </div>
      )}
    </>
  )
}

const capitalise = (s: string) => s.charAt(0).toUpperCase() + s.slice(1)

/** The latest lines of unified's log, newest first. */
export function LogView() {
  usePageTitle('Log · Activity')
  const status = useStatus()
  if (!status) return <Spinner label="Loading…" />
  const lines = [...status.status.log].reverse()
  return (
    <>
      <p className="section-intro measure">
        What unified did lately, in its own words, newest first: the last {lines.length} lines since it started. For
        what happened to a movie or show, the history reads more easily.
      </p>
      {lines.length === 0 ? (
        <p className="muted">Nothing logged yet.</p>
      ) : (
        <ol className="log" aria-label="Log, newest first">
          {lines.map((line, i) => {
            // Each line starts with the time it was logged: "15:04  ".
            const m = line.match(/^(\d\d:\d\d)\s+(.*)$/s)
            return (
              <li key={lines.length - i}>
                <time className="log-time">{m ? m[1] : ''}</time>
                <span className="log-text">{m ? m[2] : line}</span>
              </li>
            )
          })}
        </ol>
      )}
    </>
  )
}
