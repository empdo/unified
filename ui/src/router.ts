import { useSyncExternalStore } from 'react'

// Hash-based routing (#/media/3?season=1). The page itself always stays at
// the app's root URL, so relative API paths and any path prefix keep working.

export interface Route {
  /** Path segments, e.g. ["media", "3"]; [] for the library. */
  parts: string[]
  params: URLSearchParams
}

const listeners = new Set<() => void>()
let shownHash = window.location.hash

function onHashChange() {
  shownHash = window.location.hash
  listeners.forEach((l) => l())
}

function subscribe(onChange: () => void) {
  if (listeners.size === 0) window.addEventListener('hashchange', onHashChange)
  listeners.add(onChange)
  return () => {
    listeners.delete(onChange)
    if (listeners.size === 0) window.removeEventListener('hashchange', onHashChange)
  }
}

export function useRoute(): Route {
  const hash = useSyncExternalStore(subscribe, () => shownHash)
  const [path, query = ''] = hash.replace(/^#\/?/, '').split('?')
  return { parts: path.split('/').filter(Boolean), params: new URLSearchParams(query) }
}

/** href for a route, for use in links: href("/media/3"). */
export const href = (to: string) => '#' + to

export function navigate(to: string) {
  window.location.hash = to
}
