import { useState } from 'react'
import { api, type Indexer, type ProwlarrCheck, type ProwlarrSync, type Settings } from '../../api'
import { Busy } from '../../components'
import { useAction } from '../../hooks'
import { newRowId, unkeyRows, type Form, type Keyed, type Update } from './form'
import { Field, NumberInput, SecretInput, Section } from './shared'

/** Where releases and metadata come from: the indexers and the TMDB and Trakt keys. */
export default function SourcesTab(props: {
  form: Form
  update: Update<Form>
  settings: Settings
  /** Whether any setting has changes not saved yet. */
  dirty: boolean
  reload: () => void
}) {
  const { form, update, settings, dirty, reload } = props
  return (
    <>
      <ProwlarrSection form={form} update={update} settings={settings} dirty={dirty} reload={reload} />

      <Section
        title="Indexers"
        hint="Torznab indexers. Those from Prowlarr appear here by themselves; others can be added by hand with a Torznab address."
      >
        {form.indexers.length === 0 && <p className="muted">No indexers yet. Without one, nothing can be searched for.</p>}
        {form.indexers.map((ix) => (
          <IndexerRow
            key={ix.rowId}
            indexer={ix}
            onChange={(next) => update({ indexers: form.indexers.map((x) => (x.rowId === ix.rowId ? next : x)) })}
            onRemove={() => update({ indexers: form.indexers.filter((x) => x.rowId !== ix.rowId) })}
          />
        ))}
        <button
          className={form.indexers.length === 0 ? 'button primary' : 'button'}
          onClick={() => update({ indexers: [...form.indexers, { name: '', url: '', apiKey: '', timeoutSeconds: 0, seedRatio: null, minSeedHours: null, prowlarrId: 0, pausedUntil: '', rowId: newRowId() }] })}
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
          help="Only for importing Trakt watchlists and lists on the Discover page."
          more={
            <>
              Create a free API app at{' '}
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
    </>
  )
}

/** The time of day of a moment, or with its date when it is not today. */
function when(iso: string): string {
  const d = new Date(iso)
  const time = d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' })
  return d.toDateString() === new Date().toDateString() ? time : `${d.toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })} at ${time}`
}

/** What a sync did, in a sentence. */
function syncSummary(r: ProwlarrSync): string {
  const parts = [
    r.added.length && `Added ${r.added.join(', ')}.`,
    r.linked.length && `${r.linked.join(', ')} ${r.linked.length === 1 ? 'was' : 'were'} added by hand before, and now follow${r.linked.length === 1 ? 's' : ''} Prowlarr.`,
    r.removed.length && `Removed ${r.removed.join(', ')}, which Prowlarr no longer has.`,
  ].filter(Boolean)
  return parts.length ? parts.join(' ') : 'The indexers already match Prowlarr.'
}

function ProwlarrSection(props: { form: Form; update: Update<Form>; settings: Settings; dirty: boolean; reload: () => void }) {
  const { form, update, settings, dirty, reload } = props
  const url = form.prowlarrUrl.trim()
  const apiKey = form.prowlarrApiKey.trim()
  const test = useAction()
  const sync = useAction()
  const [checked, setChecked] = useState<ProwlarrCheck>()
  const [synced, setSynced] = useState<ProwlarrSync>()
  const status = settings.prowlarr
  const saved = !!settings.prowlarrUrl && !!settings.prowlarrApiKey
  return (
    <Section
      title="Prowlarr"
      hint="Unified takes the indexers from Prowlarr, and keeps them up to date as you add, disable and delete them there."
      more="Only enabled torrent indexers are used. It syncs when you save these settings, with Sync now, and every 15 minutes. An indexer you add by hand here is never touched; one that points at this Prowlarr is taken over the first time, rather than added twice. A name, timeout or seeding rule you change here stays, whatever Prowlarr calls the indexer."
    >
      <Field
        label="Address"
        help="An address unified reaches directly, such as http://192.168.1.10:9696, or http://prowlarr:9696 when both run in containers on one network. Empty turns it off."
      >
        <input
          type="url"
          placeholder="http://prowlarr:9696"
          value={form.prowlarrUrl}
          onChange={(e) => update({ prowlarrUrl: e.target.value })}
        />
      </Field>
      <Field label="API key" help="Copy it from Prowlarr under Settings → General. Every indexer from Prowlarr searches with it." group>
        <SecretInput label="Prowlarr API key" value={form.prowlarrApiKey} onChange={(v) => update({ prowlarrApiKey: v })} />
      </Field>
      <div className="jellyfin-test">
        <button
          type="button"
          className="button small"
          disabled={test.busy || !url || !apiKey}
          onClick={() => {
            setChecked(undefined)
            test.run(async () => setChecked(await api.testProwlarr(url, apiKey)))
          }}
        >
          <Busy on={test.busy} label="Testing…">
            Test
          </Busy>
        </button>
        <button
          type="button"
          className="button small"
          disabled={sync.busy || !saved || dirty}
          title={dirty ? 'Save the settings first' : undefined}
          onClick={() => {
            setSynced(undefined)
            sync.run(async () => {
              const r = await api.syncProwlarr()
              setSynced(r)
              reload()
            })
          }}
        >
          <Busy on={sync.busy} label="Syncing…">
            Sync now
          </Busy>
        </button>
        {test.error && <span className="error-text">{test.error}</span>}
        {sync.error && <span className="error-text">{sync.error}</span>}
        {checked?.ok && (
          <span className="ok">
            Connected. Prowlarr has {checked.indexers} enabled torrent {checked.indexers === 1 ? 'indexer' : 'indexers'}.
          </span>
        )}
        {checked && !checked.ok && <span className="error-text">{checked.error}</span>}
        {synced && !synced.error && <span className="small">{syncSummary(synced)}</span>}
        {synced?.error && <span className="error-text">{synced.error}</span>}
      </div>
      {dirty && saved && <p className="small muted">Save the settings before syncing; Sync now uses what is saved.</p>}
      {status.error && (
        <p className="small error-text" role="status">
          The last sync failed: {status.error} Nothing was removed, and the indexers below keep working.
        </p>
      )}
      {!status.error && status.syncedAt && saved && <p className="small muted">Last synced at {when(status.syncedAt)}.</p>}
    </Section>
  )
}

function IndexerRow(props: { indexer: Keyed<Indexer>; onChange: (ix: Keyed<Indexer>) => void; onRemove: () => void }) {
  const { indexer, onChange, onRemove } = props
  const test = useAction()
  const [result, setResult] = useState<{ ok: boolean; error?: string }>()
  const run = () => {
    setResult(undefined)
    test.run(async () => setResult(await api.testIndexer(unkeyRows([indexer])[0])))
  }
  const linked = indexer.prowlarrId !== 0
  return (
    <div className="indexer">
      {linked && (
        <p className="small" data-testid="from-prowlarr">
          <strong>From Prowlarr.</strong> Its address and key follow the Prowlarr settings above, and it goes when Prowlarr
          disables or deletes it.
          {indexer.pausedUntil && <> Prowlarr has paused it until {when(indexer.pausedUntil)}.</>}
        </p>
      )}
      <div className="field-row">
        <Field label="Name" help={linked ? 'Searches and seeding rules follow this name, so it stays when Prowlarr renames the indexer.' : undefined}>
          <input value={indexer.name} onChange={(e) => onChange({ ...indexer, name: e.target.value })} />
        </Field>
        {!linked && (
          <Field label="URL">
            <input
              value={indexer.url}
              placeholder="http://192.168.1.10:9696/1/api"
              onChange={(e) => onChange({ ...indexer, url: e.target.value })}
            />
          </Field>
        )}
      </div>
      <Field label="Timeout (seconds)" help="How long to wait for an answer. 0 is the default, 20 seconds."
        more="Sites behind FlareSolverr can take a minute for their first search: give those 90 or so.">
        <NumberInput
          value={indexer.timeoutSeconds ?? 0}
          step={10}
          onChange={(v) => onChange({ ...indexer, timeoutSeconds: Math.max(0, Math.round(v)) })}
        />
      </Field>
      <div className="field-row">
        <Field label="Seed ratio" help="For private trackers: replaces the global seed ratio for downloads from this indexer."
          more="Empty uses the global one; 0 sets no ratio, so only the minimum hours count.">
          <OptionalNumber value={indexer.seedRatio} onChange={(seedRatio) => onChange({ ...indexer, seedRatio })} />
        </Field>
        <Field label="Minimum seed hours" help="Replaces the global minimum. A download is never stopped before this long."
          more="After that it stops once its ratio is reached. With the ratio at 0 it stops when the hours are up. Empty uses the global one.">
          <OptionalNumber value={indexer.minSeedHours} step={1} onChange={(minSeedHours) => onChange({ ...indexer, minSeedHours })} />
        </Field>
      </div>
      {!linked && (
        <Field label="API key" group>
          <SecretInput label="API key" value={indexer.apiKey} onChange={(apiKey) => onChange({ ...indexer, apiKey })} />
        </Field>
      )}
      <div className="actions">
        <button className="button small" onClick={run} disabled={test.busy || !indexer.url}>
          <Busy on={test.busy} label="Testing…">
Test
</Busy>
        </button>
        {!linked && (
          <button className="button small danger" onClick={onRemove} aria-label={`Remove indexer ${indexer.name || ''}`.trim()}>
            Remove
          </button>
        )}
        {result?.ok && <span className="ok">Works</span>}
        {result && !result.ok && <span className="error-text">{result.error}</span>}
        {test.error && <span className="error-text">{test.error}</span>}
      </div>
    </div>
  )
}

/** A number that may be left empty, for a setting that then falls back to the global one. */
function OptionalNumber(props: { value: number | null; onChange: (v: number | null) => void; step?: number }) {
  return (
    <input
      type="number"
      min={0}
      step={props.step ?? 0.5}
      value={props.value ?? ''}
      placeholder="Global"
      onChange={(e) => props.onChange(e.target.value === '' ? null : Math.max(0, Number(e.target.value)))}
    />
  )
}
