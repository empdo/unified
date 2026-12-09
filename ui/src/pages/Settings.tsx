import { useContext, useEffect, useState, type ReactNode } from 'react'
import { api, type Indexer, type Quality, type Settings, type Transfer } from '../api'
import { Notice, Spinner } from '../components'
import { useAction, useData } from '../hooks'
import { StatusContext } from '../status'

const RESOLUTIONS = ['2160p', '1080p', '720p', '576p', '480p']

interface Form {
  tmdbKey: string
  traktClientId: string
  indexers: Indexer[]
  quality: Quality
  seedRatio: number
  minFreeGB: number
  notifyURL: string
  jellyfinUrl: string
  subtitles: { languages: string; openSubtitlesKey: string; openSubtitlesUser: string; openSubtitlesPassword: string; subdlKey: string }
  transfer: Transfer
  newPassword: string
  removePassword: boolean
}

const toForm = (s: Settings): Form => ({
  tmdbKey: s.tmdbKey,
  traktClientId: s.traktClientId,
  indexers: s.indexers,
  quality: s.quality,
  seedRatio: s.seedRatio,
  minFreeGB: s.minFreeGB,
  notifyURL: s.notifyURL,
  jellyfinUrl: s.jellyfinUrl,
  subtitles: { ...s.subtitles, languages: s.subtitles.languages.join(', ') },
  transfer: s.transfer,
  newPassword: '',
  removePassword: false,
})

export default function SettingsPage() {
  const settings = useData(api.settings, [])
  const user = useContext(StatusContext)?.user ?? ''
  const [form, setForm] = useState<Form>()
  const [saved, setSaved] = useState(false)
  const save = useAction()

  useEffect(() => {
    if (settings.data) setForm(toForm(settings.data))
  }, [settings.data])

  if (settings.error) return <Notice kind="error">{settings.error}</Notice>
  if (!form || !settings.data) return <Spinner label="Loading settings…" />
  const s = settings.data
  const dirty = JSON.stringify(form) !== JSON.stringify(toForm(s))

  const update = (change: Partial<Form>) => {
    setForm({ ...form, ...change })
    setSaved(false)
  }
  const updateQuality = (change: Partial<Quality>) => update({ quality: { ...form.quality, ...change } })
  const updateTransfer = (change: Partial<Transfer>) => update({ transfer: { ...form.transfer, ...change } })
  const updateSubs = (change: Partial<Form['subtitles']>) => update({ subtitles: { ...form.subtitles, ...change } })
  const whole = (v: number) => Math.max(0, Math.round(v))

  const submit = async () => {
    const ok = await save.run(() =>
      api.saveSettings({
        tmdbKey: form.tmdbKey.trim(),
        traktClientId: form.traktClientId.trim(),
        indexers: form.indexers.map((ix) => ({ name: ix.name.trim(), url: ix.url.trim(), apiKey: ix.apiKey.trim() })),
        quality: form.quality,
        seedRatio: form.seedRatio,
        minFreeGB: form.minFreeGB,
        notifyURL: form.notifyURL.trim(),
        jellyfinUrl: form.jellyfinUrl.trim(),
        subtitles: {
          ...form.subtitles,
          languages: form.subtitles.languages.split(/[\s,]+/).filter(Boolean),
          openSubtitlesKey: form.subtitles.openSubtitlesKey.trim(),
          openSubtitlesUser: form.subtitles.openSubtitlesUser.trim(),
          subdlKey: form.subtitles.subdlKey.trim(),
        },
        transfer: { ...form.transfer, altSchedule: form.transfer.altSchedule.trim() },
        password: form.removePassword ? '' : form.newPassword || undefined,
      }),
    )
    if (ok) {
      setSaved(true)
      settings.reload()
    }
  }

  return (
    <div className="settings">
      <div className="page-head">
        <h1>Settings</h1>
      </div>

      <Section title="Indexers" hint="Torznab indexers, for example one per site in Prowlarr: http://host:9696/<id>/api">
        {form.indexers.length === 0 && <p className="muted">No indexers yet.</p>}
        {form.indexers.map((ix, i) => (
          <IndexerRow
            key={i}
            indexer={ix}
            onChange={(next) => update({ indexers: form.indexers.map((x, j) => (j === i ? next : x)) })}
            onRemove={() => update({ indexers: form.indexers.filter((_, j) => j !== i) })}
          />
        ))}
        <button
          className="button"
          onClick={() => update({ indexers: [...form.indexers, { name: '', url: '', apiKey: '' }] })}
        >
          Add indexer
        </button>
      </Section>

      <Section title="Metadata" hint="Titles, episode lists and posters come from TMDB.">
        <Field label="TMDB API key" help="Free from themoviedb.org → Settings → API." group>
          <SecretInput label="TMDB API key" value={form.tmdbKey} onChange={(v) => update({ tmdbKey: v })} />
        </Field>
        <Field
          label="Trakt client ID"
          help={
            <>
              Only for importing Trakt watchlists and lists on the Discover page. Create a free API app at{' '}
              <a href="https://trakt.tv/oauth/applications/new" target="_blank" rel="noreferrer">
                trakt.tv/oauth/applications
              </a>{' '}
              (any redirect URI works, e.g. urn:ietf:wg:oauth:2.0:oob) and paste its Client ID.
            </>
          }
          group
        >
          <SecretInput
            label="Trakt client ID"
            value={form.traktClientId}
            onChange={(v) => update({ traktClientId: v })}
          />
        </Field>
      </Section>

      <Section title="Quality" hint="Which releases are accepted, and which are preferred.">
        <Field label="Resolutions" help="Accepted resolutions, most preferred first." group>
          <ResolutionList value={form.quality.resolutions} onChange={(resolutions) => updateQuality({ resolutions })} />
        </Field>
        <Field label="Preferred codecs" help="Comma-separated. Releases with one of these rank higher.">
          <input
            value={form.quality.preferCodecs.join(', ')}
            onChange={(e) =>
              updateQuality({
                preferCodecs: e.target.value
                  .split(',')
                  .map((c) => c.trim())
                  .filter(Boolean),
              })
            }
          />
        </Field>
        <div className="field-row">
          <Field label="Max movie size (GB)">
            <NumberInput value={form.quality.maxMovieGB} onChange={(maxMovieGB) => updateQuality({ maxMovieGB })} />
          </Field>
          <Field label="Max episode size (GB)">
            <NumberInput
              value={form.quality.maxEpisodeGB}
              onChange={(maxEpisodeGB) => updateQuality({ maxEpisodeGB })}
            />
          </Field>
          <Field label="Min seeders">
            <NumberInput
              value={form.quality.minSeeders}
              step={1}
              onChange={(minSeeders) => updateQuality({ minSeeders: Math.round(minSeeders) })}
            />
          </Field>
        </div>
      </Section>

      <Section title="Seeding" hint="Finished downloads keep seeding after they are imported.">
        <Field
          label="Seed ratio"
          help="Stop seeding once a download has uploaded this many times its size. 0 seeds until unified stops."
        >
          <NumberInput value={form.seedRatio} onChange={(seedRatio) => update({ seedRatio })} />
        </Field>
      </Section>

      <Section
        title="Speed and connections"
        hint="Limits for all torrents together; 0 is no limit. A full upload is what slows the rest of the network down, so an upload limit a bit below your connection's upload speed helps most."
      >
        <div className="field-row">
          <Field label="Max download (KiB/s)" help="1000 KiB/s is about 8 Mbit/s.">
            <NumberInput
              value={form.transfer.maxDownloadKBps}
              step={100}
              onChange={(v) => updateTransfer({ maxDownloadKBps: whole(v) })}
            />
          </Field>
          <Field label="Max upload (KiB/s)">
            <NumberInput
              value={form.transfer.maxUploadKBps}
              step={50}
              onChange={(v) => updateTransfer({ maxUploadKBps: whole(v) })}
            />
          </Field>
        </div>
        <div className="field-row">
          <Field label="Alternative limits from–to" help="Daily, e.g. 08:00-23:00 while people are home. Empty turns them off.">
            <input
              value={form.transfer.altSchedule}
              placeholder="08:00-23:00"
              spellCheck={false}
              onChange={(e) => updateTransfer({ altSchedule: e.target.value })}
            />
          </Field>
          <Field label="Alt. download (KiB/s)">
            <NumberInput
              value={form.transfer.altDownloadKBps}
              step={100}
              onChange={(v) => updateTransfer({ altDownloadKBps: whole(v) })}
            />
          </Field>
          <Field label="Alt. upload (KiB/s)">
            <NumberInput
              value={form.transfer.altUploadKBps}
              step={50}
              onChange={(v) => updateTransfer({ altUploadKBps: whole(v) })}
            />
          </Field>
        </div>
        <div className="field-row">
          <Field label="Downloads at once" help="The rest wait in line.">
            <NumberInput
              value={form.transfer.maxActiveDownloads}
              step={1}
              onChange={(v) => updateTransfer({ maxActiveDownloads: whole(v) })}
            />
          </Field>
          <Field label="Seeding at once">
            <NumberInput
              value={form.transfer.maxActiveSeeds}
              step={1}
              onChange={(v) => updateTransfer({ maxActiveSeeds: whole(v) })}
            />
          </Field>
          <Field label="Peer connections" help="In total; too many can overwhelm a home router.">
            <NumberInput
              value={form.transfer.maxConnections}
              step={10}
              onChange={(v) => updateTransfer({ maxConnections: whole(v) })}
            />
          </Field>
        </div>
      </Section>

      <Section title="Storage" hint="Free space where downloads go is checked before anything new is downloaded.">
        <Field
          label="Keep free (GB)"
          help="Releases that would leave less than this free are not grabbed. 0 turns the check off."
        >
          <NumberInput value={form.minFreeGB} step={5} onChange={(minFreeGB) => update({ minFreeGB })} />
        </Field>
      </Section>

      <Section
        title="Notifications"
        hint="A message when something is imported, a download fails, the VPN drops, or disk space runs low."
      >
        <Field
          label="Notification URL"
          help="An ntfy topic (https://ntfy.sh/your-topic), a Discord webhook URL, or any URL that accepts a plain text POST. Empty sends none."
          group
        >
          <NotifyInput value={form.notifyURL} onChange={(notifyURL) => update({ notifyURL })} />
        </Field>
      </Section>

      <Section
        title="Subtitles"
        hint="Subtitles for what is in your library: looked for right after each import, and again every day while missing. Subtitles inside a video file count."
      >
        <Field label="Languages" help="Two-letter codes, most wanted first: sv, en. Empty looks for none.">
          <input value={form.subtitles.languages} placeholder="sv, en" onChange={(e) => updateSubs({ languages: e.target.value })} />
        </Field>
        <Field
          label="OpenSubtitles.com API key"
          help={
            <>
              Tried first. Make a free API consumer at{' '}
              <a href="https://www.opensubtitles.com/en/consumers" target="_blank" rel="noreferrer">
                opensubtitles.com/consumers
              </a>
              . Downloads also need an account there: about 20 a day for free.
            </>
          }
          group
        >
          <SecretInput
            label="OpenSubtitles.com API key"
            value={form.subtitles.openSubtitlesKey}
            onChange={(v) => updateSubs({ openSubtitlesKey: v })}
          />
        </Field>
        <div className="field-row">
          <Field label="OpenSubtitles.com user name">
            <input
              autoComplete="off"
              value={form.subtitles.openSubtitlesUser}
              onChange={(e) => updateSubs({ openSubtitlesUser: e.target.value })}
            />
          </Field>
          <Field label="Password" group>
            <SecretInput
              label="OpenSubtitles.com password"
              value={form.subtitles.openSubtitlesPassword}
              onChange={(v) => updateSubs({ openSubtitlesPassword: v })}
            />
          </Field>
        </div>
        <Field
          label="Subdl API key"
          help={
            <>
              Used when OpenSubtitles has nothing or no downloads left. Free at{' '}
              <a href="https://subdl.com" target="_blank" rel="noreferrer">
                subdl.com
              </a>
              .
            </>
          }
          group
        >
          <SecretInput label="Subdl API key" value={form.subtitles.subdlKey} onChange={(v) => updateSubs({ subdlKey: v })} />
        </Field>
      </Section>

      <Section
        title="Requests"
        hint="Apps made for Seerr or Jellyseerr, such as mako and Streamyfin, can search and request movies and shows here."
      >
        <Field
          label="Jellyfin server"
          help="Its users sign in to request, as they would in Seerr; Jellyfin admins can also withdraw requests. Use an address unified reaches directly, such as http://192.168.1.10:8096 or http://jellyfin:8096, rather than a public domain. In the app, enter this server's address where it asks for Seerr. Empty turns requests off."
        >
          <input
            type="url"
            placeholder="http://jellyfin:8096"
            value={form.jellyfinUrl}
            onChange={(e) => update({ jellyfinUrl: e.target.value })}
          />
        </Field>
      </Section>

      <Section
        title="Login"
        hint={s.oidcIssuer ? 'Signing in goes through your OIDC provider.' : 'A password for this web interface. Any user name works.'}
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
            <p className="muted small">{s.passwordSet ? 'A password is set.' : 'No password: anyone on your network can open this page.'}</p>
            <Field label={s.passwordSet ? 'New password' : 'Password'}>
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
                Remove the password
              </label>
            )}
          </>
        )}
      </Section>

      <Section title="System" hint="Change these in the config file, then restart.">
        <dl className="facts">
          <dt>Config file</dt>
          <dd>
            <code>{s.fixed.configPath}</code>
          </dd>
          <dt>Downloads</dt>
          <dd>
            <code>{s.fixed.downloadDir}</code>
          </dd>
          <dt>Movies</dt>
          <dd>
            <code>{s.fixed.moviesDir}</code>
          </dd>
          <dt>TV</dt>
          <dd>
            <code>{s.fixed.tvDir}</code>
          </dd>
          <dt>Data</dt>
          <dd>
            <code>{s.fixed.dataDir}</code>
          </dd>
          <dt>Torrent port</dt>
          <dd>{s.fixed.listenPort}</dd>
          <dt>VPN interface</dt>
          <dd>
            {s.fixed.vpnInterface ? <code>{s.fixed.vpnInterface}</code> : <span className="muted">none</span>}
            {s.fixed.vpnFromEnv && <span className="muted small"> (set by the container)</span>}
          </dd>
        </dl>
      </Section>

      <div className="savebar">
        {save.error && <span className="error-text">{save.error}</span>}
        {saved && !dirty && <span className="ok">Saved</span>}
        <button className="button" disabled={!dirty || save.busy} onClick={() => setForm(toForm(s))}>
          Undo changes
        </button>
        <button className="button primary" disabled={!dirty || save.busy} onClick={submit}>
          {save.busy ? 'Saving…' : 'Save'}
        </button>
      </div>
    </div>
  )
}

function Section({ title, hint, children }: { title: string; hint?: string; children: ReactNode }) {
  return (
    <section className="panel">
      <h2>{title}</h2>
      {hint && <p className="muted small">{hint}</p>}
      {children}
    </section>
  )
}

/** A labelled control. Use group for several controls, since a <label>
 * forwards clicks on its text to the first control inside it. */
function Field(props: { label: string; help?: ReactNode; group?: boolean; children: ReactNode }) {
  const { label, help, group, children } = props
  const body = (
    <>
      <span className="field-label">{label}</span>
      {children}
      {help && <span className="muted small">{help}</span>}
    </>
  )
  return group ? (
    <div className="field" role="group" aria-label={label}>
      {body}
    </div>
  ) : (
    <label className="field">{body}</label>
  )
}

function SecretInput(props: { label: string; value: string; onChange: (v: string) => void }) {
  const { label, value, onChange } = props
  const [shown, setShown] = useState(false)
  return (
    <span className="secret">
      <input
        type={shown ? 'text' : 'password'}
        aria-label={label}
        value={value}
        autoComplete="off"
        spellCheck={false}
        onChange={(e) => onChange(e.target.value)}
      />
      <button type="button" className="button small" onClick={() => setShown(!shown)}>
        {shown ? 'Hide' : 'Show'}
      </button>
    </span>
  )
}

function NumberInput({ value, onChange, step = 0.5 }: { value: number; onChange: (v: number) => void; step?: number }) {
  return (
    <input
      type="number"
      min={0}
      step={step}
      value={value}
      onChange={(e) => onChange(e.target.value === '' ? 0 : Number(e.target.value))}
    />
  )
}

function NotifyInput({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  const test = useAction()
  const [result, setResult] = useState<{ ok: boolean; error?: string }>()
  const run = () => {
    setResult(undefined)
    test.run(async () => setResult(await api.testNotify(value.trim())))
  }
  return (
    <>
      <span className="secret">
        <input
          aria-label="Notification URL"
          value={value}
          placeholder="https://ntfy.sh/your-topic"
          spellCheck={false}
          onChange={(e) => {
            onChange(e.target.value)
            setResult(undefined)
          }}
        />
        <button type="button" className="button small" onClick={run} disabled={test.busy || !value.trim()}>
          {test.busy ? 'Sending…' : 'Send test'}
        </button>
      </span>
      {result?.ok && <span className="ok">Sent</span>}
      {result && !result.ok && <span className="error-text">{result.error}</span>}
      {test.error && <span className="error-text">{test.error}</span>}
    </>
  )
}

function IndexerRow(props: { indexer: Indexer; onChange: (ix: Indexer) => void; onRemove: () => void }) {
  const { indexer, onChange, onRemove } = props
  const test = useAction()
  const [result, setResult] = useState<{ ok: boolean; error?: string }>()
  const run = () => {
    setResult(undefined)
    test.run(async () => setResult(await api.testIndexer(indexer)))
  }
  return (
    <div className="indexer">
      <div className="field-row">
        <Field label="Name">
          <input value={indexer.name} onChange={(e) => onChange({ ...indexer, name: e.target.value })} />
        </Field>
        <Field label="URL">
          <input
            value={indexer.url}
            placeholder="http://192.168.1.10:9696/1/api"
            onChange={(e) => onChange({ ...indexer, url: e.target.value })}
          />
        </Field>
      </div>
      <Field label="API key" group>
        <SecretInput label="API key" value={indexer.apiKey} onChange={(apiKey) => onChange({ ...indexer, apiKey })} />
      </Field>
      <div className="actions">
        <button className="button small" onClick={run} disabled={test.busy || !indexer.url}>
          {test.busy ? 'Testing…' : 'Test'}
        </button>
        <button className="button small danger" onClick={onRemove}>
          Remove
        </button>
        {result?.ok && <span className="ok">Works</span>}
        {result && !result.ok && <span className="error-text">{result.error}</span>}
        {test.error && <span className="error-text">{test.error}</span>}
      </div>
    </div>
  )
}

function ResolutionList({ value, onChange }: { value: string[]; onChange: (v: string[]) => void }) {
  const move = (i: number, by: number) => {
    const next = [...value]
    ;[next[i], next[i + by]] = [next[i + by], next[i]]
    onChange(next)
  }
  const unused = RESOLUTIONS.filter((r) => !value.includes(r))
  return (
    <div className="reslist">
      {value.map((r, i) => (
        <div className="res" key={r}>
          <span className="res-rank">{i + 1}</span>
          <span className="res-name">{r}</span>
          <button type="button" className="icon" aria-label={`Prefer ${r} more`} disabled={i === 0} onClick={() => move(i, -1)}>
            ↑
          </button>
          <button
            type="button"
            className="icon"
            aria-label={`Prefer ${r} less`}
            disabled={i === value.length - 1}
            onClick={() => move(i, 1)}
          >
            ↓
          </button>
          <button
            type="button"
            className="icon"
            aria-label={`Stop accepting ${r}`}
            disabled={value.length === 1}
            onClick={() => onChange(value.filter((x) => x !== r))}
          >
            ×
          </button>
        </div>
      ))}
      {unused.length > 0 && (
        <div className="res-add">
          {unused.map((r) => (
            <button type="button" key={r} className="button small" onClick={() => onChange([...value, r])}>
              + {r}
            </button>
          ))}
        </div>
      )}
    </div>
  )
}
