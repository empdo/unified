import { useSyncExternalStore } from 'react'
import { flushSync } from 'react-dom'
import { reducedMotion } from './motion'

// Hash-based routing (#/media/3?season=1). The page itself always stays at
// the app's root URL, so relative API paths and any path prefix keep working.

export interface Route {
  /** Path segments, e.g. ["media", "3"]; [] for the library. */
  parts: string[]
  params: URLSearchParams
}

const listeners = new Set<() => void>()
const pathOf = (hash: string) => hash.replace(/^#\/?/, '').split('?')[0]
let shownPath = pathOf(window.location.hash)
// The address the page shows, which moves on only when the page does: a
// render in between (a status poll) keeps the old page for the transition.
let shownHash = window.location.hash
// View transitions under way.
let turning = 0

/**
 * A new page (another path, not only other filters) comes in through a view
 * transition where the browser has them: the old page fades as the new one
 * shows, and the tab marker slides across (see styles/shell.css). Filters
 * change in place.
 */
function onHashChange() {
  const path = pathOf(window.location.hash)
  const newPage = path !== shownPath
  shownPath = path
  const update = () => {
    shownHash = window.location.hash
    listeners.forEach((l) => l())
  }
  if (newPage && 'startViewTransition' in document && !document.hidden && !reducedMotion()) {
    // The page and the phone's tab bar are named for the transition only
    // (html.page-turn in shell.css): a name makes a stacking context, which
    // would otherwise keep the page's menus under the tab bar.
    const root = document.documentElement
    turning++
    root.classList.add('page-turn')
    document.startViewTransition(() => flushSync(update)).finished.finally(() => {
      if (--turning === 0) root.classList.remove('page-turn')
    })
  } else {
    update()
  }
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
