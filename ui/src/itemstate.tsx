import type { ReactNode } from 'react'
import type { Item, Progress } from './api'
import { ProgressBar, StateBadge, stuckReason } from './components'
import { airDate, plural, rate, timeLeft } from './format'

/** When it was last searched for: "Last searched 12:37", or "Last searched 9 Dec, 12:37" before today. */
function searched(iso: string): string {
  const d = new Date(iso)
  const time = d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' })
  if (d.toDateString() === new Date().toDateString()) return `Last searched ${time}`
  return `Last searched ${d.toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })}, ${time}`
}

/** A search's note as a sentence: "No indexers are set up." */
const sentence = (note: string) => (/[.!?]$/.test(note) ? note : note + '.')

/**
 * An episode's or movie's state, with what is happening to it: the search
 * for a release while it is wanted, and its download's progress after.
 * Pass the download to show its progress.
 */
export function ItemStatus({ item, download: p }: { item: Item; download?: Progress }) {
  if (item.state === 'wanted' && item.path) return <UpgradeStatus item={item} />
  if (item.state === 'wanted') return <WantedStatus item={item} />
  if (item.state !== 'downloading' || !p) return <StateBadge state={item.state} />
  if (p.position) {
    return (
      <Status title={p.name} badge={<StateBadge state="queued" label={`Queued #${p.position}`} />}>
        Starts when a download slot frees up
      </Status>
    )
  }
  if (!p.hasInfo) {
    return (
      <Status title={p.name} badge={<StateBadge state="searching" label="Finding peers…" />}>
        Getting the torrent from {p.peers > 0 ? plural(p.peers, 'peer') : 'peers'}
      </Status>
    )
  }
  if (p.done === 0 && p.peers === 0) {
    return (
      <Status title={p.name} badge={<StateBadge state="searching" label="Waiting for peers" />}>
        No one is sharing it right now
      </Status>
    )
  }
  const detail = stuckReason(p) ?? [rate(p.rate), timeLeft(p.done, p.total, p.rate)].filter(Boolean).join(' · ')
  return (
    <Status title={p.name} badge={<StateBadge state="downloading" label={`Downloading ${Math.floor(p.percent)}%`} />}>
      <ProgressBar percent={p.percent} />
      {detail}
    </Status>
  )
}

/** In the library, while a release in better quality is looked for. */
function UpgradeStatus({ item }: { item: Item }) {
  const s = item.search
  const how =
    s?.state === 'searching'
      ? 'Searching…'
      : s?.state === 'notFound'
        ? `${sentence(s.note ?? 'Nothing better found yet')} ${searched(s.at)}.`
        : 'Waiting to search.'
  return (
    <Status title={s?.note} badge={<StateBadge state="imported" />}>
      Better quality wanted. {how}
    </Status>
  )
}

function WantedStatus({ item }: { item: Item }) {
  const s = item.search
  const today = new Date().toISOString().slice(0, 10)
  if (item.airDate > today && (item.season > 0 || item.episode > 0)) {
    return <Status badge={<StateBadge state="wanted" />}>Airs {airDate(item.airDate)}</Status>
  }
  if (s?.state === 'searching') {
    return <Status badge={<StateBadge state="searching" label="Searching…" />}>Looking on the indexers</Status>
  }
  if (s?.state === 'notFound') {
    return (
      <Status title={s.note} badge={<StateBadge state="wanted" />}>
        {sentence(s.note ?? 'Nothing found')} {searched(s.at)}.
      </Status>
    )
  }
  return <Status badge={<StateBadge state="wanted" label="Waiting to search" />} />
}

function Status(props: { badge: ReactNode; title?: string; children?: ReactNode }) {
  return (
    <span className="item-status" title={props.title}>
      {props.badge}
      {props.children && <span className="small muted item-status-detail">{props.children}</span>}
    </span>
  )
}
