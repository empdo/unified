import { useEffect, useState, type FormEvent } from 'react'
import { ArrowLeft, UserRound } from 'lucide-react'
import { Busy, Spinner } from '../components'
import { useAction, useData } from '../hooks'
import { useEntrance } from '../motion'
import { api, ApiError, type Person, type SignInOptions } from './api'

/** Signed in, everyone goes on to the app, which shows each what they may use. */
const toApp = () => window.location.replace('../')

/**
 * The way in for people who watch through Jellyfin: they sign in with their
 * Jellyfin account, and go on to unified. Someone already signed in goes
 * straight on.
 */
export default function SignInApp() {
  // undefined while asking; null when signing in with Jellyfin is off here.
  const [options, setOptions] = useState<SignInOptions | null>()

  useEffect(() => {
    let stopped = false
    api.inApp().then((yes) => {
      if (stopped) return
      if (yes) return toApp()
      api.signInOptions().then(
        (o) => !stopped && setOptions(o),
        () => !stopped && setOptions(null),
      )
    })
    return () => {
      stopped = true
    }
  }, [])

  return (
    <>
      <header className="masthead signin-masthead">
        <div className="masthead-top">
          <a className="brand" href="../">
            unified
          </a>
          <span className="dateline">Sign in</span>
        </div>
      </header>
      <main className="signin-main">
        {options === undefined ? (
          <Spinner label="Loading…" />
        ) : options === null ? (
          <div className="empty">
            <h2>Signing in with Jellyfin isn't set up here</h2>
            <p>Ask whoever runs this server to connect it to Jellyfin. Then you can sign in with your Jellyfin account.</p>
            <div className="actions">
              <a className="button" href="../">
                Open unified
              </a>
            </div>
          </div>
        ) : (
          <SignIn options={options} />
        )}
      </main>
    </>
  )
}

function SignIn({ options }: { options: SignInOptions }) {
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const action = useAction()
  const qc = useAction()
  const [code, setCode] = useState<{ code: string; secret: string }>()
  const [qcError, setQcError] = useState<string>()
  // Who Jellyfin shows on its login screen, to pick from as there; without
  // them (or for someone not shown), a name is typed instead.
  const people = useData(api.people, [])
  const [picked, setPicked] = useState<Person | 'other'>()
  const entering = useEntrance(!people.loading)

  const pick = (p: Person | 'other' | undefined) => {
    setPicked(p)
    setPassword('')
    setName(p && p !== 'other' ? p.name : '')
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    action.run(async () => {
      await api.signIn(name, password)
      toApp()
    })
  }
  const list = people.data ?? []
  const choosing = list.length > 0 && picked === undefined

  const startQuickConnect = () =>
    qc.run(async () => {
      setQcError(undefined)
      setCode(await api.quickConnect())
    })

  // Asks every two seconds whether the code was entered in Jellyfin, for as
  // long as Jellyfin keeps a code (ten minutes).
  useEffect(() => {
    if (!code) return
    let stopped = false
    const until = Date.now() + 10 * 60_000
    const ask = async () => {
      while (!stopped && Date.now() < until) {
        try {
          await api.quickConnectDone(code.secret)
          if (!stopped) toApp()
          return
        } catch (e) {
          if ((e as ApiError).status !== 403) {
            if (!stopped) setQcError((e as Error).message)
            return
          }
        }
        await new Promise((r) => setTimeout(r, 2000))
      }
      if (!stopped) {
        setCode(undefined)
        setQcError('The code ran out. Get a new one to try again.')
      }
    }
    ask()
    return () => {
      stopped = true
    }
  }, [code])

  const person = picked && picked !== 'other' ? picked : undefined
  if (people.loading) return <Spinner label="Loading…" />
  return (
    <div className="signin" data-enter={entering || undefined}>
      <div className="enter">
        <h1>{choosing ? "Who's watching?" : 'Sign in'}</h1>
        <p className="muted">
          {choosing
            ? 'Pick yourself, then enter your Jellyfin password.'
            : person
              ? 'Enter the password you use in Jellyfin.'
              : 'Use your Jellyfin account: the same name and password you watch with.'}
        </p>
      </div>
      {choosing ? (
        <ul className="signin-people enter-each" aria-label="People on this Jellyfin">
          {list.map((p) => (
            <li key={p.id}>
              <button type="button" className="signin-person" onClick={() => pick(p)}>
                <Avatar person={p} />
                <span className="signin-person-name">{p.name}</span>
              </button>
            </li>
          ))}
          <li>
            <button type="button" className="signin-person" onClick={() => pick('other')}>
              <span className="signin-avatar signin-avatar-empty" aria-hidden="true">
                <UserRound size={34} strokeWidth={1.75} />
              </span>
              <span className="signin-person-name muted">Someone else</span>
            </button>
          </li>
        </ul>
      ) : (
        <form className="panel enter signin-form" onSubmit={submit} key={person?.id ?? 'other'}>
          {list.length > 0 && (
            <button type="button" className="button quiet small signin-back" onClick={() => pick(undefined)}>
              <ArrowLeft size={16} aria-hidden="true" />
              {person ? 'Not you?' : 'Back'}
            </button>
          )}
          {person ? (
            <div className="signin-picked">
              <Avatar person={person} />
              <h2>{person.name}</h2>
            </div>
          ) : (
            <label className="field">
              <span className="field-label">Name</span>
              <input value={name} onChange={(e) => setName(e.target.value)} autoComplete="username" autoCapitalize="none" autoFocus required />
            </label>
          )}
          <label className="field">
            <span className="field-label">Password</span>
            <input
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              autoComplete="current-password"
              autoFocus={!!person}
            />
          </label>
          {action.error && <p className="error-text">{action.error}</p>}
          <button className="button primary" disabled={action.busy}>
            <Busy on={action.busy} label="Signing in…">
              Sign in
            </Busy>
          </button>
        </form>
      )}
      {options.oidc && (
        <div className="panel enter signin-other">
          <h2>Sign in to Jellyfin with {options.oidcName || 'single sign-on'}?</h2>
          <p className="muted">Sign in here the same way, with the account you use for it.</p>
          <a className="button" href="../auth/login">
            {options.oidcName ? `Sign in with ${options.oidcName}` : 'Use single sign-on'}
          </a>
        </div>
      )}
      <div className="panel enter signin-other">
        {code ? (
          <>
            <h2>Enter this code in Jellyfin</h2>
            <p className="signin-code" aria-label={`Code ${code.code.split('').join(' ')}`}>
              {code.code}
            </p>
            <p className="muted">
              In Jellyfin on your phone, TV or computer, open your profile, then Quick Connect, and type in the code. This page signs
              you in by itself.
            </p>
            {qcError ? <p className="error-text">{qcError}</p> : <Spinner label="Waiting for the code…" />}
            <button type="button" className="button quiet small" onClick={() => setCode(undefined)}>
              Cancel
            </button>
          </>
        ) : (
          <>
            <h2>Already signed in to Jellyfin?</h2>
            <p className="muted">Sign in with a code instead of your password, using Jellyfin's Quick Connect.</p>
            {(qcError ?? qc.error) && <p className="error-text">{qcError ?? qc.error}</p>}
            <button type="button" className="button" onClick={startQuickConnect} disabled={qc.busy}>
              <Busy on={qc.busy} label="Getting a code…">
                Use Quick Connect
              </Busy>
            </button>
          </>
        )}
      </div>
      {choosing && (
        <p className="muted small enter signin-note">
          Don't see yourself? Jellyfin only lists some people here. Choose{' '}
          <button type="button" className="link" onClick={() => pick('other')}>
            Someone else
          </button>{' '}
          and type your Jellyfin name, or use Quick Connect. To be listed, ask whoever runs Jellyfin to untick “Hide this
          user from login screens” for you.
        </p>
      )}
      {(options.password || options.ownerSSO) && (
        <p className="muted small enter signin-note">
          Run this server?{' '}
          {options.password ? (
            <a href="../auth/password">Sign in with unified's password</a>
          ) : (
            <a href="../auth/login">Sign in with {options.oidcName || 'your single sign-on provider'}</a>
          )}
          .
        </p>
      )}
    </div>
  )
}

/** Someone's Jellyfin profile picture, or their initial when they have none. */
function Avatar({ person }: { person: Person }) {
  const [failed, setFailed] = useState(false)
  if (!person.hasImage || failed) {
    const initial = person.name.match(/[\p{L}\p{N}]/u)?.[0]?.toUpperCase() ?? '?'
    return (
      <span className="signin-avatar signin-avatar-empty" aria-hidden="true">
        {initial}
      </span>
    )
  }
  return <img className="signin-avatar" src={api.personImage(person.id)} alt="" onError={() => setFailed(true)} />
}
