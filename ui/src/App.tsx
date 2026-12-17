import { useEffect, useLayoutEffect, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode, type RefObject } from 'react'
import {
  Activity as ActivityIcon,
  ArrowDown,
  ArrowUp,
  CalendarDays,
  Compass,
  Library as LibraryIcon,
  LogOut,
  Search,
  Search as SearchIcon,
  Settings as SettingsIcon,
  X,
} from 'lucide-react'
import { api, type Me } from './api'
import { Poster, Spinner } from './components'
import { ConfirmProvider } from './confirm'
import { useData, usePageTitle } from './hooks'
import { href, navigate, useRoute } from './router'
import { StatusContext, useStatus } from './status'
import { MeContext, useMe } from './me'
import Library from './pages/Library'
import MediaPage from './pages/Media'
import Add from './pages/Add'
import ReleasesPage from './pages/Releases'
import ActivityPage from './pages/Activity'
import SettingsPage from './pages/Settings'
import ScanPage from './pages/Scan'
import DiscoverPage from './pages/Discover'
import CalendarPage from './pages/Calendar'
import SubtitlesPage from './pages/Subtitles'
import { num, rate } from './format'
import { CountUp, EASE_OUT, reducedMotion } from './motion'

const TABS = [
  { to: '/', label: 'Library', icon: LibraryIcon },
  { to: '/discover', label: 'Discover', icon: Compass },
  { to: '/calendar', label: 'Calendar', icon: CalendarDays },
  { to: '/activity', label: 'Activity', icon: ActivityIcon },
  { to: '/settings', label: 'Settings', icon: SettingsIcon },
] as const

// Which tab each part of the app belongs to.
const TAB_OF: Record<string, string> = {
  '': '/',
  media: '/',
  add: '/',
  releases: '/',
  scan: '/',
  subtitles: '/',
  discover: '/discover',
  calendar: '/calendar',
  activity: '/activity',
  settings: '/settings',
}

// Pages for admins alone: members are told so rather than shown a page that can't load.
const ADMINS_ONLY = new Set(['releases', 'settings', 'scan'])

// Addresses from before the tabs were merged, kept working.
const MOVED: Record<string, string> = {
  downloads: '/activity',
  history: '/activity/history',
  storage: '/settings/storage',
}

/**
 * Who is signed in comes first: what the app shows, and which of the API it
 * asks, depends on whether they are an admin or a member.
 */
export default function App() {
  const me = useData(api.me, [], 60000)
  if (!me.data) {
    return (
      <main>
        {me.error ? (
          <div className="offline" role="alert">
            Can't reach unified: {me.error}{' '}
            <button type="button" className="link" onClick={me.reload}>
              Try again
            </button>
          </div>
        ) : (
          <Spinner label="Loading…" />
        )}
      </main>
    )
  }
  return (
    <MeContext.Provider value={{ me: me.data, reload: me.reload }}>
      <Shell me={me.data} />
    </MeContext.Provider>
  )
}

function Shell({ me }: { me: Me }) {
  const route = useRoute()
  const status = useData(api.status, [], 3000)
  const [section] = route.parts
  const [searching, setSearching] = useState(false)

  const moved = section ? MOVED[section] : undefined
  useEffect(() => {
    if (!moved) return
    const q = route.params.toString()
    window.location.replace('#' + moved + (q ? '?' + q : ''))
  }, [moved])

  // A new page closes the phone's search.
  useEffect(() => setSearching(false), [route.parts.join('/')])

  let page
  switch (!me.admin && section && ADMINS_ONLY.has(section) ? 'admins-only' : section) {
    case 'admins-only':
      page = <AdminsOnly />
      break
    case undefined:
      page = <Library params={route.params} />
      break
    case 'media':
      page = <MediaPage id={Number(route.parts[1])} />
      break
    case 'add':
      page = <Add kind={route.params.get('kind') === 'show' ? 'show' : 'movie'} query={route.params.get('q') ?? ''} />
      break
    case 'releases':
      page = <ReleasesPage key={route.params.toString()} params={route.params} />
      break
    case 'activity':
      page = <ActivityPage view={route.parts[1]} params={route.params} />
      break
    case 'settings':
      page = <SettingsPage tab={route.parts[1]} />
      break
    case 'calendar':
      page = <CalendarPage from={route.params.get('from') ?? undefined} />
      break
    case 'scan':
      page = <ScanPage />
      break
    case 'subtitles':
      page = <SubtitlesPage id={Number(route.parts[1])} />
      break
    case 'discover':
      page = <DiscoverPage view={route.parts[1] === 'lists' ? 'lists' : 'browse'} params={route.params} />
      break
    default:
      page = moved ? null : <NotFound />
  }

  const active = status.data?.status.active.length ?? 0
  const lowSpace = status.data?.status.disk.low ?? false
  const current = TAB_OF[section ?? '']
  const visibleTabs = me.admin ? TABS : TABS.filter((t) => t.to !== '/settings')
  const main = useRef<HTMLElement>(null)
  const tabs = useRef<HTMLElement>(null)
  useTabMarker(tabs, current)
  usePageFade(main, route.parts.join('/'))
  return (
    <ConfirmProvider>
      <StatusContext.Provider value={status.data}>
        <header className={`masthead${searching ? ' searching' : ''}`}>
          <div className="masthead-top">
            <a className="brand" href={href('/')}>
              unified
            </a>
            <Dateline downloading={active} />
            <SearchBox
              key={route.params.get('q') ?? ''}
              query={section === 'add' ? (route.params.get('q') ?? '') : ''}
              open={searching}
              onOpen={() => setSearching(true)}
              onClose={() => setSearching(false)}
            />
            <div className="masthead-status">
              {me.admin && <VpnStatus />}
              <Account />
              <button
                type="button"
                className="search-toggle"
                aria-label={searching ? 'Close search' : 'Search'}
                aria-expanded={searching}
                onClick={() => setSearching((s) => !s)}
              >
                {searching ? <X size={22} aria-hidden="true" /> : <Search size={22} aria-hidden="true" />}
              </button>
            </div>
          </div>
          <nav className="tabs" aria-label="Sections" ref={tabs}>
            <span className="tab-marker" aria-hidden="true" />
            {visibleTabs.map(({ to, label, icon: Icon }) => (
              <a key={to} className="tab" href={href(to)} aria-current={current === to ? 'page' : undefined}>
                <Icon size={22} strokeWidth={1.75} aria-hidden="true" />
                {label}
                {to === '/activity' && active > 0 && (
                  <span key={active} className="tab-count" aria-label={`, ${active} downloading`}>
                    {active}
                  </span>
                )}
                {to === '/settings' && lowSpace && <span className="tab-alert" aria-label=", low on disk space" />}
              </a>
            ))}
            <div className="machine">
              <TransferRates />
              {me.admin && <VpnStatus />}
              <Account />
            </div>
          </nav>
        </header>
        {status.error && (
          <div className="offline" role="alert">
            Can't reach unified: {status.error}
          </div>
        )}
        <main ref={main}>{page}</main>
      </StatusContext.Provider>
    </ConfirmProvider>
  )
}

/**
 * The red mark under the current tab (over it, on the phone's tab bar), one
 * element that slides to the tab that becomes current instead of a mark on
 * each tab. It is placed without moving when the page first shows and when
 * the tabs change size (fonts loading, the window resized).
 */
function useTabMarker(nav: RefObject<HTMLElement | null>, current: string | undefined) {
  const placed = useRef(false)
  useLayoutEffect(() => {
    const el = nav.current
    const marker = el?.querySelector<HTMLElement>('.tab-marker')
    if (!el || !marker) return
    const place = (slide: boolean) => {
      const tab = el.querySelector<HTMLElement>('.tab[aria-current="page"]')
      if (!tab) {
        marker.style.opacity = '0'
        return
      }
      const phone = matchMedia('(max-width: 720px)').matches
      // Desktop tabs differ in width: the 100px mark is scaled to the tab. The
      // phone's tabs are all one width, so its rounded mark keeps its shape.
      const x = tab.offsetLeft + (phone ? tab.offsetWidth * 0.22 : 0)
      const w = phone ? tab.offsetWidth * 0.56 : tab.offsetWidth
      if (!slide) marker.style.transition = 'none'
      marker.style.width = phone ? `${w}px` : '100px'
      marker.style.transform = phone ? `translateX(${x}px)` : `translateX(${x}px) scaleX(${w / 100})`
      marker.style.opacity = '1'
      if (!slide) {
        void marker.offsetWidth
        marker.style.transition = ''
      }
    }
    place(placed.current)
    placed.current = true
    el.classList.add('has-marker')
    // The observer reports each tab once on observing; that first report must not stop the slide.
    let first = true
    const ro = new ResizeObserver(() => {
      if (!first) place(false)
      first = false
    })
    el.querySelectorAll('.tab').forEach((t) => ro.observe(t))
    return () => ro.disconnect()
  }, [current])
}

/**
 * A new page's content fades up into place (200ms) while the tab mark slides;
 * its head (title row) holds still. Nothing is frozen or snapshotted, so what
 * loads or moves inside the page shows at once.
 */
function usePageFade(main: RefObject<HTMLElement | null>, path: string) {
  const first = useRef(true)
  useLayoutEffect(() => {
    if (first.current) {
      first.current = false
      return
    }
    const el = main.current
    if (!el || reducedMotion()) return
    // The page's frame stays put (its title row, and Settings' list of
    // sections); everything else fades up.
    const STILL = '.page-head, .settings-nav-wrap'
    const parts: Element[] = []
    const collect = (box: Element) => {
      for (const child of Array.from(box.children)) {
        if (child.matches(STILL)) continue
        if (child.querySelector(`:scope > :is(${STILL})`)) collect(child)
        else parts.push(child)
      }
    }
    collect(el)
    for (const part of parts) {
      part.animate([{ opacity: 0, transform: 'translateY(6px)' }, { opacity: 1, transform: 'none' }], {
        duration: 200,
        easing: EASE_OUT,
      })
    }
  }, [path])
}

/** A page only admins may open, opened by a member. */
function AdminsOnly() {
  usePageTitle('For admins')
  return (
    <div className="empty">
      <h2>This page is for whoever runs unified</h2>
      <p>Only Jellyfin's admins can open it. Everything you can ask for is in the library, search and Discover.</p>
      <div className="actions">
        <a className="button" href={href('/')}>
          Go to the library
        </a>
      </div>
    </div>
  )
}

/**
 * Who is signed in, and a way out. The password signs in no one by name, so
 * it shows as the owner; without any sign-in there is no one to show.
 */
function Account() {
  const me = useMe()
  const [busy, setBusy] = useState(false)
  if (!me.via) return null
  const name = me.name || 'Owner'
  const signOut = async () => {
    setBusy(true)
    await api.signOut().catch(() => undefined)
    // Jellyfin accounts sign in at signin/; the password and OIDC at the start.
    window.location.href = me.via === 'jellyfin' ? 'signin/' : './'
  }
  return (
    <span className="account">
      <span className="account-name" title={`Signed in as ${name}`}>
        {name}
      </span>
      <button type="button" className="button quiet small" onClick={signOut} disabled={busy} aria-label={`Sign out ${name}`}>
        <LogOut size={16} aria-hidden="true" />
        <span className="account-out">Sign out</span>
      </button>
    </span>
  )
}

function NotFound() {
  usePageTitle('Not found')
  return (
    <div className="empty">
      <h2>There's no page here</h2>
      <p>The link may be from an older version of unified.</p>
      <div className="actions">
        <a className="button" href={href('/')}>
          Go to the library
        </a>
      </div>
    </div>
  )
}

/**
 * Searches the library as you type; the dropdown links to matching movies and
 * shows, and offers to look up the title on TMDB to add something new.
 */
function SearchBox(props: { query: string; open: boolean; onOpen: () => void; onClose: () => void }) {
  const admin = useMe().admin
  const [query, setQuery] = useState(props.query)
  const input = useRef<HTMLInputElement>(null)
  const onOpen = useRef(props.onOpen)
  onOpen.current = props.onOpen
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(0)
  const library = useData(api.library, [])
  const box = useRef<HTMLFormElement>(null)

  // "/" anywhere but in a field jumps to search.
  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key !== '/' || e.metaKey || e.ctrlKey || e.altKey) return
      const t = e.target as HTMLElement
      if (t.closest('input, textarea, select, [contenteditable="true"]')) return
      e.preventDefault()
      onOpen.current()
      requestAnimationFrame(() => input.current?.focus())
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [])

  // The phone's search opens with the field ready to type in.
  useEffect(() => {
    if (props.open) input.current?.focus()
  }, [props.open])

  useEffect(() => {
    if (!open) return
    const close = (e: MouseEvent) => {
      if (!box.current?.contains(e.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', close)
    return () => document.removeEventListener('mousedown', close)
  }, [open])

  const q = query.trim()
  const needle = q.toLowerCase()
  const matches = (library.data ?? [])
    .filter((m) => !needle || m.title.toLowerCase().includes(needle))
    .sort((a, b) => rank(a.title, needle) - rank(b.title, needle) || a.title.localeCompare(b.title))
    .slice(0, 12)

  type Option = { key: string; go: () => void }
  const options: Option[] = [
    ...matches.map((m) => ({ key: `m${m.id}`, go: () => navigate(`/media/${m.id}`) })),
    ...(q
      ? (['movie', 'show'] as const).map((k) => ({
          key: k,
          go: () => navigate(`/add?kind=${k}&q=${encodeURIComponent(q)}`),
        }))
      : []),
  ]
  const choose = (o: Option | undefined) => {
    if (!o) return
    setOpen(false)
    o.go()
  }

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (open || q) choose(open ? options[active] : options[0])
  }
  const onKey = (e: KeyboardEvent) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      setOpen(true)
      if (options.length) setActive((a) => (a + (e.key === 'ArrowDown' ? 1 : options.length - 1)) % options.length)
    } else if (e.key === 'Escape') {
      if (open) setOpen(false)
      else {
        input.current?.blur()
        props.onClose()
      }
    }
  }

  const option = (i: number, children: ReactNode, className?: string) => (
    <li
      key={options[i].key}
      id={`search-${options[i].key}`}
      role="option"
      aria-selected={i === active}
      className={className}
      onMouseEnter={() => setActive(i)}
      onMouseDown={(e) => e.preventDefault()}
      onClick={() => choose(options[i])}
    >
      {children}
    </li>
  )

  return (
    <form className="search" onSubmit={submit} role="search" ref={box}>
      <SearchIcon className="search-icon" size={18} aria-hidden="true" />
      <input
        ref={input}
        type="search"
        value={query}
        onChange={(e) => {
          setQuery(e.target.value)
          setActive(0)
          setOpen(true)
        }}
        onFocus={() => {
          library.reload()
          setOpen(true)
        }}
        onKeyDown={onKey}
        placeholder={admin ? 'Search your library or add a title…' : 'Search the library or ask for a title…'}
        aria-label={admin ? 'Search your library' : 'Search the library'}
        role="combobox"
        aria-expanded={open}
        aria-controls="search-menu"
        aria-activedescendant={open && options[active] ? `search-${options[active].key}` : undefined}
        autoComplete="off"
      />
      <kbd aria-hidden="true">/</kbd>
      {open && (library.data || q) && (
        <ul className="search-menu" id="search-menu" role="listbox">
          {matches.map((m, i) =>
            option(
              i,
              <>
                <Poster src={m.poster} title={m.title} size="xs" />
                <span className="search-title">
                  {m.title} {m.year > 0 && <span className="muted">({m.year})</span>}
                </span>
                <span className="search-kind">{m.kind === 'movie' ? 'Movie' : 'Show'}</span>
              </>,
            ),
          )}
          {matches.length === 0 && (
            <li className="search-empty">
              {library.data?.length === 0 ? (admin ? 'Your library is empty.' : 'The library is empty.') : admin ? 'Nothing in your library matches.' : 'Nothing in the library matches.'}
            </li>
          )}
          {q && (
            <>
              <li className="search-sep" aria-hidden="true" />
              {option(matches.length, <>Find movies matching “{q}”{admin ? ' to add' : ' to ask for'}</>, 'search-add')}
              {option(matches.length + 1, <>Find shows matching “{q}”{admin ? ' to add' : ' to ask for'}</>, 'search-add')}
            </>
          )}
        </ul>
      )}
    </form>
  )
}

/** Orders matches: titles starting with the query first, then word starts, then the rest. */
function rank(title: string, needle: string) {
  const t = title.toLowerCase()
  if (!needle || t.startsWith(needle)) return 0
  if (t.includes(' ' + needle)) return 1
  return 2
}

const today = () => new Date().toLocaleDateString('en-GB', { weekday: 'long', day: 'numeric', month: 'long' })

/** Today's date and today's news: what arrived, and what is on its way. */
function Dateline({ downloading }: { downloading: number }) {
  const status = useStatus()
  const admin = useMe().admin
  const arrived = status?.arrivedToday ?? 0
  const vpnDown = admin && !!status?.status.vpnError
  const dbDown = admin && !!status?.status.dbError
  const news = arrived > 0 || downloading > 0 || vpnDown || dbDown
  return (
    <span className={`dateline${news ? ' has-news' : ''}`}>
      {today()}
      {arrived > 0 && (
        <>
          {' · '}
          <a href={href('/activity/history?show=downloads')}>
            <CountUp value={arrived} format={num} /> arrived today
          </a>
        </>
      )}
      {downloading > 0 && (
        <>
          {' · '}
          <a href={href('/activity')}>
            <CountUp value={downloading} format={num} /> downloading
          </a>
        </>
      )}
      {vpnDown && (
        <>
          {' · '}
          <a className="alarm" href={href('/activity')}>
            VPN down, torrents stopped
          </a>
        </>
      )}
      {dbDown && (
        <>
          {' · '}
          <a className="alarm" href={href('/activity')}>
            Database not saving
          </a>
        </>
      )}
      {arrived === 0 && downloading === 0 && !vpnDown && !dbDown && ' · TV & film'}
    </span>
  )
}

/** Download and upload speeds while anything moves; nothing when idle. */
function TransferRates() {
  const t = useStatus()?.status.transfer
  if (!t) return null
  const down = t.downRate >= 1024
  const up = t.upRate >= 1024
  if (!down && !up) return null
  return (
    <a className="rates" href={href('/activity')} title="Downloading and uploading now">
      {down && (
        <span className="moving-down">
          <ArrowDown size={14} aria-hidden="true" />
          <span className="visually-hidden">Downloading at</span>
          {rate(t.downRate)}
        </span>
      )}
      {up && (
        <span className="moving-up">
          <ArrowUp size={14} aria-hidden="true" />
          <span className="visually-hidden">Uploading at</span>
          {rate(t.upRate)}
        </span>
      )}
    </a>
  )
}

function VpnStatus() {
  const s = useStatus()?.status
  // Until the status is in, an empty dot keeps the place, so the search button beside it stays put.
  if (!s) {
    return (
      <span className="vpn vpn-pending" aria-hidden="true">
        <span className="dot" />
        <span className="vpn-label">VPN connected</span>
      </span>
    )
  }
  const [state, label, text] = s.vpnError
    ? ['down', 'VPN down', `VPN down: ${s.vpnError}`]
    : s.vpn
      ? ['up', 'VPN connected', `Torrent traffic uses ${s.vpn}`]
      : ['off', 'No VPN', 'Torrent traffic is not bound to a VPN']
  return (
    <a className={`vpn vpn-${state}`} href={href('/activity')} title={text} aria-label={text}>
      <span className="dot" aria-hidden="true" />
      <span className="vpn-label">{label}</span>
    </a>
  )
}
