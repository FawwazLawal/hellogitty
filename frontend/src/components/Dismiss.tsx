import { useEffect, useRef, type ReactNode, type RefObject } from 'react'
import { X } from 'lucide-react'
import { useWorkMark, workKey, type DismissControl } from '../data/work'

type Item = { repo: string; number: number; title: string }

/**
 * Dismiss for a list of your work: the button on each row, and one line under
 * the list that says what was set aside, with Undo, or why it could not be.
 *
 * `list` goes on a focusable box around the rows. The row that leaves takes
 * its button with it, so the keyboard moves there instead of to the top of the
 * page; a refresh nobody pressed for never moves it.
 */
export function useDismiss(control: DismissControl | undefined, rows: readonly { repo: string; number: number }[]): {
  list: RefObject<HTMLDivElement | null>
  button: (item: Item) => ReactNode
  note: ReactNode
} {
  const dismiss = useWorkMark(control?.token, 'dismiss')
  const undo = useWorkMark(control?.token, 'restore')
  const list = useRef<HTMLDivElement>(null)
  const pressed = useRef<'row' | 'undo' | null>(null)
  const settle = (what: 'row' | 'undo') => {
    if (pressed.current !== what) return
    pressed.current = null
    if (document.activeElement === document.body) list.current?.focus({ preventScroll: true })
  }
  const shown = rows.map(workKey).join(' ')
  useEffect(() => settle('row'), [shown])
  // Undo goes a moment after its row is back.
  useEffect(() => { if (undo.isSuccess) settle('undo') }, [undo.isSuccess])
  useEffect(() => { if (dismiss.isError || undo.isError) pressed.current = null }, [dismiss.isError, undo.isError])

  const last = dismiss.variables as Item | undefined
  const busy = dismiss.isPending || undo.isPending
  const error = undo.error ?? dismiss.error
  return {
    list,
    button: (item) => control && (
      <button
        type="button"
        title="Dismiss: take it off the dashboard. It stays on Your work, under Dismissed."
        // Not `disabled`: that would drop the keyboard while the request is out.
        aria-disabled={!control.token || busy || undefined}
        onClick={() => {
          if (!control.token || busy) return
          pressed.current = 'row'
          undo.reset()
          dismiss.mutate(item)
        }}
        className="-my-0.5 flex h-6 w-6 shrink-0 items-center justify-center aria-disabled:opacity-50"
        style={{ color: 'var(--hg-text-muted)' }}
      >
        <X size={13} aria-hidden="true" />
        <span className="sr-only">Dismiss {item.repo}#{item.number} {item.title}</span>
      </button>
    ),
    note: control && (
      <div role="status" className="text-[11px]" style={{ color: 'var(--hg-text-muted)' }}>
        {error ? (
          <p className="mt-2" style={{ color: 'var(--hg-danger)' }}>{error.message}</p>
        ) : dismiss.isSuccess && last && !undo.isSuccess ? (
          <p className="mt-2">
            Dismissed <span className="font-mono">{workKey(last)}</span>.{' '}
            <button
              type="button"
              aria-disabled={busy || undefined}
              onClick={() => { if (!busy) { pressed.current = 'undo'; undo.mutate(last) } }}
              className="underline underline-offset-2"
              style={{ color: 'var(--hg-text)' }}
            >
              Undo<span className="sr-only"> dismissing {workKey(last)}</span>
            </button>
          </p>
        ) : null}
      </div>
    ),
  }
}
