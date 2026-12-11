import { useState } from 'react'
import { api, type Settings } from '../../api'
import { Busy } from '../../components'
import { useAction } from '../../hooks'
import type { Form, Update } from './form'
import { Field, More, Section } from './shared'

/** Messages about what happens, and the command and URL told about each import. */
export default function NotificationsTab(props: { form: Form; update: Update<Form>; settings: Settings }) {
  const { form, update, settings } = props
  return (
    <>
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
        title="After import"
        hint="Lets other tools act on each new file, for instance by setting its default audio and subtitle tracks."
      >
        <Field
          label="Command"
          help="Run for each imported file. It can only be set in the config file."
          more="It runs with /bin/sh -c and with unified's rights, so it can only be set as on_import_command in the config file."
          group
        >
          <input type="text" value={settings.onImportCommand ?? ''} readOnly placeholder="Not set" />
        </Field>
        <Field
          label="URL"
          help="Gets a POST with the same data as JSON (camelCase keys) for each imported file. Empty sends none."
          group
        >
          <input type="url" value={form.onImportUrl} onChange={(e) => update({ onImportUrl: e.target.value })} placeholder="https://example.com/hook" />
        </Field>
        <More>
          The command gets UNIFIED_EVENT (import or upgrade), UNIFIED_PATH, UNIFIED_PREVIOUS_PATH, UNIFIED_MEDIA_TYPE,
          UNIFIED_TITLE, UNIFIED_YEAR, UNIFIED_TMDB_ID, UNIFIED_SEASON, UNIFIED_EPISODE, UNIFIED_TVDB_SEASON,
          UNIFIED_TVDB_EPISODE, UNIFIED_EPISODE_TITLE, UNIFIED_RELEASE, UNIFIED_ORIGINAL_LANGUAGE and UNIFIED_PROFILE.
        </More>
      </Section>
    </>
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
          <Busy on={test.busy} label="Sending…">
Send test
</Busy>
        </button>
      </span>
      {result?.ok && <span className="ok">Sent</span>}
      {result && !result.ok && <span className="error-text">{result.error}</span>}
      {test.error && <span className="error-text">{test.error}</span>}
    </>
  )
}
