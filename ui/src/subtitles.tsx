import type { SubtitleTrack, Subtitles } from './api'

const names = (() => {
  try {
    return new Intl.DisplayNames(['en'], { type: 'language' })
  } catch {
    return undefined
  }
})()

/** "Swedish" for "sv"; the code itself when the browser can't name it. */
export function languageName(code: string) {
  if (!code) return 'Unknown language'
  try {
    return names?.of(code) ?? code.toUpperCase()
  } catch {
    return code.toUpperCase()
  }
}

/** How a subtitle is kept, and its tags: "file · SDH". */
export function trackKind(t: SubtitleTrack) {
  return [t.file ? 'file' : 'inside the video', t.hearingImpaired && 'SDH', t.forced && 'forced only']
    .filter(Boolean)
    .join(' · ')
}

/** One chip per language: the ones it has, then the wanted ones it lacks. */
export function SubtitleChips({ subtitles }: { subtitles?: Subtitles }) {
  if (!subtitles) return null
  const have = new Map<string, SubtitleTrack[]>()
  for (const t of subtitles.tracks) {
    if (!t.language || t.forced) continue
    have.set(t.language, [...(have.get(t.language) ?? []), t])
  }
  if (have.size === 0 && subtitles.missing.length === 0) return null
  return (
    <span className="sub-chips" aria-label="Subtitles">
      {[...have].map(([lang, tracks]) => {
        const inside = tracks.every((t) => !t.file)
        return (
          <span
            key={lang}
            className={inside ? 'sub-chip inside' : 'sub-chip'}
            title={`${languageName(lang)}: ${tracks.map(trackKind).join(', ')}`}
          >
            {lang.toUpperCase()}
          </span>
        )
      })}
      {subtitles.missing.map((lang) => (
        <span key={lang} className="sub-chip missing" title={`No ${languageName(lang)} subtitle yet`}>
          {lang.toUpperCase()}
        </span>
      ))}
    </span>
  )
}
