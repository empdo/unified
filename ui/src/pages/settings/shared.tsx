import { useState, type ReactNode } from 'react'

// The building blocks every settings tab is made of.

export function Section(props: { title: string; hint?: ReactNode; more?: ReactNode; children: ReactNode }) {
  const { title, hint, more, children } = props
  return (
    <section className="panel">
      <h2>{title}</h2>
      {hint && <p className="muted small">{hint}</p>}
      {more && <More>{more}</More>}
      {children}
    </section>
  )
}

/** The rest of an explanation, behind one line that says what it is. */
export function More({ children }: { children: ReactNode }) {
  return (
    <details className="more">
      <summary>How this works</summary>
      <div className="small muted">{children}</div>
    </details>
  )
}

/** A labelled control. Use group for several controls, since a <label>
 * forwards clicks on its text to the first control inside it. */
export function Field(props: { label: string; help?: ReactNode; more?: ReactNode; group?: boolean; children: ReactNode }) {
  const { label, help, more, group, children } = props
  const body = (
    <>
      <span className="field-label">{label}</span>
      {children}
      {help && <span className="muted small">{help}</span>}
    </>
  )
  // The explanation stays outside the <label>, which would pass clicks on it to the control.
  const extra = more && <More>{more}</More>
  if (group)
    return (
      <div className="field" role="group" aria-label={label}>
        {body}
        {extra}
      </div>
    )
  if (extra)
    return (
      <div className="field">
        <label className="field">{body}</label>
        {extra}
      </div>
    )
  return <label className="field">{body}</label>
}

export function SecretInput(props: { label: string; value: string; onChange: (v: string) => void }) {
  const { label, value, onChange } = props
  const [shown, setShown] = useState(false)
  return (
    <span className="secret">
      <input
        type={shown ? 'text' : 'password'}
        aria-label={label}
        value={value}
        // A key, not this site's password: browsers and password managers
        // should neither fill it in nor offer to save it.
        autoComplete="new-password"
        data-1p-ignore=""
        data-lpignore="true"
        data-bwignore=""
        spellCheck={false}
        onChange={(e) => onChange(e.target.value)}
      />
      <button type="button" className="button small" onClick={() => setShown(!shown)}>
        {shown ? 'Hide' : 'Show'}
      </button>
    </span>
  )
}

export function NumberInput({ value, onChange, step = 0.5 }: { value: number; onChange: (v: number) => void; step?: number }) {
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
