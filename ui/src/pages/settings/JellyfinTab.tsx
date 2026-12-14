import { useState } from 'react'
import { api, type JellyfinCheck, type Naming, type RequestUser, type Settings } from '../../api'
import { Busy, Notice, Spinner } from '../../components'
import { bytes } from '../../format'
import { useAction, useData } from '../../hooks'
import { type Form, type Update } from './form'
import { Field, More, SecretInput, Section } from './shared'

/** Everything to do with Jellyfin: the server, file names it matches, and requests from its users. */
export default function JellyfinTab(props: {
  form: Form
  update: Update<Form>
  updateNaming: Update<Naming>
  settings: Settings
}) {
  const { form, update, updateNaming } = props
  return (
    <>
      <Section
        title="Requests"
        hint="Apps made for Seerr or Jellyseerr, such as mako and Streamyfin, can search and request movies and shows here."
      >
        <p className="small">
          Jellyfin's users sign in to request, as they would in Seerr, and can withdraw what someone else wants too;
          Jellyfin admins can withdraw any request. Without an app, they sign in to unified itself at{' '}
          <a href="signin/">/signin</a>, and see the library, ask for things and follow them as they download, without
          the settings or the machinery. Below, each person can be given a space limit.
        </p>
        <UserLimits />
      </Section>

      <Section title="Jellyfin server" hint="Where unified reaches Jellyfin.">
        <Field
          label="Address"
          help="Use an address unified reaches directly, such as http://192.168.1.10:8096, rather than a public domain. Empty turns requests off."
          more="Another example is http://jellyfin:8096 when both run in containers on one network."
        >
          <input type="url" value={form.jellyfinUrl} onChange={(e) => update({ jellyfinUrl: e.target.value })} />
        </Field>
      </Section>

      <Section
        title="Library updates"
        hint="With an API key, unified tells Jellyfin about new movies and episodes, subtitles and deleted files."
        more="They show up at once instead of at Jellyfin's next scan."
      >
        <Field label="API key" help="Make one in Jellyfin under Dashboard → API Keys. Empty leaves Jellyfin to find changes itself." group>
          <SecretInput label="Jellyfin API key" value={form.jellyfinApiKey} onChange={(v) => update({ jellyfinApiKey: v })} />
        </Field>
        <JellyfinTest url={form.jellyfinUrl.trim()} apiKey={form.jellyfinApiKey.trim()} />
      </Section>

      <Section
        title="Play while downloading"
        hint="What starts downloading shows in Jellyfin at once and can be played there before the download is done."
        more="It appears as a .strm file in the library that the real file replaces once it is imported."
      >
        <Field
          label="unified's address for Jellyfin"
          help="An address Jellyfin and the apps people watch in can reach, such as http://192.168.1.10:8080. Empty turns it off."
          more="Apps often open it themselves, so it must work from them too, not only from Jellyfin's container. Changes apply to downloads that start from then on."
        >
          <input
            type="url"
            placeholder="http://192.168.1.10:8080"
            value={form.strmUrl}
            onChange={(e) => update({ strmUrl: e.target.value })}
          />
        </Field>
      </Section>

      <Section
        title="Folders and file names"
        hint="Files must be numbered as your Jellyfin numbers episodes, or it matches them to the wrong ones."
        more="Much anime is one long season on TMDB and split into seasons on TheTVDB: Frieren's 29th episode is S01E29 on one and S02E01 on the other. Unified shows seasons the TheTVDB way either way."
      >
        <Field
          label="Number episode files as"
          help="Changing it applies to files imported from then on; files already in the library keep their names."
        >
          <select
            value={form.episodeNumbering}
            onChange={(e) => update({ episodeNumbering: e.target.value as 'tmdb' | 'tvdb' })}
          >
            <option value="tmdb">TMDB: Show - S01E29 (Jellyfin's default)</option>
            <option value="tvdb">TheTVDB: Show - S02E01 (Jellyfin with the TheTVDB plugin)</option>
          </select>
        </Field>
        <p className="small muted">
          Names are patterns of {'{Title}'}, {'{Year}'}, {'{Season}'}, {'{Episode}'} ({'{Season:00}'} for two digits),{' '}
          {'{EpisodeTitle}'}, {'{Quality}'}, {'{Resolution}'} and {'{Source}'}.
        </p>
        <More>
          Brackets and dashes an empty value leaves are dropped. A show or movie already in a folder stays in it, and
          a new season follows the style of the show's other season folders.
        </More>
        <div className="field-row">
          <Field label="Show folder">
            <input value={form.naming.showFolder} onChange={(e) => updateNaming({ showFolder: e.target.value })} />
          </Field>
          <Field label="Season folder" help='"." for none'>
            <input value={form.naming.seasonFolder} onChange={(e) => updateNaming({ seasonFolder: e.target.value })} />
          </Field>
        </div>
        <Field label="Episode file">
          <input value={form.naming.episodeFile} onChange={(e) => updateNaming({ episodeFile: e.target.value })} />
        </Field>
        <div className="field-row">
          <Field label="Movie folder">
            <input value={form.naming.movieFolder} onChange={(e) => updateNaming({ movieFolder: e.target.value })} />
          </Field>
          <Field label="Movie file">
            <input value={form.naming.movieFile} onChange={(e) => updateNaming({ movieFile: e.target.value })} />
          </Field>
        </div>
      </Section>
    </>
  )
}

/** The people who requested, each with a space limit of their own; blank is no limit. */
function UserLimits() {
  const users = useData(api.users, [], undefined, { keep: true })
  if (users.error) return <Notice kind="error">{users.error}</Notice>
  if (!users.data) return <Spinner label="Loading people…" />
  if (users.data.length === 0) return <p className="muted small">Nobody has signed in through the Seerr API yet.</p>
  return (
    <div className="table-wrap">
      <table className="releases user-limits">
        <thead>
          <tr>
            <th>Person</th>
            <th>Takes</th>
            <th>Space limit (GB)</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {users.data.map((u) => (
            // Keyed by the saved limit too: a row starts again from what the server holds whenever it changes.
            <UserLimitsRow key={`${u.id}:${u.spaceGB}`} user={u} reload={users.reload} />
          ))}
        </tbody>
      </table>
    </div>
  )
}

function UserLimitsRow({ user, reload }: { user: RequestUser; reload: () => void }) {
  const saved = user.spaceGB?.toString() ?? ''
  const [text, setText] = useState(saved)
  const save = useAction()
  const submit = async () => {
    const gb = text.trim() === '' ? null : Math.max(0, Math.round(Number(text)))
    if (await save.run(() => api.saveUser(user.id, gb || null))) reload()
  }
  return (
    <tr>
      <td>
        <div className="release-name">{user.name}</div>
        {user.admin && <div className="muted small">Jellyfin admin</div>}
        {save.error && <div className="error small">{save.error}</div>}
      </td>
      <td className="num">{bytes(user.spaceUsed)}</td>
      <td>
        <input
          type="number"
          min={0}
          aria-label={`Space limit in GB for ${user.name}`}
          placeholder="None"
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
      </td>
      <td>
        <button type="button" className="button small" disabled={text === saved || save.busy} onClick={submit}>
          Save
        </button>
      </td>
    </tr>
  )
}

/** Checks the Jellyfin address and API key as entered, and shows where Jellyfin has unified's folders. */
function JellyfinTest({ url, apiKey }: { url: string; apiKey: string }) {
  const test = useAction()
  const [result, setResult] = useState<JellyfinCheck>()
  const run = () => {
    setResult(undefined)
    test.run(async () => setResult(await api.testJellyfin(url, apiKey)))
  }
  const folder = (what: string, path: string) =>
    path ? (
      <>
        {what} are at <code>{path}</code> in Jellyfin.
      </>
    ) : (
      <>No Jellyfin library matches unified's {what.toLowerCase()} folder; Jellyfin scans all libraries for those.</>
    )
  return (
    <div className="jellyfin-test">
      <button type="button" className="button small" onClick={run} disabled={test.busy || !url || !apiKey}>
        <Busy on={test.busy} label="Testing…">
Test
</Busy>
      </button>
      {test.error && <span className="error-text">{test.error}</span>}
      {result &&
        (result.ok ? (
          <div className="small">
            <span className="ok">
              Connected to {result.server || 'Jellyfin'} {result.version}
            </span>
            <div>{folder('Movies', result.movies)}</div>
            <div>{folder('Shows', result.tv)}</div>
          </div>
        ) : (
          <span className="error-text">{result.error}</span>
        ))}
    </div>
  )
}
