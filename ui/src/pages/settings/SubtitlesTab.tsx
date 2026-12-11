import type { Form, Update } from './form'
import { Field, SecretInput, Section } from './shared'

/** Which subtitle languages are looked for, and the sites they come from. */
export default function SubtitlesTab({ form, updateSubs }: { form: Form; updateSubs: Update<Form['subtitles']> }) {
  return (
    <>
      <Section
        title="Subtitles"
        hint="Subtitles for what is in your library: looked for right after each import, and again every day while missing."
        more="Subtitles inside a video file count."
      >
        <Field label="Languages" help="Two-letter codes, most wanted first: sv, en. Empty looks for none.">
          <input value={form.subtitles.languages} onChange={(e) => updateSubs({ languages: e.target.value })} />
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
    </>
  )
}
