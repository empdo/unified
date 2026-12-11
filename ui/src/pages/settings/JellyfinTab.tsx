import { useState } from 'react'
import { api, type JellyfinCheck, type Naming, type OwnLimits, type RequestLimits, type RequestUser, type Settings } from '../../api'
import { Busy, Notice, Spinner } from '../../components'
import { useAction, useData } from '../../hooks'
import { whole, type Form, type Update } from './form'
import { Field, More, SecretInput, Section } from './shared'

/** Everything to do with Jellyfin: the server, file names it matches, and requests from its users. */
export default function JellyfinTab(props: {
  form: Form
  update: Update<Form>
  updateNaming: Update<Naming>
  updateRequests: Update<RequestLimits>
  settings: Settings
}) {
  const { form, update, updateNaming, updateRequests, settings } = props
  return (
    <>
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

      <Section
        title="Requests"
        hint="Apps made for Seerr or Jellyseerr, such as mako and Streamyfin, can search and request movies and shows here."
      >
        <p className="small">
          Jellyfin's users sign in to request, as they would in Seerr; Jellyfin admins can also withdraw requests.
        </p>
        <More>
          In the app, enter this server's address where it asks for Seerr. Requests are on while a Jellyfin address is
          set.
        </More>
        <Field label="Movies" group help="How many movies each person may request within this many days. 0 is no limit.">
          <span className="quota-inputs">
            <input
              type="number"
              min={0}
              aria-label="Movie limit"
              value={form.requests.movieLimit}
              onChange={(e) => updateRequests({ movieLimit: whole(Number(e.target.value)) })}
            />
            <span>per</span>
            <input
              type="number"
              min={1}
              aria-label="Movie window in days"
              value={form.requests.movieDays}
              onChange={(e) => updateRequests({ movieDays: Math.max(1, whole(Number(e.target.value))) })}
            />
            <span>days</span>
          </span>
        </Field>
        <Field label="Seasons" group help="How many seasons of shows each person may request within this many days. 0 is no limit.">
          <span className="quota-inputs">
            <input
              type="number"
              min={0}
              aria-label="Season limit"
              value={form.requests.seasonLimit}
              onChange={(e) => updateRequests({ seasonLimit: whole(Number(e.target.value)) })}
            />
            <span>per</span>
            <input
              type="number"
              min={1}
              aria-label="Season window in days"
              value={form.requests.seasonDays}
              onChange={(e) => updateRequests({ seasonDays: Math.max(1, whole(Number(e.target.value))) })}
            />
            <span>days</span>
          </span>
        </Field>
        <UserLimits defaults={settings.requests} />
      </Section>
    </>
  )
}

/** The people who requested, with limits of their own that replace the defaults; blank uses the default. */
function UserLimits({ defaults }: { defaults: RequestLimits }) {
  // The same people after the defaults are saved, so the table stays while it reloads.
  const users = useData(api.users, [defaults], undefined, { keep: true })
  if (users.error) return <Notice kind="error">{users.error}</Notice>
  if (!users.data) return <Spinner label="Loading people…" />
  if (users.data.length === 0) return <p className="muted small">Nobody has signed in through the Seerr API yet.</p>
  return (
    <div className="table-wrap">
      <table className="releases user-limits">
        <thead>
          <tr>
            <th>Person</th>
            <th>Movies</th>
            <th>Days</th>
            <th>Seasons</th>
            <th>Days</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {users.data.map((u) => (
            // Keyed by the saved limits too: a row starts again from what the server holds whenever they change.
            <UserLimitsRow key={`${u.id}:${JSON.stringify(u.own)}`} user={u} defaults={defaults} reload={users.reload} />
          ))}
        </tbody>
      </table>
    </div>
  )
}

type OwnText = Record<keyof OwnLimits, string>

const toText = (o: OwnLimits): OwnText => ({
  movieLimit: o.movieLimit?.toString() ?? '',
  movieDays: o.movieDays?.toString() ?? '',
  seasonLimit: o.seasonLimit?.toString() ?? '',
  seasonDays: o.seasonDays?.toString() ?? '',
})

function UserLimitsRow({ user, defaults, reload }: { user: RequestUser; defaults: RequestLimits; reload: () => void }) {
  const [text, setText] = useState<OwnText>(toText(user.own))
  const save = useAction()
  const dirty = JSON.stringify(text) !== JSON.stringify(toText(user.own))
  const number = (v: string) => (v.trim() === '' ? null : Math.max(0, Math.round(Number(v))))
  const field = (key: keyof OwnLimits, label: string, fallback: number) => (
    <td>
      <input
        type="number"
        min={key.endsWith('Days') ? 1 : 0}
        aria-label={`${label} for ${user.name}`}
        placeholder={String(fallback)}
        disabled={user.admin && !key.endsWith('Days')}
        value={text[key]}
        onChange={(e) => setText({ ...text, [key]: e.target.value })}
      />
    </td>
  )
  const submit = async () => {
    const own: OwnLimits = {
      movieLimit: number(text.movieLimit),
      movieDays: number(text.movieDays),
      seasonLimit: number(text.seasonLimit),
      seasonDays: number(text.seasonDays),
    }
    if (await save.run(() => api.saveUser(user.id, own))) reload()
  }
  return (
    <tr>
      <td>
        <div className="release-name">{user.name}</div>
        <div className="muted small">
          {user.admin ? 'Admin, no limits. ' : ''}
          Used {user.movieUsed} movies, {user.seasonUsed} seasons
        </div>
        {save.error && <div className="error small">{save.error}</div>}
      </td>
      {field('movieLimit', 'Movie limit', defaults.movieLimit)}
      {field('movieDays', 'Movie days', defaults.movieDays)}
      {field('seasonLimit', 'Season limit', defaults.seasonLimit)}
      {field('seasonDays', 'Season days', defaults.seasonDays)}
      <td>
        <button type="button" className="button small" disabled={!dirty || save.busy} onClick={submit}>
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
