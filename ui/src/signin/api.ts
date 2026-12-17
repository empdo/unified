// The sign-in page talks to the sign-in part of unified's Seerr API
// (seerr.go and members.go), which needs no sign-in, and asks the app's API
// only whether someone is signed in already.

import type { Person, SeerrUser, SignInOptions } from '../api.gen'

export type { Person, SignInOptions }

/** The user the Seerr API answers a sign-in with; the page uses only these. */
export type Me = Pick<SeerrUser, 'id' | 'displayName' | 'permissions'>

/** The request failed: message is what unified said, in its own words. */
export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message)
  }
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response
  try {
    res = await fetch('../api/v1/' + path, {
      method,
      headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new ApiError("Can't reach unified. Check your connection and try again.", 0)
  }
  if (!res.ok) {
    let message = ''
    try {
      message = ((await res.json()) as { message?: string }).message ?? ''
    } catch {
      // not JSON
    }
    throw new ApiError(message || `Something went wrong (${res.status}). Try again in a moment.`, res.status)
  }
  if (res.status === 204) return undefined as T
  return res.json() as Promise<T>
}

export const api = {
  /** Whether this browser may use the app already, signed in one way or another. */
  inApp: () =>
    fetch('../api/me', { headers: { Accept: 'application/json' } }).then(
      (r) => r.ok,
      () => false,
    ),
  signInOptions: () => call<SignInOptions>('GET', 'unified/signin'),
  people: () => call<Person[]>('GET', 'unified/users').catch(() => [] as Person[]),
  personImage: (id: string) => `../api/v1/unified/users/${encodeURIComponent(id)}/image`,
  signIn: (username: string, password: string) => call<Me>('POST', 'auth/jellyfin', { username, password }),
  quickConnect: () => call<{ code: string; secret: string }>('POST', 'auth/jellyfin/quickconnect/initiate'),
  quickConnectDone: (secret: string) => call<Me>('POST', 'auth/jellyfin/quickconnect/authenticate', { secret }),
}
