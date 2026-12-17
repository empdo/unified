import { describe, expect, it } from 'vitest'
import { LineSplitter, readNdjson } from './ndjson'

describe('LineSplitter', () => {
  it('gives whole lines as they come', () => {
    const s = new LineSplitter()
    expect(s.push('{"a":1}\n{"a":2}\n')).toEqual(['{"a":1}', '{"a":2}'])
  })
  it('holds a partial line until its end arrives', () => {
    const s = new LineSplitter()
    expect(s.push('{"a":')).toEqual([])
    expect(s.push('1}\n{"a"')).toEqual(['{"a":1}'])
    expect(s.push(':2}\n')).toEqual(['{"a":2}'])
  })
  it('splits between a \\r and its \\n', () => {
    const s = new LineSplitter()
    expect(s.push('x\r')).toEqual([])
    expect(s.push('\ny\r\n')).toEqual(['x', 'y'])
  })
  it('drops empty lines', () => expect(new LineSplitter().push('\n\nx\n \n')).toEqual(['x']))
  it('gives the last line when it has no newline', () => {
    const s = new LineSplitter()
    expect(s.push('a\nb')).toEqual(['a'])
    expect(s.end()).toEqual(['b'])
    expect(s.end()).toEqual([])
  })
})

function bodyOf(pieces: (string | Uint8Array)[]): ReadableStream<Uint8Array> {
  const enc = new TextEncoder()
  return new ReadableStream({
    start(c) {
      for (const p of pieces) c.enqueue(typeof p === 'string' ? enc.encode(p) : p)
      c.close()
    },
  })
}

describe('readNdjson', () => {
  it('parses a line when it is whole, however the chunks fall', async () => {
    const got: unknown[] = []
    await readNdjson(bodyOf(['{"event":"sta', 'rt"}\n{"event"', ':"indexer"}\n{"event":"end"}']), (v) => got.push(v))
    expect(got).toEqual([{ event: 'start' }, { event: 'indexer' }, { event: 'end' }])
  })
  it('calls back before the stream is over', async () => {
    let close!: () => void
    const enc = new TextEncoder()
    let send!: (s: string) => void
    const body = new ReadableStream<Uint8Array>({
      start(c) {
        send = (s) => c.enqueue(enc.encode(s))
        close = () => c.close()
      },
    })
    const got: unknown[] = []
    const reading = readNdjson(body, (v) => got.push(v))
    send('{"n":1}\n')
    await new Promise((r) => setTimeout(r, 10))
    expect(got).toEqual([{ n: 1 }])
    send('{"n":2}\n')
    close()
    await reading
    expect(got).toEqual([{ n: 1 }, { n: 2 }])
  })
  it('puts back a character that a chunk cut in two', async () => {
    const bytes = new TextEncoder().encode('{"name":"Börjes tråd 日本"}\n')
    // Cut inside the two bytes of ö, and inside a three-byte character.
    const cuts = [bytes.indexOf(0xc3) + 1, bytes.length - 6]
    const pieces = [bytes.slice(0, cuts[0]), bytes.slice(cuts[0], cuts[1]), bytes.slice(cuts[1])]
    const got: unknown[] = []
    await readNdjson(bodyOf(pieces), (v) => got.push(v))
    expect(got).toEqual([{ name: 'Börjes tråd 日本' }])
  })
  it('fails on a line that is not JSON', async () => {
    await expect(readNdjson(bodyOf(['{"a":1}\nnot json\n']), () => {})).rejects.toThrow(/cut off/)
  })
  it('fails on a line cut off at the end of the stream', async () => {
    await expect(readNdjson(bodyOf(['{"a":1}\n{"a":']), () => {})).rejects.toThrow(/cut off/)
  })
})
