// Reading a response of newline-delimited JSON (one JSON value a line) as it
// arrives, such as GET api/releases.

/**
 * Splits text that arrives in pieces into lines. A piece may end anywhere,
 * also in the middle of a line, which waits for its end; end() gives what is
 * left when the stream is over. Empty lines are dropped, and a line ending
 * in \r\n is the same as one ending in \n.
 */
export class LineSplitter {
  private rest = ''

  push(text: string): string[] {
    this.rest += text
    const lines = this.rest.split('\n')
    this.rest = lines.pop() ?? ''
    return lines.map((l) => l.replace(/\r$/, '')).filter((l) => l.trim() !== '')
  }

  end(): string[] {
    const last = this.rest.trim()
    this.rest = ''
    return last === '' ? [] : [last]
  }
}

/**
 * Reads the body to its end, calling onValue with each line parsed as JSON as
 * soon as the line is whole. A line that is not JSON ends the reading with
 * an error. The multi-byte characters of UTF-8 may be split between pieces.
 */
export async function readNdjson<T>(body: ReadableStream<Uint8Array>, onValue: (value: T) => void): Promise<void> {
  const reader = body.getReader()
  const decoder = new TextDecoder()
  const lines = new LineSplitter()
  const handle = (found: string[]) => {
    for (const line of found) {
      let value: T
      try {
        value = JSON.parse(line) as T
      } catch {
        throw new Error('The answer was cut off or was not what was expected.')
      }
      onValue(value)
    }
  }
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      handle(lines.push(decoder.decode(value, { stream: true })))
    }
    handle(lines.push(decoder.decode()))
    handle(lines.end())
  } finally {
    reader.releaseLock()
  }
}
