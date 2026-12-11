import { useCallback, useEffect, useLayoutEffect, useRef, useState, type DependencyList } from 'react'

// The motion system's moving parts in script (see DESIGN.md, Motion, and the
// tokens in styles/tokens.css). Everything here gives way to reduced motion.

export const EASE_OUT = 'cubic-bezier(0.23, 1, 0.32, 1)'
export const EASE_IN_OUT = 'cubic-bezier(0.77, 0, 0.175, 1)'

export const reducedMotion = () => typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches

/**
 * How long a view counts as just opened. Its pieces come in during this time
 * (data-enter in base.css); after it, the data that polls in every few
 * seconds changes in place, without coming in again.
 */
const ENTER_WINDOW = 1200
const FIRST = Symbol('first')

/**
 * True for a moment after the view first shows its content, and again each
 * time key changes. Put it on the view as data-enter={entering || undefined}.
 */
export function useEntrance(key: unknown = true): boolean {
  const last = useRef<unknown>(FIRST)
  const start = useRef(0)
  const [, tick] = useState(0)
  if (!Object.is(last.current, key)) {
    last.current = key
    start.current = performance.now()
  }
  const on = !!key && performance.now() - start.current < ENTER_WINDOW
  useEffect(() => {
    if (!on) return
    const t = setTimeout(() => tick((n) => n + 1), ENTER_WINDOW - (performance.now() - start.current) + 20)
    return () => clearTimeout(t)
  }, [on, key])
  return on
}

/**
 * True when present became true after the first render: something that
 * appeared while in view, not with the page. It stays true, so the class it
 * sets doesn't come and go.
 */
export function useAppeared(present: boolean): boolean {
  const mounted = useRef(false)
  const appeared = useRef(false)
  if (mounted.current && present && !appeared.current) appeared.current = true
  if (!present) appeared.current = false
  useEffect(() => {
    mounted.current = true
  }, [])
  return appeared.current
}

/** Runs fn after value changes from what it was (not on the first render). */
export function useOnChange<T>(value: T, fn: (value: T, previous: T) => void) {
  const prev = useRef(value)
  const fnRef = useRef(fn)
  fnRef.current = fn
  useEffect(() => {
    if (Object.is(prev.current, value)) return
    const was = prev.current
    prev.current = value
    fnRef.current(value, was)
  }, [value])
}

/** The delay of the nth item of a group coming in: gaps that shrink (45, 40, 35… ms), so the group reads as one wave, capped. */
export function staggerMs(i: number, cap = 12): number {
  const n = Math.min(i, cap)
  return Math.round(300 * (1 - Math.pow(0.85, n)))
}

/**
 * A number that counts to its new value when it changes (not when it first
 * shows), in the same tabular figures, so nothing beside it moves more than
 * the final value would move it. Screen readers get the final value only.
 */
export function CountUp({ value, format = (n) => n.toLocaleString('en-GB') }: { value: number; format?: (n: number) => string }) {
  const shown = useRef<HTMLSpanElement>(null)
  const from = useRef(value)
  const frame = useRef(0)
  const fmt = useRef(format)
  fmt.current = format

  useLayoutEffect(() => {
    const el = shown.current
    if (!el) return
    const start = from.current
    cancelAnimationFrame(frame.current)
    if (start === value || reducedMotion() || document.hidden) {
      from.current = value
      el.textContent = fmt.current(value)
      return
    }
    const t0 = performance.now()
    const duration = Math.min(700, 300 + Math.abs(value - start) * 25)
    let last = ''
    const step = (now: number) => {
      const t = Math.min(1, (now - t0) / duration)
      const eased = 1 - Math.pow(1 - t, 3)
      const n = Math.round(start + (value - start) * eased)
      from.current = n
      const text = fmt.current(n)
      // Only touch the DOM when the figure changes.
      if (text !== last) el.textContent = last = text
      if (t < 1) frame.current = requestAnimationFrame(step)
    }
    frame.current = requestAnimationFrame(step)
    return () => cancelAnimationFrame(frame.current)
  }, [value])

  // Positioned, so the hidden figure is placed inside it: in a row that
  // scrolls sideways (the phone's filter pills) it scrolls and clips with
  // the row instead of widening the page.
  return (
    <span className="countup">
      <span ref={shown} aria-hidden="true" />
      <span className="visually-hidden">{format(value)}</span>
    </span>
  )
}

/**
 * Cards that change places when a filter or the sort changes glide to their
 * new place, and those that join the grid come in, a few at a time. Call
 * capture() just before the change; give each child data-flip="its key".
 * Only what is on screen moves.
 */
export function useFlip<T extends HTMLElement>(deps: DependencyList) {
  const ref = useRef<T>(null)
  const before = useRef<Map<string, DOMRect> | null>(null)

  const capture = useCallback(() => {
    const el = ref.current
    if (!el) return
    const rects = new Map<string, DOMRect>()
    for (const c of Array.from(el.children) as HTMLElement[]) {
      if (c.dataset.flip) rects.set(c.dataset.flip, c.getBoundingClientRect())
    }
    before.current = rects
  }, [])

  useLayoutEffect(() => {
    const prev = before.current
    before.current = null
    const el = ref.current
    if (!prev || !el) return
    const reduce = reducedMotion()
    let joining = 0
    for (const c of Array.from(el.children) as HTMLElement[]) {
      const key = c.dataset.flip
      if (!key) continue
      // Stop a glide still under way; the rect taken already has it in.
      for (const a of c.getAnimations()) if (a.id === 'flip') a.cancel()
      const now = c.getBoundingClientRect()
      if (now.bottom < -40 || now.top > innerHeight + 40) continue
      const was = prev.get(key)
      let a: Animation
      if (was) {
        const dx = was.left - now.left
        const dy = was.top - now.top
        if (reduce || (Math.abs(dx) < 1 && Math.abs(dy) < 1)) continue
        a = c.animate([{ transform: `translate(${dx}px, ${dy}px)` }, { transform: 'none' }], { duration: 380, easing: EASE_IN_OUT })
      } else {
        a = c.animate(
          reduce ? [{ opacity: 0 }, { opacity: 1 }] : [{ opacity: 0, transform: 'translateY(8px) scale(0.97)' }, { opacity: 1, transform: 'none' }],
          { duration: reduce ? 150 : 300, delay: reduce ? 0 : 60 + staggerMs(joining++, 8), easing: EASE_OUT, fill: 'backwards' },
        )
      }
      a.id = 'flip'
    }
  }, deps)

  return { ref, capture }
}

/**
 * A red underline that slides to the chosen item of a row (aria-pressed or
 * aria-current), like the tab mark. The row holds a <span className="slide-marker" />
 * and is positioned; the first placement doesn't slide.
 */
export function useSlidingUnderline<T extends HTMLElement>(current: unknown) {
  const row = useRef<T>(null)
  const placed = useRef(false)
  useLayoutEffect(() => {
    const el = row.current
    const marker = el?.querySelector<HTMLElement>('.slide-marker')
    if (!el || !marker) return
    const place = (slide: boolean) => {
      const item = el.querySelector<HTMLElement>('[aria-pressed="true"], [aria-current="page"]')
      if (!item) {
        marker.style.opacity = '0'
        return
      }
      if (!slide) marker.style.transition = 'none'
      marker.style.transform = `translateX(${item.offsetLeft}px) scaleX(${item.offsetWidth / 100})`
      marker.style.top = `${item.offsetTop + item.offsetHeight - 2}px`
      marker.style.opacity = '1'
      if (!slide) {
        void marker.offsetWidth
        marker.style.transition = ''
      }
    }
    place(placed.current && !reducedMotion())
    placed.current = true
    let first = true
    const ro = new ResizeObserver(() => {
      if (!first) place(false)
      first = false
    })
    ro.observe(el)
    return () => ro.disconnect()
  }, [current])
  return row
}
