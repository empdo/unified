import { useState } from 'react'
import { api, type Settings } from '../../api'
import { X } from 'lucide-react'
import { Busy, Stack } from '../../components'
import { useConfirm } from '../../confirm'
import { useAction } from '../../hooks'
import { newRowId, oidcOn, type Form, type Update } from './form'
import { Field, SecretInput, Section } from './shared'

type Props = { form: Form; update: Update<Form>; settings: Settings; user: string }

/** How people sign in to this web interface. Jellyfin accounts are turned on and off here at once, not with the
 * form's Save; the page keeps whether they are, so the save asks the right questions. */
export default function LoginTab(props: Props & { jellyfin: boolean; setJellyfin: (on: boolean) => void }) {
  const { settings: s, jellyfin, setJellyfin } = props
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
      <OIDCSection {...props} jellyfin={jellyfin} />
    </>
  )
}

function PasswordSection(props: Props & { jellyfin: boolean }) {
  const { form, update, settings: s, user, jellyfin } = props
  // OIDC replaces the password without Jellyfin accounts, also while being turned on here.
  const oidc = oidcOn(form.oidc) && !jellyfin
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
            {s.oidcIssuer ? (
              <>
                {user ? <>Signed in as {user} with </> : <>Signed in with </>}
                <code>{s.oidcIssuer}</code>. The password is not used; change how people sign in under Single sign-on
                below.
              </>
            ) : (
              'Once saved, the password stops working: everyone signs in through your OIDC provider.'
            )}
          </p>
          {s.oidcIssuer && signOut}
        </>
      ) : s.passwordFrom ? (
        <>
          <p className="muted">
            {s.passwordFrom === 'UNIFIED_PASSWORD' ? (
              'The password is set by the UNIFIED_PASSWORD environment variable.'
            ) : (
              <>
                The password is set by <code>password</code> in the config file, at each start. Delete it from the file
                to change the password here; unified keeps it until then.
              </>
            )}
          </p>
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

function OIDCSection(props: Props & { jellyfin: boolean }) {
  const { form, update, settings: s, jellyfin } = props
  const o = form.oidc
  const set = (change: Partial<Form['oidc']>) => update({ oidc: { ...o, ...change } })
  // The app's address, with any path in front of unified, as the provider must send people back to it.
  const base = new URL('.', window.location.href)
  const callback = o.redirectUrl.trim() || new URL('auth/callback', base).href
  const underPath = base.pathname !== '/' && !o.redirectUrl.trim()
  const [copied, setCopied] = useState(false)
  // The clipboard is only there on HTTPS and localhost; elsewhere the address is selected to copy by hand.
  const canCopy = window.isSecureContext && !!navigator.clipboard
  const copy = () =>
    navigator.clipboard.writeText(callback).then(
      () => setCopied(true),
      () => setCopied(false),
    )
  return (
    <Section
      title="Single sign-on (OIDC)"
      hint={
        jellyfin
          ? 'Adds “Use single sign-on” to the sign-in page, through a provider such as Pocket ID. Whoever signs in there gets in as the Jellyfin account with their user name (preferred_username), or the one matched to it below.'
          : 'Sign in through a provider such as Pocket ID instead of the password. Once set up, the password no longer works, also not for scripts.'
      }
      more={
        <>
          Register unified at your provider as a client with a secret (in Pocket ID, under OIDC Clients) and the
          callback URL below, then fill in its issuer URL, client ID and secret here. Saving checks that the provider
          answers at the issuer URL. Empty the issuer and client ID to turn it off. Locked out? On the machine unified
          runs on, run <code>unified password --none</code> (or <code>unified password</code> for a new password) and
          restart unified, or empty <code>[oidc]</code> in the config file and restart it.
        </>
      }
    >
      <Field label="Issuer URL" help="The provider's address; for Pocket ID, the address it is opened at.">
        <input
          type="url"
          placeholder="https://id.example.com"
          spellCheck={false}
          value={o.issuer}
          onChange={(e) => set({ issuer: e.target.value })}
        />
      </Field>
      <Field
        label="Provider name (optional)"
        help="Only names the button on the sign-in page, as in “Sign in with Pocket ID”. Leave it empty for “Use single sign-on”."
      >
        <input placeholder="Pocket ID" maxLength={40} value={o.name} onChange={(e) => set({ name: e.target.value })} />
      </Field>
      <Field label="Client ID">
        <input spellCheck={false} value={o.clientId} onChange={(e) => set({ clientId: e.target.value })} />
      </Field>
      <Field label="Client secret" group>
        <SecretInput label="OIDC client secret" value={o.clientSecret} onChange={(v) => set({ clientSecret: v })} />
      </Field>
      <Field
        label="Allowed users"
        help={
          jellyfin
            ? 'Emails or user names, comma-separated, who may try; they still need a Jellyfin account. Empty: anyone the provider signs in.'
            : 'Emails or user names, comma-separated. Empty: anyone the provider signs in, so set it with a provider anyone can sign up at.'
        }
      >
        <input spellCheck={false} value={o.users} onChange={(e) => set({ users: e.target.value })} />
      </Field>
      {jellyfin && <NameMatches form={form} update={update} provider={o.name.trim()} />}
      <Field
        label="Callback URL"
        help={
          underPath
            ? 'Register this at the provider. unified is opened under a path here, so also set it as the redirect URL below.'
            : 'Register this at the provider.'
        }
        group
      >
        <span className="copy-field">
          <input readOnly value={callback} aria-label="Callback URL" onFocus={(e) => e.currentTarget.select()} />
          {canCopy && (
            <button type="button" className="button small" onClick={copy}>
              <Stack show={copied ? 1 : 0}>{['Copy', 'Copied']}</Stack>
            </button>
          )}
        </span>
      </Field>
      <details className="more" open={!!s.oidc.redirectUrl || undefined}>
        <summary>Redirect URL</summary>
        <div>
          <Field
            label="Redirect URL"
            help="Only needed where unified can't tell its own address, as behind some proxies or under a path. Empty: the address unified is opened at, plus /auth/callback."
          >
            <input
              type="url"
              placeholder="https://unified.example.com/auth/callback"
              spellCheck={false}
              value={o.redirectUrl}
              onChange={(e) => set({ redirectUrl: e.target.value })}
            />
          </Field>
        </div>
      </details>
    </Section>
  )
}

/** Provider user names matched to Jellyfin accounts of another name. */
function NameMatches(props: { form: Form; update: Update<Form>; provider: string }) {
  const { form, update, provider } = props
  const rows = form.oidc.jellyfinNames
  const setRows = (jellyfinNames: Form['oidc']['jellyfinNames']) => update({ oidc: { ...form.oidc, jellyfinNames } })
  const theirs = `${provider || 'Provider'} user name`
  return (
    <Field
      label="Matched names (optional)"
      help={
        <>
          Only for people whose {provider || 'provider'} user name isn't their Jellyfin name; everyone else needs no line
          here. A Jellyfin account matched here is reached only from the names matched to it, so nobody can take it by
          renaming themselves at the provider.
        </>
      }
      group
    >
      {rows.length > 0 && (
        <div className="name-matches">
          <span className="muted small" aria-hidden="true">
            {theirs}
          </span>
          <span aria-hidden="true" />
          <span className="muted small" aria-hidden="true">
            Jellyfin account
          </span>
          <span aria-hidden="true" />
          {rows.map((m) => (
            <div key={m.rowId} className="name-match">
              <input
                aria-label={theirs}
                spellCheck={false}
                autoCapitalize="none"
                value={m.provider}
                onChange={(e) => setRows(rows.map((r) => (r.rowId === m.rowId ? { ...r, provider: e.target.value } : r)))}
              />
              <span className="muted" aria-hidden="true">
                →
              </span>
              <input
                aria-label="Jellyfin account"
                spellCheck={false}
                autoCapitalize="none"
                value={m.jellyfin}
                onChange={(e) => setRows(rows.map((r) => (r.rowId === m.rowId ? { ...r, jellyfin: e.target.value } : r)))}
              />
              <button
                type="button"
                className="button quiet small"
                aria-label={`Remove the match for ${m.provider || 'this name'}`}
                onClick={() => setRows(rows.filter((r) => r.rowId !== m.rowId))}
              >
                <X size={16} aria-hidden="true" />
              </button>
            </div>
          ))}
        </div>
      )}
      <div className="actions">
        <button
          type="button"
          className="button small"
          onClick={() => setRows([...rows, { provider: '', jellyfin: '', rowId: newRowId() }])}
        >
          Match a name
        </button>
      </div>
    </Field>
  )
}
