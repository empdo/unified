import { act, renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it } from 'vitest'
import { href, navigate, useRoute } from './router'

// The route lives in the hash; jsdom fires hashchange as a browser does.
const go = async (hash: string) => {
  await act(async () => {
    window.location.hash = hash
    await new Promise((r) => setTimeout(r, 0))
  })
}

beforeEach(() => go(''))

describe('href', () => {
  it('makes a hash link', () => expect(href('/media/3')).toBe('#/media/3'))
})

describe('useRoute', () => {
  it('is the library with no hash', () => {
    const { result } = renderHook(() => useRoute())
    expect(result.current.parts).toEqual([])
    expect([...result.current.params]).toEqual([])
  })

  it('splits the path and reads the query', async () => {
    const { result } = renderHook(() => useRoute())
    await go('#/media/3?season=1&x=a%20b')
    expect(result.current.parts).toEqual(['media', '3'])
    expect(result.current.params.get('season')).toBe('1')
    expect(result.current.params.get('x')).toBe('a b')
  })

  it('takes a hash without the slash, and ignores extra slashes', async () => {
    const { result } = renderHook(() => useRoute())
    await go('#settings')
    expect(result.current.parts).toEqual(['settings'])
    await go('#//activity//')
    expect(result.current.parts).toEqual(['activity'])
  })

  it('follows navigate()', async () => {
    const { result } = renderHook(() => useRoute())
    await act(async () => {
      navigate('/calendar')
      await new Promise((r) => setTimeout(r, 0))
    })
    expect(result.current.parts).toEqual(['calendar'])
  })
})
