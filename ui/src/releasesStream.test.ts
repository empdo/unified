import { describe, expect, it } from 'vitest'
import type { Candidate, ReleaseIndexer, ReleasesEvent } from './api.gen'
import { applyEvent, askedFrom, noReleases, took, troubled } from './releasesStream'

const cand = (title: string): Candidate => ({
  title, indexer: 'a', size: 1, seeders: 1, resolution: '', source: '', codec: '', group: '', tags: [], link: 'magnet:',
})
const ix = (name: string, state: ReleaseIndexer['state'], more: Partial<ReleaseIndexer> = {}): ReleaseIndexer => ({
  name, state, millis: 0, count: 0, ...more,
})

describe('applyEvent', () => {
  const start: ReleasesEvent = {
    event: 'start', query: 'Film 2020', candidates: [],
    indexers: [ix('a', 'searching'), ix('b', 'skipped', { error: 'no answer within 20s', until: '2026-12-17T15:40:00Z' }), ix('c', 'searching')],
  }

  it('starts with every indexer, as searching or skipped', () => {
    const s = applyEvent(noReleases, start)
    expect(s.started).toBe(true)
    expect(s.query).toBe('Film 2020')
    expect(s.indexers.map((i) => i.state)).toEqual(['searching', 'skipped', 'searching'])
  })

  it('settles an indexer where it is, whichever answers first, with the candidates so far', () => {
    let s = applyEvent(noReleases, start)
    s = applyEvent(s, { event: 'indexer', indexer: ix('c', 'answered', { count: 2, millis: 160 }), candidates: [cand('x'), cand('y')] })
    expect(s.indexers.map((i) => i.state)).toEqual(['searching', 'skipped', 'answered'])
    expect(s.candidates.map((c) => c.title)).toEqual(['x', 'y'])
    s = applyEvent(s, { event: 'indexer', indexer: ix('a', 'failed', { error: 'boom' }), candidates: [cand('y'), cand('x')] })
    expect(s.indexers.map((i) => i.name)).toEqual(['a', 'b', 'c'])
    expect(s.indexers[0].state).toBe('failed')
    expect(s.candidates.map((c) => c.title)).toEqual(['y', 'x'])
  })

  it('ends', () => {
    const s = applyEvent(applyEvent(noReleases, start), { event: 'end', candidates: [cand('x')] })
    expect(s.done).toBe(true)
    expect(s.candidates).toHaveLength(1)
  })

  it('starting again forgets the last search', () => {
    let s = applyEvent(noReleases, start)
    s = applyEvent(s, { event: 'end', candidates: [cand('x')] })
    s = applyEvent(s, { ...start, candidates: [] })
    expect(s.done).toBe(false)
    expect(s.candidates).toEqual([])
  })

  it('keeps the list on show when a search is asked again, until an indexer answers', () => {
    let s = applyEvent(noReleases, start)
    s = applyEvent(s, { event: 'end', candidates: [cand('x')] })
    s = applyEvent(s, start, true)
    expect(s.candidates.map((c) => c.title)).toEqual(['x'])
    expect(s.done).toBe(false)
    s = applyEvent(s, { event: 'indexer', indexer: ix('a', 'answered'), candidates: [cand('z')] })
    expect(s.candidates.map((c) => c.title)).toEqual(['z'])
  })

  it('lists those to ask again', () => {
    const s = applyEvent(noReleases, start)
    expect(troubled(s.indexers).map((i) => i.name)).toEqual(['b'])
  })
})

describe('took', () => {
  it('uses the unit that reads best', () => {
    expect(took(160)).toBe('160 ms')
    expect(took(1234)).toBe('1.2 s')
    expect(took(34000)).toBe('34 s')
  })
})

describe('askedFrom', () => {
  it('is a clock time, or nothing', () => {
    expect(askedFrom(undefined)).toBe('')
    expect(askedFrom('not a time')).toBe('')
    expect(askedFrom('2026-12-17T15:40:00')).toBe('15:40')
  })
})
