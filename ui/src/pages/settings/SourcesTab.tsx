import { useState } from 'react'
import { api, type Indexer } from '../../api'
import { Busy } from '../../components'
import { useAction } from '../../hooks'
import { newRowId, unkeyRows, type Form, type Keyed, type Update } from './form'
import { Field, NumberInput, SecretInput, Section } from './shared'

/** Where releases and metadata come from: the indexers and the TMDB and Trakt keys. */
export default function SourcesTab({ form, update }: { form: Form; update: Update<Form> }) {
  return (
    <>
      <Section title="Indexers" hint="Torznab indexers, for example one per site in Prowlarr: http://host:9696/<id>/api">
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
          onClick={() => update({ indexers: [...form.indexers, { name: '', url: '', apiKey: '', timeoutSeconds: 0, seedRatio: null, minSeedHours: null, rowId: newRowId() }] })}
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

function IndexerRow(props: { indexer: Keyed<Indexer>; onChange: (ix: Keyed<Indexer>) => void; onRemove: () => void }) {
  const { indexer, onChange, onRemove } = props
  const test = useAction()
  const [result, setResult] = useState<{ ok: boolean; error?: string }>()
  const run = () => {
    setResult(undefined)
    test.run(async () => setResult(await api.testIndexer(unkeyRows([indexer])[0])))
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
      <Field label="Timeout (seconds)" help="How long to wait for an answer. 0 is the default, 90 seconds."
        more="That is enough for sites behind FlareSolverr, whose first search can take a minute.">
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
      <Field label="API key" group>
        <SecretInput label="API key" value={indexer.apiKey} onChange={(apiKey) => onChange({ ...indexer, apiKey })} />
      </Field>
      <div className="actions">
        <button className="button small" onClick={run} disabled={test.busy || !indexer.url}>
          <Busy on={test.busy} label="Testing…">
Test
</Busy>
        </button>
        <button className="button small danger" onClick={onRemove} aria-label={`Remove indexer ${indexer.name || ''}`.trim()}>
          Remove
        </button>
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
