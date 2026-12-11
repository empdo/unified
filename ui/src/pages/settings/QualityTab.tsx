import { ChevronDown, ChevronUp, X } from 'lucide-react'
import type { Profile, Quality } from '../../api'
import { newRowId, type Form, type Keyed, type Update } from './form'
import { Field, More, NumberInput, Section } from './shared'

const RESOLUTIONS = ['2160p', '1080p', '720p', '576p', '480p']

/** Which releases are taken: the quality profiles and the preferences for all of them. */
export default function QualityTab(props: { form: Form; update: Update<Form>; updateQuality: Update<Quality> }) {
  const { form, update, updateQuality } = props
  return (
    <>
      <Section
        title="Quality profiles"
        hint="Each movie and show has one, chosen when adding it or on its page. The first is the default."
        more="A profile's resolutions are tried in order, so 2160p then 1080p takes 1080p when there is no 2160p."
      >
        {form.profiles.map((p, i) => (
          <ProfileEditor
            key={p.rowId}
            profile={p}
            isDefault={i === 0}
            onChange={(next) => update({ profiles: form.profiles.map((x) => (x.rowId === p.rowId ? next : x)) })}
            onDefault={() => update({ profiles: [p, ...form.profiles.filter((x) => x.rowId !== p.rowId)] })}
            onRemove={
              form.profiles.length > 1
                ? () => update({ profiles: form.profiles.filter((x) => x.rowId !== p.rowId) })
                : undefined
            }
          />
        ))}
        <button
          className="button"
          onClick={() =>
            update({
              profiles: [
                ...form.profiles,
                { id: '', name: '', resolutions: ['1080p'], upgradeUntil: '', upgradeToBluRay: false, upgradeToHDR: false, maxMovieGB: form.profiles[0]?.maxMovieGB ?? 0, maxEpisodeGB: form.profiles[0]?.maxEpisodeGB ?? 0, maxMovieMBPerMinute: 0, maxEpisodeMBPerMinute: 0, rowId: newRowId() },
              ],
            })
          }
        >
          Add profile
        </button>
      </Section>

      <Section title="For every profile" hint="Which releases are preferred, whatever the profile.">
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
        <Field
          label="Preferred release languages"
          help="Two-letter codes, such as sv."
          more="Releases naming one (NORDiC, SWEDiSH, Swesub …) rank just after resolution: they often have subtitles or audio in it."
        >
          <input
            value={form.quality.preferLanguages.join(', ')}
            onChange={(e) =>
              updateQuality({
                preferLanguages: e.target.value
                  .split(/[\s,]+/)
                  .map((l) => l.trim().toLowerCase())
                  .filter(Boolean),
              })
            }
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={form.quality.avoidDubbed}
            onChange={(e) => updateQuality({ avoidDubbed: e.target.checked })}
          />
          Rank dubbed releases last
        </label>
        <Field
          label="Blocked release groups"
          help="Comma-separated. Their releases are never taken."
          more="Add groups known for upscales. Releases tagged as upscaled or regraded are never taken either."
        >
          <input
            value={form.quality.blockedGroups.join(', ')}
            onChange={(e) =>
              updateQuality({
                blockedGroups: e.target.value
                  .split(',')
                  .map((g) => g.trim())
                  .filter(Boolean),
              })
            }
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={form.quality.allowUnverified4K}
            onChange={(e) => updateQuality({ allowUnverified4K: e.target.checked })}
          />
          Take any 2160p release, also without a sign it was made in 4K
        </label>
        <More>A sign is a 4K streaming service or UHD BluRay in the name, or a second group with it.</More>
        <Field label="Min seeders">
          <NumberInput
            value={form.quality.minSeeders}
            step={1}
            onChange={(minSeeders) => updateQuality({ minSeeders: Math.round(minSeeders) })}
          />
        </Field>
      </Section>
    </>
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
            <ChevronUp size={18} aria-hidden="true" />
          </button>
          <button
            type="button"
            className="icon"
            aria-label={`Prefer ${r} less`}
            disabled={i === value.length - 1}
            onClick={() => move(i, 1)}
          >
            <ChevronDown size={18} aria-hidden="true" />
          </button>
          <button
            type="button"
            className="icon"
            aria-label={`Stop accepting ${r}`}
            disabled={value.length === 1}
            onClick={() => onChange(value.filter((x) => x !== r))}
          >
            <X size={18} aria-hidden="true" />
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

/** One quality profile in the settings. */
function ProfileEditor(props: {
  profile: Keyed<Profile>
  isDefault: boolean
  onChange: (p: Keyed<Profile>) => void
  onDefault: () => void
  onRemove?: () => void
}) {
  const { profile: p, isDefault, onChange, onDefault, onRemove } = props
  const set = (change: Partial<Profile>) => onChange({ ...p, ...change })
  return (
    <div className="indexer profile">
      <div className="profile-head">
        <Field label="Name">
          <input value={p.name} onChange={(e) => set({ name: e.target.value })} />
        </Field>
        {isDefault ? (
          <span className="chip">Default</span>
        ) : (
          <button type="button" className="button small" onClick={onDefault}>
            Make default
          </button>
        )}
      </div>
      <Field label="Resolutions" help="Accepted resolutions, most preferred first." group>
        <ResolutionList
          value={p.resolutions}
          onChange={(resolutions) =>
            set({ resolutions, upgradeUntil: resolutions.includes(p.upgradeUntil) ? p.upgradeUntil : '' })
          }
        />
      </Field>
      <div className="field-row">
        <Field label="Max movie size (GB)" help="0 is no limit.">
          <NumberInput value={p.maxMovieGB} onChange={(maxMovieGB) => set({ maxMovieGB })} />
        </Field>
        <Field label="Max episode size (GB)" help="0 is no limit.">
          <NumberInput value={p.maxEpisodeGB} onChange={(maxEpisodeGB) => set({ maxEpisodeGB })} />
        </Field>
      </div>
      <div className="field-row">
        <Field label="Max movie size (MB per minute)" help="0 is no limit.">
          <NumberInput value={p.maxMovieMBPerMinute} onChange={(maxMovieMBPerMinute) => set({ maxMovieMBPerMinute })} />
        </Field>
        <Field label="Max episode size (MB per minute)" help="0 is no limit.">
          <NumberInput
            value={p.maxEpisodeMBPerMinute}
            onChange={(maxEpisodeMBPerMinute) => set({ maxEpisodeMBPerMinute })}
          />
        </Field>
      </div>
      <p className="muted small">The sizes per minute scale with the runtime, so a short episode gets a smaller limit than a long one.</p>
      <More>
        For a season pack the runtimes of its episodes are added. Where the runtime is known they are used instead of
        the sizes in GB above, which still apply when it is not.
      </More>
      <Field
        label="Upgrade until"
        help="After a less preferred resolution was downloaded, keep looking for this one and replace the file when it comes."
      >
        <select value={p.upgradeUntil} onChange={(e) => set({ upgradeUntil: e.target.value })}>
          <option value="">Don't upgrade</option>
          {p.resolutions.map((r) => (
            <option key={r} value={r}>
              {r}
            </option>
          ))}
        </select>
      </Field>
      <label className="check">
        <input type="checkbox" checked={p.upgradeToBluRay} onChange={(e) => set({ upgradeToBluRay: e.target.checked })} />
        Replace a WEB file with a BluRay release of the same resolution
      </label>
      <label className="check">
        <input type="checkbox" checked={p.upgradeToHDR} onChange={(e) => set({ upgradeToHDR: e.target.checked })} />
        Replace a file without HDR with an HDR release of the same resolution
      </label>
      {onRemove && (
        <div className="actions">
          <button type="button" className="button small danger" onClick={onRemove}>
            Remove profile
          </button>
          <span className="small muted">Movies and shows with it get the default one.</span>
        </div>
      )}
    </div>
  )
}
