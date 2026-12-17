import { describe, expect, it } from 'vitest'
import { airDate, bytes, episodeCode, num, plural, rate, stateLabel, timeLeft } from './format'

describe('bytes', () => {
  it('picks the unit by size', () => {
    expect(bytes(0)).toBe('0 KB')
    expect(bytes(1536)).toBe('2 KB')
    expect(bytes(5 * 2 ** 20)).toBe('5.0 MB')
    expect(bytes(1.5 * 2 ** 30)).toBe('1.50 GB')
    expect(bytes(3 * 2 ** 40)).toBe('3.00 TB')
  })
  it('switches unit exactly at the boundary', () => {
    expect(bytes(2 ** 20 - 1)).toBe('1024 KB')
    expect(bytes(2 ** 20)).toBe('1.0 MB')
    expect(bytes(2 ** 30)).toBe('1.00 GB')
  })
})

describe('rate', () => {
  it('is empty when nothing moves', () => {
    expect(rate(0)).toBe('')
    expect(rate(-1)).toBe('')
  })
  it('adds /s', () => expect(rate(2 ** 20)).toBe('1.0 MB/s'))
})

describe('num and plural', () => {
  it('groups thousands as en-GB does', () => expect(num(1284)).toBe('1,284'))
  it('says one in the singular, the rest in the plural', () => {
    expect(plural(1, 'peer')).toBe('1 peer')
    expect(plural(0, 'peer')).toBe('0 peers')
    expect(plural(1284, 'peer')).toBe('1,284 peers')
    expect(plural(2, 'series', 'series')).toBe('2 series')
  })
})

describe('episodeCode', () => {
  it('pads to two digits and leaves longer numbers alone', () => {
    expect(episodeCode(1, 2)).toBe('S01E02')
    expect(episodeCode(10, 112)).toBe('S10E112')
    expect(episodeCode(0, 1)).toBe('S00E01')
  })
})

describe('stateLabel', () => {
  it('words the states', () => {
    expect(stateLabel('ignored')).toBe('Not wanted')
    expect(stateLabel('wanted')).toBe('Wanted')
    expect(stateLabel('downloading')).toBe('Downloading')
    expect(stateLabel('imported')).toBe('In library')
  })
  it('passes an unknown state through', () => expect(stateLabel('odd')).toBe('odd'))
})

describe('airDate', () => {
  it('writes a date as en-GB does', () => expect(airDate('2025-01-31')).toBe('31 Jan 2025'))
  it('is empty for no date or a bad one', () => {
    expect(airDate('')).toBe('')
    expect(airDate('soon')).toBe('')
  })
})

describe('timeLeft', () => {
  it('is empty without a rate or when done', () => {
    expect(timeLeft(0, 100, 0)).toBe('')
    expect(timeLeft(100, 100, 5)).toBe('')
    expect(timeLeft(200, 100, 5)).toBe('')
  })
  it('counts minutes, rounding up', () => {
    expect(timeLeft(0, 60, 1)).toBe('1 min left')
    expect(timeLeft(0, 61, 1)).toBe('2 min left')
    expect(timeLeft(0, 59 * 60, 1)).toBe('59 min left')
  })
  it('counts hours and minutes', () => {
    expect(timeLeft(0, 60 * 60, 1)).toBe('1 h left')
    expect(timeLeft(0, 90 * 60, 1)).toBe('1 h 30 min left')
  })
  it('gives days past two, and a month is just "over a month"', () => {
    expect(timeLeft(0, 47 * 3600, 1)).toBe('47 h left')
    expect(timeLeft(0, 72 * 3600, 1)).toBe('3 days left')
    expect(timeLeft(0, 31 * 24 * 3600, 1)).toBe('over a month left')
  })
})
