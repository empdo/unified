import { TriangleAlert } from 'lucide-react'
import { useRef, useState, type CSSProperties, type ReactNode } from 'react'
import type { Progress } from './api'
import { bytes, num, plural, rate, stateLabel } from './format'

export function Poster({ src, title, size = 'md' }: { src: string; title: string; size?: 'xs' | 'sm' | 'md' | 'lg' | 'lead' | 'stub' }) {
  const [failed, setFailed] = useState(false)
  if (!src || failed) {
    return (
      <div className={`poster poster-${size} poster-empty`} aria-hidden="true">
        <span>{initial(title)}</span>
      </div>
    )
  }
  return (
    <img
      className={`poster poster-${size}`}
      src={src}
      alt=""
      loading="lazy"
      onError={() => setFailed(true)}
    />
  )
}

/**
 * The letter a poster without an image shows: the title's first letter or
 * digit, so "🎃 Halloween" shows H rather than half an emoji.
 */
function initial(title: string): string {
  const c = title.match(/[\p{L}\p{N}]/u)?.[0] ?? Array.from(title)[0] ?? ''
  return c.toUpperCase()
}

// Which ticket each state is printed on (see .tk in styles/base.css).
const TICKETS: Record<string, string> = {
  wanted: 'booked',
  searching: 'searching',
  queued: 'queued',
  downloading: 'printing',
  imported: 'punched',
  done: 'punched',
  ignored: 'unused',
  failed: 'torn',
}

/**
 * An item's state as a small admission ticket: booked when wanted, printing
 * while it downloads (filled to percent), punched once in the library,
 * unused when not wanted, torn when it failed. The label always names the
 * state, so the colour is never the only cue.
 */
export function StateBadge({ state, label, percent }: { state: string; label?: string; percent?: number }) {
  // How much of the printing ticket is inked, 0 to 1 (see .tk-printing::before).
  const style = percent !== undefined ? ({ '--f': Math.max(0, Math.min(100, percent)) / 100 } as CSSProperties) : undefined
  const ticket = TICKETS[state] ?? 'unused'
  // A ticket whose state changes while in view is printed anew (tk-changed);
  // one that shows up with the page is not.
  const shown = useRef(ticket)
  const changed = useRef(false)
  if (shown.current !== ticket) {
    shown.current = ticket
    changed.current = true
  }
  return (
    <span key={ticket} className={`tk tk-${ticket}${changed.current ? ' tk-changed' : ''}`} style={style}>
      {ticket === 'torn' && <TriangleAlert size={12} strokeWidth={2.5} aria-hidden="true" />}
      {label ?? stateLabel(state)}
    </span>
  )
}

/** A progress bar; live while bytes are moving, which runs a sheen along it. */
export function ProgressBar({ percent, label, live }: { percent: number; label?: string; live?: boolean }) {
  const p = Math.max(0, Math.min(100, percent))
  return (
    <div
      className={live ? 'bar bar-live' : 'bar'}
      role="progressbar"
      aria-label={label ?? 'Downloaded'}
      aria-valuenow={Math.round(percent)}
      aria-valuemin={0}
      aria-valuemax={100}
    >
      <div style={{ '--p': `${p}%` } as CSSProperties} />
    </div>
  )
}

/** One line describing a download's progress. */
export function progressText(p: Progress): string {
  if (p.status === 'importing') return `Downloaded · copying ${bytes(p.total)} into the library…`
  if (!p.hasInfo) return `Fetching metadata · ${plural(p.peers, 'peer')}`
  return [`${p.percent.toFixed(1)}%`, `${bytes(p.done)} of ${bytes(p.total)}`, rate(p.rate), peersText(p)]
    .filter(Boolean)
    .join(' · ')
}

/** Peers, how they are connected, and how many are seeders: "12 peers (9 uTP, 3 TCP), 2 seeders". */
export function peersText(p: Progress): string {
  const transports = p.utp + p.tcp > 0 ? ` (${num(p.utp)} uTP, ${num(p.tcp)} TCP)` : ''
  return `${plural(p.peers, 'peer')}${transports}, ${plural(p.seeders, 'seeder')}`
}

/**
 * Why a download that has its metadata has nothing yet, judging by who it is
 * connected to: whether it is the swarm, or peers that won't send.
 */
export function stuckReason(p: Progress): string | undefined {
  if (p.status === 'importing') return undefined
  if (!p.hasInfo || p.done > 0) return undefined
  const minutes = p.started ? (Date.now() - Date.parse(p.started)) / 60000 : 0
  if (minutes < 1) return undefined
  const reason = swarmReason(p, minutes)
  if (!p.givesUpAt) return reason
  const at = new Date(p.givesUpAt).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' })
  return `${reason} Another release is tried at ${at} unless it starts.`
}

function swarmReason(p: Progress, minutes: number): string {
  if (p.peers === 0) {
    return p.known === 0
      ? 'No peers found: nobody seems to be sharing this release right now.'
      : `Knows of ${plural(p.known, 'peer')} but can't connect to any of them.`
  }
  if (p.best === 0) {
    return `None of the ${num(p.peers)} connected peers has any of it yet, so there is no seeder to download from.`
  }
  const who = p.seeders > 0 ? plural(p.seeders, 'seeder') : `peers with up to ${Math.round(p.best * 100)}% of it`
  return `Connected to ${who}, but nothing has arrived in ${Math.round(minutes)} minutes: they aren't sending anything yet. See Peer details.`
}

/** A message in the page. Errors are announced at once, the rest politely. */
export function Notice({ kind = 'info', children }: { kind?: 'info' | 'warn' | 'error'; children: ReactNode }) {
  return (
    <div className={`notice notice-${kind}`} role={kind === 'error' ? 'alert' : 'status'}>
      {children}
    </div>
  )
}

/**
 * Labels that take turns in one place, the one at index show visible. The
 * place is as wide as the widest, so a button doesn't change size, and
 * shift what is beside it, when its label changes.
 */
export function Stack({ show, children }: { show: number; children: ReactNode[] }) {
  return (
    <span className="stack">
      {children.map((c, i) => (
        <span key={i} className={i === show ? undefined : 'stack-off'} aria-hidden={i === show ? undefined : true}>
          {c}
        </span>
      ))}
    </span>
  )
}

/** A button's label, or while its action runs, a spinner and busyLabel, in the same room. */
export function Busy({ on, label, children }: { on: boolean; label?: string; children: ReactNode }) {
  return (
    <Stack show={on ? 1 : 0}>
      {[
        children,
        <>
          <span className="spinner spinner-inline" aria-hidden="true" />
          {label ?? children}
        </>,
      ]}
    </Stack>
  )
}

export function Spinner({ label }: { label: string }) {
  return (
    <div className="spinner-row">
      <span className="spinner" aria-hidden="true" />
      {label}
    </div>
  )
}

/**
 * A seed's ratio as a ring filling towards the seed ratio where it stops
 * (towards 1 with no limit). Done rings are full and show a check.
 */
export function RatioRing({ ratio, target, paused, done }: { ratio: number; target: number; paused?: boolean; done?: boolean }) {
  const r = 16
  const c = 2 * Math.PI * r
  const share = done ? 1 : Math.min(ratio / (target > 0 ? target : 1), 1)
  const label = done
    ? 'Done seeding'
    : target > 0
      ? `Ratio ${ratio.toFixed(2)} of ${target}`
      : `Ratio ${ratio.toFixed(2)}, no limit`
  return (
    <svg className={`ring${paused ? ' ring-paused' : ''}${done ? ' ring-done' : ''}`} viewBox="0 0 40 40" role="img" aria-label={label}>
      <title>{label}</title>
      <circle className="ring-track" cx="20" cy="20" r={r} />
      <circle
        className="ring-fill"
        cx="20"
        cy="20"
        r={r}
        strokeDasharray={`${share * c} ${c}`}
        transform="rotate(-90 20 20)"
      />
      {done ? (
        <path className="ring-check" d="M13 20.5l4.5 4.5L27 15.5" />
      ) : (
        <text x="20" y="20" className="ring-text" textAnchor="middle" dominantBaseline="central">
          {ratio >= 10 ? Math.round(ratio) : ratio.toFixed(ratio >= 1 ? 1 : 2).replace(/^0/, '')}
        </text>
      )}
    </svg>
  )
}
