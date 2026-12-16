import type { Transfer } from '../../api'
import { whole, type Form, type Update } from './form'
import { Field, NumberInput, Section } from './shared'

/** What happens to downloads: seeding, speed limits and free space. */
export default function DownloadsTab(props: { form: Form; update: Update<Form>; updateTransfer: Update<Transfer> }) {
  const { form, update, updateTransfer } = props
  return (
    <>
      <Section title="Seeding" hint="Finished downloads keep seeding after they are imported.">
        <Field
          label="Seed ratio"
          help="Stop seeding once a download has uploaded this many times its size. 0 seeds until unified stops."
        >
          <NumberInput value={form.seedRatio} onChange={(seedRatio) => update({ seedRatio })} />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={form.seedWhileInLibrary}
            onChange={(e) => update({ seedWhileInLibrary: e.target.checked })}
          />
          Seed without limit while the files are hardlinked into the library
        </label>
        <Field
          label="Seed days"
          help="Also stop seeding after this many days. 0 sets no limit."
        >
          <NumberInput value={form.seedDays} onChange={(seedDays) => update({ seedDays })} />
        </Field>
        <Field
          label="Minimum seed hours"
          help="Never stop seeding, by ratio or days, before this many hours. 0 sets no minimum."
        >
          <NumberInput value={form.minSeedHours} onChange={(minSeedHours) => update({ minSeedHours })} />
        </Field>
      </Section>

      <Section
        title="Speed and connections"
        hint="Limits for all torrents together; 0 is no limit."
        more="A full upload is what slows the rest of the network down, so an upload limit a bit below your connection's upload speed helps most."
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

      <Section title="Free space" hint="Free space where downloads go is checked before anything new is downloaded.">
        <Field
          label="Keep free (GB)"
          help="Releases that would leave less than this free are not grabbed. 0 turns the check off."
        >
          <NumberInput value={form.minFreeGB} step={5} onChange={(minFreeGB) => update({ minFreeGB })} />
        </Field>
        <Field
          label="Download folder limit (GB)"
          help="For downloads on their own disk, such as an SSD with the library on an HDD. 0 is no limit."
          more="Finished downloads are copied to the library, seed from the download folder, and their copy there is deleted when they stop seeding. Room for new downloads is made by stopping seeding early, the most uploaded first."
        >
          <NumberInput
            value={form.downloadFolder.maxGB}
            step={50}
            onChange={(maxGB) => update({ downloadFolder: { ...form.downloadFolder, maxGB } })}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={form.downloadFolder.wait}
            onChange={(e) => update({ downloadFolder: { ...form.downloadFolder, wait: e.target.checked } })}
          />
          When it is full, let new downloads wait instead of stopping seeding early (for private trackers with ratio rules)
        </label>
      </Section>
    </>
  )
}
