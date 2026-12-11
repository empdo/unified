import { useCallback, useEffect, useRef, useState } from 'react'

export interface Data<T> {
  data: T | undefined
  error: string | undefined
  loading: boolean
  reload: () => void
}

export interface DataOptions {
  /**
   * When deps change, keep the data of the last load on show until the new
   * data arrives, with loading set. Only for deps that are a page or a
   * filter of the same list: with deps that name another thing, the old data
   * would be shown as that thing's.
   */
  keep?: boolean
}

/**
 * Loads data when deps change, and again every pollMs if given. Results of
 * superseded loads are dropped. Polling stops while the tab is hidden and
 * loads once when it is shown again, and a tick is skipped while the last
 * load still runs; reload() always loads.
 */
export function useData<T>(load: () => Promise<T>, deps: unknown[], pollMs?: number, options: DataOptions = {}): Data<T> {
  const [data, setData] = useState<T>()
  const [error, setError] = useState<string>()
  const [loading, setLoading] = useState(true)
  const generation = useRef(0)
  const inFlight = useRef(false)
  const loadRef = useRef(load)
  loadRef.current = load

  const reload = useCallback(() => {
    const gen = ++generation.current
    inFlight.current = true
    loadRef.current().then(
      (d) => {
        if (gen !== generation.current) return
        inFlight.current = false
        setData(d)
        setError(undefined)
        setLoading(false)
      },
      (e: Error) => {
        if (gen !== generation.current) return
        inFlight.current = false
        setError(e.message)
        setLoading(false)
      },
    )
  }, [])

  useEffect(() => {
    setLoading(true)
    if (!options.keep) setData(undefined)
    reload()
    if (!pollMs) return
    let timer: ReturnType<typeof setInterval> | undefined
    const start = () => {
      timer = setInterval(() => {
        if (!inFlight.current) reload()
      }, pollMs)
    }
    // What changed while the tab was hidden shows at once when it returns.
    const onVisibility = () => {
      clearInterval(timer)
      if (document.hidden) return
      reload()
      start()
    }
    if (!document.hidden) start()
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      clearInterval(timer)
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [...deps, pollMs])

  return { data, error, loading, reload }
}

/**
 * Runs an action, tracking whether it is busy and its last error. Name the
 * action with key when several buttons share it, so pending tells which one
 * is running.
 */
export function useAction() {
  const [pending, setPending] = useState<string>()
  const [error, setError] = useState<string>()
  const run = useCallback(async (action: () => Promise<unknown>, key = '') => {
    setPending(key)
    setError(undefined)
    try {
      await action()
      return true
    } catch (e) {
      setError((e as Error).message)
      return false
    } finally {
      setPending(undefined)
    }
  }, [])
  return { busy: pending !== undefined, pending, error, run }
}

/**
 * False on the first render, true from just after it. A list marked with it
 * (data-settled) animates rows that arrive later, not the rows it opened with.
 */
export function useSettled() {
  const [settled, setSettled] = useState(false)
  useEffect(() => {
    const frame = requestAnimationFrame(() => setSettled(true))
    return () => cancelAnimationFrame(frame)
  }, [])
  return settled
}

/** Names the browser tab after the page: "Dexter · unified". */
export function usePageTitle(title: string | undefined) {
  useEffect(() => {
    document.title = title ? `${title} · unified` : 'unified'
  }, [title])
}
