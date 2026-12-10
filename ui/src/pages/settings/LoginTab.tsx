import { api, type Settings } from '../../api'
import type { Form, Update } from './form'
import { Field, Section } from './shared'

/** How people sign in to this web interface. */
export default function LoginTab(props: { form: Form; update: Update<Form>; settings: Settings; user: string }) {
  const { form, update, settings: s, user } = props
  return (
    <>
      <Section
        title="Login"
        hint={
          s.oidcIssuer
            ? 'Signing in goes through your OIDC provider.'
            : 'A password for this web interface, kept as a hash. Scripts can send it with basic auth; any user name works.'
        }
      >
        {s.oidcIssuer ? (
          <>
            <p className="muted small">
              {user ? <>Signed in as {user} with </> : <>Signed in with </>}
              <code>{s.oidcIssuer}</code>. The password is not used. Change this under [oidc] in the config file.
            </p>
            <button
              className="button"
              onClick={async () => {
                await api.signOut()
                window.location.href = './'
              }}
            >
              Sign out
            </button>
          </>
        ) : s.passwordFromEnv ? (
          <p className="muted">The password is set by the UNIFIED_PASSWORD environment variable.</p>
        ) : (
          <>
            <p className="muted small">
              {s.passwordSet
                ? 'A password is set. Changing it signs out every other browser.'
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
                Remove the password, so anyone who can reach unified can use it
              </label>
            )}
            {s.passwordSet && (
              <button
                className="button"
                onClick={async () => {
                  await api.signOut()
                  window.location.href = './'
                }}
              >
                Sign out
              </button>
            )}
          </>
        )}
      </Section>
    </>
  )
}
