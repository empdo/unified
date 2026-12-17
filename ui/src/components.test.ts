import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Progress } from './api'
import { peersText, progressText, stuckReason } from './components'

const dl = (over: Partial<Progress> = {}): Progress =>
  ({
    id: 1, mediaId: 1, name: 'x', status: 'downloading', hasInfo: true, percent: 50, done: 2 ** 20, total: 2 ** 21,
    peers: 4, rate: 2 ** 20, upRate: 0, uploaded: 0, ratio: 0, utp: 3, tcp: 1, seeders: 1, known: 4, best: 1, ...over,
  }) as Progress

describe('peersText', () => {
  it('names the transports and the seeders', () => expect(peersText(dl())).toBe('4 peers (3 uTP, 1 TCP), 1 seeder'))
  it('leaves the transports out when there are none', () => expect(peersText(dl({ utp: 0, tcp: 0, peers: 0, seeders: 0 }))).toBe('0 peers, 0 seeders'))
})

describe('progressText', () => {
  it('describes a running download', () =>
    expect(progressText(dl())).toBe('50.0% · 1.0 MB of 2.0 MB · 1.0 MB/s · 4 peers (3 uTP, 1 TCP), 1 seeder'))
  it('drops the speed when stalled', () => expect(progressText(dl({ rate: 0 }))).not.toContain('/s'))
  it('says it is fetching metadata first', () => expect(progressText(dl({ hasInfo: false, peers: 1 }))).toBe('Fetching metadata · 1 peer'))
  it('says it is copying while importing', () => expect(progressText(dl({ status: 'importing' }))).toMatch(/^Downloaded · copying 2\.0 MB/))
})

describe('stuckReason', () => {
  const now = Date.parse('2026-01-01T12:10:00Z')
  beforeEach(() => vi.spyOn(Date, 'now').mockReturnValue(now))
  afterEach(() => vi.restoreAllMocks())
  const stuck = (over: Partial<Progress> = {}) => dl({ done: 0, started: '2026-01-01T12:00:00Z', ...over })

  it('says nothing while importing, before metadata or once bytes arrive', () => {
    expect(stuckReason(stuck({ status: 'importing' }))).toBeUndefined()
    expect(stuckReason(stuck({ hasInfo: false }))).toBeUndefined()
    expect(stuckReason(dl({ done: 1 }))).toBeUndefined()
  })
  it('gives a download a minute before judging it', () =>
    expect(stuckReason(stuck({ started: '2026-01-01T12:09:30Z', peers: 0 }))).toBeUndefined())
  it('tells a swarm nobody is in from one that will not send', () => {
    expect(stuckReason(stuck({ peers: 0, known: 0 }))).toMatch(/^No peers found/)
    expect(stuckReason(stuck({ peers: 0, known: 3 }))).toMatch(/^Knows of 3 peers but can't connect/)
    expect(stuckReason(stuck({ peers: 5, best: 0 }))).toMatch(/^None of the 5 connected peers/)
    expect(stuckReason(stuck({ peers: 5, best: 0.4, seeders: 0 }))).toContain('peers with up to 40% of it')
    expect(stuckReason(stuck({ peers: 5, seeders: 2 }))).toContain('Connected to 2 seeders, but nothing has arrived in 10 minutes')
  })
  it('adds when another release is tried', () =>
    expect(stuckReason(stuck({ peers: 0, known: 0, givesUpAt: '2026-01-01T12:30:00' }))).toMatch(/Another release is tried at \d\d:\d\d unless it starts\.$/))
})
