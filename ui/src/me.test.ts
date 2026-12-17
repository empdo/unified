import { describe, expect, it } from 'vitest'
import type { Me } from './api'
import { askedByText, outOfSpace } from './me'

const me = (over: Partial<Me> = {}): Me => ({ id: 7, name: 'bob', admin: false, via: 'jellyfin', space: null, ...over })

describe('askedByText', () => {
  const alice = { id: 3, name: 'alice' }
  const owner = { id: 0, name: '' }
  it('says nothing for no one', () => expect(askedByText([], me())).toBe(''))
  it('names one person, "you" for the viewer and "the owner" for id 0', () => {
    expect(askedByText([alice], me())).toBe('alice')
    expect(askedByText([{ id: 7, name: 'bob' }], me())).toBe('you')
    expect(askedByText([owner], me())).toBe('the owner')
    expect(askedByText([{ id: 9, name: '' }], me())).toBe('someone')
  })
  it('lists several as a sentence, with "you" last', () => {
    expect(askedByText([{ id: 7, name: 'bob' }, alice], me())).toBe('alice and you')
    expect(askedByText([{ id: 7, name: 'bob' }, alice, owner], me())).toBe('alice, the owner and you')
  })
})

describe('outOfSpace', () => {
  it('is false without a space or without a limit', () => {
    expect(outOfSpace(me())).toBe(false)
    expect(outOfSpace(me({ space: { used: 99, limit: 0 } }))).toBe(false)
  })
  it('is true at or over the limit', () => {
    expect(outOfSpace(me({ space: { used: 9, limit: 10 } }))).toBe(false)
    expect(outOfSpace(me({ space: { used: 10, limit: 10 } }))).toBe(true)
  })
})
