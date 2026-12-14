import { createContext, useContext } from 'react'
import type { Me } from './api'

/**
 * Who is signed in (GET /api/me), loaded once in App before any page shows,
 * so a page never asks a member's browser for what only admins may see.
 * reload() asks again, as after asking for or removing something, which
 * changes the space it takes.
 */
export const MeContext = createContext<{ me: Me; reload: () => void } | undefined>(undefined)

// Without App around it (a page rendered alone), nobody's rights are assumed.
const nobody: Me = { id: -1, name: '', admin: false, via: '', space: null }

export const useMe = (): Me => useContext(MeContext)?.me ?? nobody

/** Whether the viewer is one of Jellyfin's people who isn't its admin: a member, held to members' rights. */
export const useMember = () => !useMe().admin

/** Asks again who is signed in, for their space after a change. */
export const useMeReload = () => useContext(MeContext)?.reload ?? (() => {})

/** Whether someone is out of the space they may take. */
export const outOfSpace = (me: Me) => !!me.space && me.space.limit > 0 && me.space.used >= me.space.limit

/**
 * Who asked for a title, as admins see it: "you", "the owner", or names,
 * as a sentence's list: "bob, alice and you".
 */
export function askedByText(list: { id: number; name: string }[], me: Me): string {
  const names = list.map((r) => (r.id === me.id ? 'you' : r.id === 0 ? 'the owner' : r.name || 'someone'))
  // "you" last reads best.
  names.sort((a, b) => Number(a === 'you') - Number(b === 'you'))
  if (names.length <= 1) return names.join('')
  return `${names.slice(0, -1).join(', ')} and ${names.at(-1)}`
}
