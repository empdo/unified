import { useState, type FormEvent } from 'react'
import { Check, ChevronLeft } from 'lucide-react'
import { api, type SubtitleResult } from '../api'
import { Busy, Notice, Spinner } from '../components'
import { useConfirm } from '../confirm'
import { useAction, useData, usePageTitle } from '../hooks'
import { useMember } from '../me'
import { href } from '../router'
import { languageName, SubtitleProgress, trackKind, useSubtitleJob } from '../subtitles'

export default function SubtitlesPage({ id }: { id: number }) {
  // Members may add subtitles, not delete them, and have no settings to point to.
  const member = useMember()
  const info = useData(() => api.itemSubtitles(id), [id])
  const action = useAction()
  const confirm = useConfirm()
  const [lang, setLang] = useState<string>()
  const [other, setOther] = useState('')
  const [saved, setSaved] = useState<string[]>([])
  const job = useSubtitleJob(info.data?.mediaId, undefined, info.reload)
  const search = useData(
    () => (lang ? api.searchSubtitles(id, lang) : Promise.resolve(undefined)),
    [id, lang],
  )
  const mediaId = info.data?.mediaId
  const media = useData(() => (mediaId ? api.media(mediaId) : Promise.resolve(undefined)), [mediaId])
  usePageTitle(info.data ? `Subtitles · ${info.data.title}` : 'Subtitles')

  if (info.error && !info.data) return <Notice kind="error">{info.error}</Notice>
  if (!info.data) return <Spinner label="Loading…" />
  const s = info.data
  const ready = s.providers.length > 0 && !s.fileGone

  const remove = async (file: string, language: string) => {
    const ok = await confirm({
      title: `Delete the ${languageName(language)} subtitle?`,
      body: (
        <>
          <code>{file}</code> is deleted. This can't be undone.
        </>
      ),
      confirm: 'Delete subtitle',
      danger: true,
    })
    if (!ok) return
    if (await action.run(() => api.deleteSubtitle(id, file), file)) info.reload()
  }
  const download = async (r: SubtitleResult) => {
    const key = r.provider + r.id
    if (await action.run(() => api.downloadSubtitle(id, r), key)) {
      setSaved((x) => [...x, key])
      info.reload()
    }
  }
  const searchOther = (e: FormEvent) => {
    e.preventDefault()
    const code = other.trim().toLowerCase()
    if (/^[a-z]{2}$/.test(code)) setLang(code)
  }

  return (
    <>
      <div className="page-head">
        <div>
          <a className="back" href={href(`/media/${s.mediaId}`)}>
            <ChevronLeft size={16} aria-hidden="true" />
            Back to {media.data?.title ?? 'the title'}
          </a>
          <h1>Subtitles · {s.title}</h1>
          {!member && (
            <p className="muted">
              <code>{s.file}</code>
            </p>
          )}
        </div>
        {s.missing.length > 0 && (
          <div className="actions">
            <button className="button primary" disabled={action.busy || job.busy || !ready} onClick={() => job.start({ item: id })}>
              <Busy on={job.busy} label="Looking…">
Find missing subtitles
</Busy>
            </button>
          </div>
        )}
      </div>
      {s.fileGone &&
        (member ? (
          <Notice kind="error">The video can't be found where the library keeps it, so subtitles can't be added to it now.</Notice>
        ) : (
          <Notice kind="error">
            The video is no longer at <code>{s.fileGone}</code>. It may have been moved or renamed outside unified. Use
            “Import files already on disk” on the Library page, or download it again.
          </Notice>
        ))}
      {s.providers.length === 0 &&
        (member ? (
          <Notice kind="warn">Finding subtitles isn't set up yet. Ask whoever runs unified to set it up.</Notice>
        ) : (
          <Notice kind="warn">
            No subtitle site is set up. Add an OpenSubtitles.com or Subdl key in{' '}
            <a href={href('/settings/subtitles')}>Settings → Subtitles</a>.
          </Notice>
        ))}
      {!member && s.languages.length === 0 && (
        <Notice>
          No subtitle languages are chosen, so none are looked for by themselves. Choose them in{' '}
          <a href={href('/settings/subtitles')}>Settings → Subtitles</a>.
        </Notice>
      )}
      {action.error && <Notice kind="error">{action.error}</Notice>}

      <section aria-labelledby="has-title">
        <div className="section-head">
          <h2 id="has-title">Subtitles it has</h2>
          {s.missing.length > 0 && (
            <span className="count">Missing: {s.missing.map(languageName).join(', ')}</span>
          )}
        </div>
        {s.tracks.length === 0 ? (
          <p className="subs-none">
            {s.missing.length > 0
              ? `None yet. ${s.missing.map(languageName).join(' and ')} ${s.missing.length === 1 ? 'is' : 'are'} wanted.`
              : 'None yet.'}
          </p>
        ) : (
          <ul className="subs-list">
            {s.tracks.map((t, i) => (
              <li key={t.file ?? `track${i}`} className="subs-row">
                <span className="sub-chip">{(t.language || '?').toUpperCase()}</span>
                <span className="subs-what">
                  <strong>{languageName(t.language)}</strong> <span className="muted small">{trackKind(t)}</span>
                  {!member && t.file && <span className="small muted subs-file"> · {t.file}</span>}
                </span>
                {!member && t.file && (
                  <button className="button small danger" disabled={action.busy} onClick={() => remove(t.file!, t.language)}>
                    <Busy on={action.pending === t.file} label="Deleting…">
                      Delete
                    </Busy>
                  </button>
                )}
              </li>
            ))}
          </ul>
        )}
        <div className="subs-missing">
          <SubtitleProgress job={job.job} message={job.message} error={job.error} />
        </div>
      </section>

      <section aria-labelledby="search-title">
        <div className="section-head">
          <h2 id="search-title">Search the subtitle sites</h2>
        </div>
        <p className="muted small subs-intro">
          Pick a subtitle yourself. One you download replaces a file of the same language and kind.
        </p>
        <div className="subs-langs">
          <div className="pills" role="group" aria-label="Language">
            {s.languages.map((l) => (
              <button key={l} type="button" className="pill" aria-pressed={lang === l} disabled={!ready} onClick={() => setLang(l)}>
                {languageName(l)}
              </button>
            ))}
          </div>
          <form className="subs-other" onSubmit={searchOther}>
            <input
              aria-label="Another language, as a two-letter code"
              placeholder="Other: de"
              maxLength={2}
              value={other}
              disabled={!ready}
              onChange={(e) => setOther(e.target.value)}
            />
            <button className="button small" disabled={!ready || !/^[a-zA-Z]{2}$/.test(other.trim())}>
              Search
            </button>
          </form>
        </div>
        {!ready && !lang && (
          <p className="subs-none">
            {s.fileGone ? 'Searching needs the video, which is missing.' : member ? "Searching isn't set up yet." : 'Searching needs a subtitle site; set one up first.'}
          </p>
        )}
        {lang && search.loading && <Spinner label={`Searching for ${languageName(lang)} subtitles…`} />}
        {search.error && <Notice kind="error">{search.error}</Notice>}
        {search.data?.errors.map((e) => (
          <Notice kind="warn" key={e}>
            {e}
          </Notice>
        ))}
        {search.data && !search.loading && search.data.results.length === 0 && (
          <p className="subs-none">No {languageName(lang!)} subtitles found. Try another language, or look again later.</p>
        )}
        {search.data && search.data.results.length > 0 && (
          <div className="table-wrap">
            <table className="releases release-table subs-results">
              <thead>
                <tr>
                  <th>Subtitle</th>
                  <th className="right">Downloads</th>
                  <th>
                    <span className="visually-hidden">Download</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {search.data.results.map((r) => {
                  const key = r.provider + r.id
                  return (
                    <tr key={key} className={r.score < 0 ? 'rejected' : ''}>
                      <td className="cell-name">
                        <div className="release-name">{r.release || <span className="muted">{member ? 'No name' : 'No release name'}</span>}</div>
                        <div className="chips">
                          {r.hashMatch && <span className="chip chip-good">Made for this file</span>}
                          {r.hearingImpaired && <span className="chip">SDH</span>}
                          {r.forced && <span className="chip">Forced only</span>}
                          {r.score < 0 && !r.forced && <span className="chip">Another episode</span>}
                          <span className="muted small">{r.provider}</span>
                        </div>
                      </td>
                      <td className={r.downloads > 0 ? 'right num cell-downloads' : 'right num cell-downloads none'}>{r.downloads > 0 ? r.downloads.toLocaleString('en-GB') : '–'}</td>
                      <td className="cell-grab">
                        {saved.includes(key) ? (
                          <span className="grabbed-label">
                            <Check size={16} aria-hidden="true" />
                            Saved
                          </span>
                        ) : (
                          <button className="button small" disabled={action.busy} onClick={() => download(r)}>
                            <Busy on={action.pending === key} label="Downloading…">
                              Download
                            </Busy>
                          </button>
                        )}
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </>
  )
}
