import type { Candidate, ReleaseIndexer, ReleasesEvent } from './api.gen'

// What the releases page knows of a search while the indexers answer: the
// server tells it in events (see ReleasesEvent), each with everything found
// so far, ranked.

export interface ReleasesState {
  /** What is searched for; empty before the search starts. */
  query: string
  /** Every indexer, in the order they are set up, as their part stands. */
  indexers: ReleaseIndexer[]
  candidates: Candidate[]
  /** The start has come. */
  started: boolean
  /** The end has come. */
  done: boolean
}

export const noReleases: ReleasesState = { query: '', indexers: [], candidates: [], started: false, done: false }

/**
 * With keep, a start leaves the candidates of the search before on show, for
 * a search asked again, until the first indexer answers.
 */
export function applyEvent(s: ReleasesState, ev: ReleasesEvent, keep = false): ReleasesState {
  const candidates = ev.candidates ?? s.candidates
  switch (ev.event) {
    case 'start':
      return { query: ev.query ?? '', indexers: ev.indexers ?? [], candidates: keep ? s.candidates : candidates, started: true, done: false }
    case 'indexer': {
      const got = ev.indexer
      if (!got) return { ...s, candidates }
      return { ...s, candidates, indexers: s.indexers.map((i) => (i.name === got.name ? got : i)) }
    }
    case 'end':
      return { ...s, candidates, done: true }
    default:
      return s
  }
}

/** How long an indexer took: "160 ms", "1.2 s", "34 s". */
export function took(ms: number): string {
  if (ms < 1000) return `${Math.round(ms)} ms`
  const s = ms / 1000
  return s < 10 ? `${s.toFixed(1)} s` : `${Math.round(s)} s`
}

/** The clock time an indexer is asked again from, as "15:40". */
export function askedFrom(until: string | undefined): string {
  if (!until) return ''
  const d = new Date(until)
  return isNaN(d.getTime()) ? '' : d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' })
}

/** The indexers that failed or were skipped: what the page offers to ask again. */
export const troubled = (indexers: ReleaseIndexer[]) => indexers.filter((i) => i.state === 'failed' || i.state === 'skipped')
