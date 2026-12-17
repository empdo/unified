import { render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { describe, expect, it } from 'vitest'
import type { Item, Me, Progress } from './api'
import { ItemStatus } from './itemstate'
import { MeContext } from './me'

const admin: Me = { id: 0, name: 'owner', admin: true, via: 'password', space: null }
const member: Me = { id: 5, name: 'bob', admin: false, via: 'jellyfin', space: null }

const as = (me: Me) => (children: ReactNode) => <MeContext.Provider value={{ me, reload: () => {} }}>{children}</MeContext.Provider>

const item = (over: Partial<Item> = {}): Item => ({ id: 1, season: 1, episode: 1, title: 'Pilot', airDate: '2020-01-01', state: 'wanted', ...over })

const download = (over: Partial<Progress> = {}): Progress =>
  ({
    id: 1,
    mediaId: 1,
    name: 'Show.S01E01.1080p.WEB',
    status: 'downloading',
    hasInfo: true,
    percent: 42.7,
    done: 400_000,
    total: 4_000_000,
    peers: 5,
    rate: 102_400,
    upRate: 0,
    uploaded: 0,
    ratio: 0,
    utp: 0,
    tcp: 0,
    seeders: 1,
    known: 5,
    best: 1,
    ...over,
  }) as Progress

const show = (it: Item, me: Me, dl?: Progress) => render(<ItemStatus item={it} download={dl} />, { wrapper: ({ children }) => as(me)(children) })
const text = (container: HTMLElement) => container.textContent ?? ''

describe('ItemStatus with an item that is not downloading', () => {
  it.each([
    ['ignored', 'Not wanted'],
    ['imported', 'In library'],
  ] as const)('shows %s as "%s"', (state, label) => {
    show(item({ state }), admin)
    expect(screen.getByText(label)).toBeTruthy()
  })

  it('shows a download that has no progress yet as just its state', () => {
    show(item({ state: 'downloading' }), admin)
    expect(screen.getByText('Downloading')).toBeTruthy()
  })
})

describe('wanted items', () => {
  it('says when something airs later, whoever looks', () => {
    const future = new Date(Date.now() + 40 * 864e5).toISOString().slice(0, 10)
    const { container } = show(item({ airDate: future }), member)
    expect(text(container)).toMatch(/^WantedAirs \d+ \w+ \d{4}$/)
  })

  it('does not say "airs" for a movie (season 0, episode 0)', () => {
    const future = new Date(Date.now() + 40 * 864e5).toISOString().slice(0, 10)
    const { container } = show(item({ season: 0, episode: 0, airDate: future }), admin)
    expect(text(container)).not.toMatch(/Airs/)
  })

  it('shows what has not been searched for yet', () => {
    show(item(), admin)
    expect(screen.getByText('Waiting to search')).toBeTruthy()
  })

  it('words a search for admins and members differently', () => {
    const searching = item({ search: { state: 'searching', at: new Date().toISOString() } })
    const a = show(searching, admin)
    expect(text(a.container)).toContain('Looking on the indexers')
    a.unmount()
    const m = show(searching, member)
    expect(text(m.container)).toContain('Looking for it')
    expect(text(m.container)).not.toMatch(/indexer/i)
  })

  it('keeps indexers out of what members read when nothing was found', () => {
    const missed = item({ search: { state: 'notFound', at: new Date().toISOString(), note: 'No indexers are set up' } })
    const a = show(missed, admin)
    expect(text(a.container)).toContain('No indexers are set up.')
    expect(text(a.container)).toMatch(/Last searched \d\d:\d\d\./)
    a.unmount()
    const m = show(missed, member)
    expect(text(m.container)).toContain('Not found yet; unified keeps looking.')
    expect(text(m.container)).not.toMatch(/indexer/i)
  })

  it('passes on a note about waiting for space, to members too', () => {
    const missed = item({ search: { state: 'notFound', at: new Date().toISOString(), note: 'Waiting for space' } })
    const m = show(missed, member)
    expect(text(m.container)).toContain('Waiting for space.')
  })

  it('dates an old search by day', () => {
    const missed = item({ search: { state: 'notFound', at: '2020-12-09T12:37:00' }, })
    const a = show(missed, admin)
    expect(text(a.container)).toMatch(/Last searched 9 Dec, 12:37\./)
  })

  it('says a file in the library is waiting for something better', () => {
    const upgrade = item({ path: '/media/x.mkv' })
    const a = show(upgrade, admin)
    expect(text(a.container)).toContain('Better quality wanted. Waiting to search.')
    a.unmount()
    const m = show(upgrade, member)
    expect(text(m.container)).toContain('A better copy is wanted; this one stays until it comes.')
  })
})

describe('downloads', () => {
  const dl = (p: Partial<Progress>, me: Me) => show(item({ state: 'downloading' }), me, download(p))

  it('shows percent and speed to admins, and the release name as a hint', () => {
    const { container } = dl({}, admin)
    expect(text(container)).toContain('Downloading 42%')
    expect(text(container)).toMatch(/100 KB\/s · \d+ min left/)
    expect(container.querySelector('[title="Show.S01E01.1080p.WEB"]')).toBeTruthy()
  })

  it('does not give members the release name', () => {
    const { container } = dl({}, member)
    expect(text(container)).toContain('Downloading 42%')
    expect(container.querySelector('[title]')).toBeNull()
  })

  it('shows a place in the queue', () => {
    const a = dl({ position: 3 }, admin)
    expect(text(a.container)).toContain('Queued #3')
    expect(text(a.container)).toContain('Starts when a download slot frees up')
    a.unmount()
    const m = dl({ position: 3 }, member)
    expect(text(m.container)).toContain('Waits its turn')
  })

  it('shows looking for peers before the torrent is known', () => {
    const a = dl({ hasInfo: false, peers: 2 }, admin)
    expect(text(a.container)).toContain('Finding peers…')
    expect(text(a.container)).toContain('Getting the torrent from 2 peers')
    a.unmount()
    const m = dl({ hasInfo: false }, member)
    expect(text(m.container)).toContain('Starting…')
  })

  it('shows waiting when nobody shares it', () => {
    const a = dl({ done: 0, peers: 0 }, admin)
    expect(text(a.container)).toContain('Waiting for peers')
    a.unmount()
    const m = dl({ done: 0, peers: 0 }, member)
    expect(text(m.container)).toContain('Waiting to start')
    expect(text(m.container)).toContain('Nobody is sharing it right now')
  })
})
