// The sign-in page talks to the sign-in part of unified's Seerr API
// (seerr.go and members.go), which needs no sign-in, and asks the app's API
// only whether someone is signed in already.

export interface Me {
  id: number
  displayName: string
  permissions: number
}

/** How people sign in here. */
export interface SignInOptions {
  /** Jellyfin accounts are the way in to all of unified. */
  front: boolean
  /** Single sign-on, as the Jellyfin account of the same user name. */
  oidc: boolean
  /** unified's own password, for whoever runs it. */
  password: boolean
  /** Single sign-on for whoever runs it, while it signs in only them. */
  ownerSSO: boolean
  /** The single sign-on provider's name, such as Pocket ID; empty when it has none. */
  oidcName?: string
}

/** Someone Jellyfin shows on its login screen. */
export interface Person {
  id: string
  name: string
  hasImage: boolean
}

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
