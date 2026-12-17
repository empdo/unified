import { createServer, type IncomingMessage, type Server, type ServerResponse } from 'node:http'
import type { AddressInfo } from 'node:net'

/**
 * A Jellyfin server with just what unified asks of it (internal/jellyfin):
 * who the login screen lists, signing in by name and password, looking
 * people up again with an API key or their session's token, and signing out.
 * Anything else, such as telling Jellyfin about new files, is accepted and
 * ignored.
 */

export const API_KEY = 'e2e-jellyfin-key'

export interface Account {
  id: string
  name: string
  password: string
  admin: boolean
}

export const accounts: Account[] = [
  { id: 'a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1', name: 'alice', password: 'alice-pw', admin: true },
  { id: 'b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2', name: 'bob', password: 'bob-pw', admin: false },
]

const dto = (a: Account) => ({ Id: a.id, Name: a.name, Policy: { IsAdministrator: a.admin, IsDisabled: false } })

/** The token in a request's Authorization header (a session's, or the API key). */
const tokenOf = (req: IncomingMessage) => /Token="([^"]*)"/.exec(req.headers.authorization ?? '')?.[1] ?? ''

async function jsonBody(req: IncomingMessage): Promise<Record<string, string>> {
  const chunks: Buffer[] = []
  for await (const c of req) chunks.push(c as Buffer)
  try {
    return JSON.parse(Buffer.concat(chunks).toString() || '{}')
  } catch {
    return {}
  }
}

export interface FakeJellyfin {
  url: string
  /** Requests it did not know, for finding what a new unified version asks for. */
  unknown: string[]
  close(): Promise<void>
}

export async function startFakeJellyfin(): Promise<FakeJellyfin> {
  const sessions = new Map<string, Account>() // token -> who
  const unknown: string[] = []
  let signIns = 0

  const send = (res: ServerResponse, status: number, body?: unknown) => {
    res.writeHead(status, { 'Content-Type': 'application/json' })
    res.end(body === undefined ? undefined : JSON.stringify(body))
  }

  const server: Server = createServer(async (req, res) => {
    const path = new URL(req.url ?? '/', 'http://x').pathname
    const token = tokenOf(req)
    const keyed = token === API_KEY
    const route = `${req.method} ${path}`

    if (route === 'GET /Users/Public') return send(res, 200, accounts.map((a) => ({ Id: a.id, Name: a.name })))
    if (route === 'POST /Users/AuthenticateByName') {
      const body = await jsonBody(req)
      const who = accounts.find((a) => a.name === body.Username && a.password === body.Pw)
      if (!who) return send(res, 401)
      const t = `session-${who.name}-${++signIns}`
      sessions.set(t, who)
      return send(res, 200, { User: dto(who), AccessToken: t })
    }
    if (route === 'POST /Sessions/Logout') {
      sessions.delete(token)
      return send(res, 204)
    }
    if (route === 'GET /Users/Me') {
      const who = sessions.get(token)
      return who ? send(res, 200, dto(who)) : send(res, 401)
    }
    if (route === 'GET /System/Info') return keyed ? send(res, 200, { ServerName: 'Fake Jellyfin', Version: '10.10.0' }) : send(res, 401)
    if (route === 'GET /Users') return keyed ? send(res, 200, accounts.map(dto)) : send(res, 401)
    const one = /^\/Users\/([0-9a-f]+)$/.exec(path)
    if (req.method === 'GET' && one) {
      if (!keyed) return send(res, 401)
      const who = accounts.find((a) => a.id === one[1])
      return who ? send(res, 200, dto(who)) : send(res, 404)
    }
    if (route === 'GET /Library/VirtualFolders') return send(res, 200, [])
    if (path.startsWith('/Library/')) return send(res, 204)

    unknown.push(route)
    send(res, 404)
  })

  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  const { port } = server.address() as AddressInfo
  return {
    url: `http://127.0.0.1:${port}`,
    unknown,
    close: () => new Promise<void>((resolve) => (server.closeAllConnections(), server.close(() => resolve()))),
  }
}
