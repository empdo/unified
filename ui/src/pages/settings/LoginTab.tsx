import { useState } from 'react'
import { api, type Settings } from '../../api'
import { Busy } from '../../components'
import { useConfirm } from '../../confirm'
import { useAction } from '../../hooks'
import type { Form, Update } from './form'
import { Field, Section } from './shared'

/** How people sign in to this web interface. */
export default function LoginTab(props: { form: Form; update: Update<Form>; settings: Settings; user: string }) {
  const { settings: s } = props
  // Changed here at once, not with the form's Save.
  const [jellyfin, setJellyfin] = useState(s.jellyfinSignIn)
  const toggle = useAction()
  const confirm = useConfirm()
  const canTurnOn = !!s.jellyfinUrl && !!s.jellyfinApiKey

  const turn = async (on: boolean) => {
    const ok = await confirm(
      on
        ? {
            title: 'Sign in with Jellyfin accounts?',
            body: (
              <>
                Everyone signs in with their Jellyfin account. Jellyfin's admins get all of unified; everyone else gets the
                library, search, Discover, the calendar and activity, to ask for things within their space, without the
                settings or the machinery.{' '}
                {s.passwordSet
                  ? 'The password still works, for scripts and for when Jellyfin is down.'
                  : 'There is no password, so if Jellyfin is down nobody can sign in. Set one below to keep a way in.'}
              </>
            ),
            confirm: 'Sign in with Jellyfin',
          }
        : {
            title: 'Stop signing in with Jellyfin accounts?',
            body: s.passwordSet
              ? 'Only the password signs in to all of unified again. People can still sign in with Jellyfin at signin/, as members.'
              : 'There is no password, so anyone who can reach unified by its address on your network can use all of it.',
            confirm: 'Stop',
            danger: !s.passwordSet,
          },
    )
    if (!ok) return
    if (await toggle.run(() => api.setJellyfinSignIn(on))) {
      setJellyfin(on)
      // Without a password to stay signed in with, this browser signs in again.
      if (on && !s.passwordSet && !props.user) window.location.href = 'signin/'
    }
  }

  return (
    <>
      <Section
        title="Jellyfin accounts"
        hint="One sign-in for everyone: Jellyfin's admins get all of unified, everyone else the part of it for asking for things to watch."
      >
        {jellyfin ? (
          <>
            <p className="muted small">
              {props.user ? <>Signed in as {props.user}. </> : null}
              People sign in with their Jellyfin name and password, with Quick Connect
              {s.oidcIssuer ? <>, or with your OIDC provider as the Jellyfin account of the same user name</> : null}. Whoever
              Jellyfin stops letting in, or no longer makes an admin, loses it here within the hour.
            </p>
            <div className="actions">
              <button className="button" onClick={() => turn(false)} disabled={toggle.busy}>
                <Busy on={toggle.busy} label="Turning off…">
                  Stop signing in with Jellyfin
                </Busy>
              </button>
            </div>
          </>
        ) : (
          <>
            <p className="muted small">
              {canTurnOn
                ? 'Turn this on to make signing in with Jellyfin, at signin/, the way in for everyone.'
                : 'Set the Jellyfin address and an API key under Jellyfin first: unified uses the key to check on whoever signs in.'}
            </p>
            <button className="button" onClick={() => turn(true)} disabled={!canTurnOn || toggle.busy}>
              <Busy on={toggle.busy} label="Turning on…">
                Sign in with Jellyfin accounts
              </Busy>
            </button>
          </>
        )}
        {toggle.error && <p className="error-text">{toggle.error}</p>}
      </Section>
      <PasswordSection {...props} jellyfin={jellyfin} />
    </>
  )
}

function PasswordSection(props: { form: Form; update: Update<Form>; settings: Settings; user: string; jellyfin: boolean }) {
  const { form, update, settings: s, user, jellyfin } = props
  const oidc = !!s.oidcIssuer && !jellyfin
  const signOut = (
    <button
      className="button"
      onClick={async () => {
        await api.signOut()
        window.location.href = './'
      }}
    >
      Sign out
    </button>
  )
  return (
    <Section
      title={jellyfin ? 'Password' : 'Login'}
      hint={
        oidc
          ? 'Signing in goes through your OIDC provider.'
          : jellyfin
            ? 'A way in beside Jellyfin, for scripts and for when Jellyfin is down; kept as a hash. Scripts send it with basic auth; any user name works.'
            : 'A password for this web interface, kept as a hash. Scripts can send it with basic auth; any user name works.'
      }
    >
      {oidc ? (
        <>
          <p className="muted small">
            {user ? <>Signed in as {user} with </> : <>Signed in with </>}
            <code>{s.oidcIssuer}</code>. The password is not used. Change this under [oidc] in the config file.
          </p>
          {signOut}
        </>
      ) : s.passwordFromEnv ? (
        <>
          <p className="muted">The password is set by the UNIFIED_PASSWORD environment variable.</p>
          {jellyfin && signOut}
        </>
      ) : (
        <>
          <p className="muted small">
            {s.passwordSet
              ? 'A password is set. Changing it signs out every other browser signed in with it.'
              : jellyfin
                ? 'No password: only Jellyfin accounts sign in.'
                : 'No password: anyone who can reach unified by its address on your network can use it.'}
          </p>
          <Field label={s.passwordSet ? 'New password' : 'Password'} help="At least 8 characters.">
            <input
              type="password"
              autoComplete="new-password"
              value={form.newPassword}
              disabled={form.removePassword}
              onChange={(e) => update({ newPassword: e.target.value })}
            />
          </Field>
          {s.passwordSet && (
            <label className="check">
              <input
                type="checkbox"
                checked={form.removePassword}
                onChange={(e) => update({ removePassword: e.target.checked, newPassword: '' })}
              />
              {jellyfin
                ? 'Remove the password, so only Jellyfin accounts sign in'
                : 'Remove the password, so anyone who can reach unified can use it'}
            </label>
          )}
          {(s.passwordSet || jellyfin) && signOut}
        </>
      )}
    </Section>
  )
}
