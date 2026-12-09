import { useState, type FormEvent } from 'react'
import { api, type SubtitleResult } from '../api'
import { Busy, Notice, Spinner } from '../components'
import { useAction, useData } from '../hooks'
import { href } from '../router'
import { languageName, trackKind } from '../subtitles'

export default function SubtitlesPage({ id }: { id: number }) {
  const info = useData(() => api.itemSubtitles(id), [id])
  const action = useAction()
  const [found, setFound] = useState<string>()
  const [lang, setLang] = useState<string>()
  const [other, setOther] = useState('')
  const [saved, setSaved] = useState<string[]>([])
  const search = useData(
    () => (lang ? api.searchSubtitles(id, lang) : Promise.resolve(undefined)),
    [id, lang],
  )

  if (info.error && !info.data) return <Notice kind="error">{info.error}</Notice>
  if (!info.data) return <Spinner label="Loading…" />
  const s = info.data
  const ready = s.providers.length > 0 && !s.fileGone

  const findMissing = async () => {
    setFound(undefined)
    const out: { r?: { found: string[]; missing: string[] } } = {}
    const ok = await action.run(async () => {
      out.r = await api.findSubtitles(id)
    }, 'find')
    const r = out.r
    if (ok && r) {
      setFound(
        r.found.length
          ? `Found ${r.found.map(languageName).join(' and ')}.`
          : `Found nothing for ${r.missing.map(languageName).join(' or ')}. Unified looks again every day.`,
      )
      info.reload()
    }
  }
  const remove = async (file: string) => {
    if (!confirm(`Delete ${file}?`)) return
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
      <p>
        <a className="back" href={href(`/media/${s.mediaId}`)}>
          ← Back
        </a>
      </p>
      <div className="page-head">
        <h1>Subtitles for {s.title}</h1>
      </div>
      <p className="muted small">
        <code>{s.file}</code>
      </p>
      {s.fileGone && (
        <Notice kind="error">
          The video is no longer at <code>{s.fileGone}</code>. It may have been moved or renamed outside unified. Use
          “Find files already on disk” on the Library page, or download it again.
        </Notice>
      )}
      {!ready && (
        <Notice kind="warn">
          No subtitle site is set up. Add an OpenSubtitles.com or Subdl key in <a href={href('/settings')}>Settings</a>.
        </Notice>
      )}
      {s.languages.length === 0 && (
        <Notice>
          No subtitle languages are chosen, so none are looked for by themselves. Choose them in{' '}
          <a href={href('/settings')}>Settings</a>.
        </Notice>
      )}
      {action.error && <Notice kind="error">{action.error}</Notice>}
      {found && <Notice>{found}</Notice>}

      <section className="subs-section">
        <h2>Has</h2>
        {s.tracks.length === 0 ? (
          <p className="muted">No subtitles yet.</p>
        ) : (
          <ul className="subs-list">
            {s.tracks.map((t, i) => (
              <li key={t.file ?? `track${i}`} className="subs-row">
                <span className="sub-chip">{(t.language || '?').toUpperCase()}</span>
                <span className="subs-what">
                  <strong>{languageName(t.language)}</strong> <span className="muted small">{trackKind(t)}</span>
                  {t.file && <div className="small muted subs-file">{t.file}</div>}
                </span>
                {t.file && (
                  <button className="button small danger" disabled={action.busy} onClick={() => remove(t.file!)}>
                    <Busy on={action.pending === t.file} label="Deleting…">
                      Delete
                    </Busy>
                  </button>
                )}
              </li>
            ))}
          </ul>
        )}
        {s.missing.length > 0 && (
          <div className="subs-missing">
            <p>
              Missing: <strong>{s.missing.map(languageName).join(', ')}</strong>
            </p>
            <button className="button primary" disabled={action.busy || !ready} onClick={findMissing}>
              <Busy on={action.pending === 'find'} label="Looking…">
                Find missing
              </Busy>
            </button>
          </div>
        )}
      </section>

      <section className="subs-section">
        <h2>Search</h2>
        <p className="muted small">
          Pick a subtitle yourself. One you download replaces a file of the same language and kind.
        </p>
        <div className="subs-langs">
          {s.languages.map((l) => (
            <button
              key={l}
              type="button"
              className="pill"
              aria-pressed={lang === l}
              aria-selected={lang === l}
              disabled={!ready}
              onClick={() => setLang(l)}
            >
              {languageName(l)}
            </button>
          ))}
          <form className="subs-other" onSubmit={searchOther}>
            <input
              aria-label="Another language, as a two-letter code"
              placeholder="Other: de"
              maxLength={2}
              value={other}
              onChange={(e) => setOther(e.target.value)}
            />
            <button className="button small" disabled={!ready || !/^[a-zA-Z]{2}$/.test(other.trim())}>
              Search
            </button>
          </form>
        </div>
        {lang && search.loading && <Spinner label={`Searching for ${languageName(lang)} subtitles…`} />}
        {search.error && <Notice kind="error">{search.error}</Notice>}
        {search.data?.errors.map((e) => (
          <Notice kind="warn" key={e}>
            {e}
          </Notice>
        ))}
        {search.data && !search.loading && search.data.results.length === 0 && (
          <p className="muted">No {languageName(lang!)} subtitles found.</p>
        )}
        {search.data && search.data.results.length > 0 && (
          <div className="table-wrap">
            <table className="releases">
              <thead>
                <tr>
                  <th>Subtitle</th>
                  <th className="right">Downloads</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {search.data.results.map((r) => {
                  const key = r.provider + r.id
                  return (
                    <tr key={key} className={r.score < 0 ? 'rejected' : ''}>
                      <td>
                        <div className="release-name">{r.release || <span className="muted">No release name</span>}</div>
                        <div className="chips">
                          {r.hashMatch && <span className="chip chip-good">Made for this file</span>}
                          {r.hearingImpaired && <span className="chip">SDH</span>}
                          {r.forced && <span className="chip">Forced only</span>}
                          {r.score < 0 && !r.forced && <span className="chip">Another episode</span>}
                          <span className="muted small">{r.provider}</span>
                        </div>
                      </td>
                      <td className="right">{r.downloads > 0 ? r.downloads.toLocaleString() : '–'}</td>
                      <td>
                        {saved.includes(key) ? (
                          <span className="grabbed-label">✓ Saved</span>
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
