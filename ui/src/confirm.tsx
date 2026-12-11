import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react'

export interface ConfirmOptions {
  /** The question, naming what happens: "Delete 12 files of Dexter?" */
  title: string
  /** What it costs and whether it can be undone. */
  body?: ReactNode
  /** The button that goes ahead, naming the action: "Delete files". */
  confirm: string
  cancel?: string
  /** It destroys something: the button is red. */
  danger?: boolean
}

type Ask = (options: ConfirmOptions) => Promise<boolean>

// Without a provider (tests, or a page rendered alone) the browser's own dialog asks.
const ConfirmContext = createContext<Ask>(async (o) => window.confirm(o.title))

/**
 * Asks before anything that can't be undone, in the app's own dialog:
 *   const confirm = useConfirm()
 *   if (!(await confirm({ title: 'Delete…?', confirm: 'Delete', danger: true }))) return
 * Escape, the backdrop and Cancel all say no, and Cancel has the focus.
 */
export const useConfirm = () => useContext(ConfirmContext)

export function ConfirmProvider({ children }: { children: ReactNode }) {
  const [request, setRequest] = useState<{ options: ConfirmOptions; resolve: (ok: boolean) => void }>()
  const dialog = useRef<HTMLDialogElement>(null)

  const ask = useCallback<Ask>((options) => new Promise((resolve) => setRequest({ options, resolve })), [])

  useEffect(() => {
    if (request && !dialog.current?.open) dialog.current?.showModal()
  }, [request])

  const answer = (ok: boolean) => {
    request?.resolve(ok)
    dialog.current?.close()
    setRequest(undefined)
  }

  const o = request?.options
  return (
    <ConfirmContext.Provider value={ask}>
      {children}
      {o && (
        <dialog
          ref={dialog}
          className="confirm"
          aria-labelledby="confirm-title"
          onCancel={(e) => {
            e.preventDefault()
            answer(false)
          }}
          onClick={(e) => {
            if (e.target === e.currentTarget) answer(false)
          }}
        >
          <form
            onSubmit={(e) => {
              e.preventDefault()
              answer(true)
            }}
          >
            <h2 id="confirm-title">{o.title}</h2>
            {o.body && <p>{o.body}</p>}
            <div className="actions">
              <button type="button" className="button" autoFocus onClick={() => answer(false)}>
                {o.cancel ?? 'Cancel'}
              </button>
              <button type="submit" className={`button ${o.danger ? 'danger solid' : 'ink'}`}>
                {o.confirm}
              </button>
            </div>
          </form>
        </dialog>
      )}
    </ConfirmContext.Provider>
  )
}
