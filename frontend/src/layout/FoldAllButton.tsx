import type { LayoutState } from './schema'
import { visibleAllFolded, visiblePanelIds, type LayoutAction } from './reducer'

/**
 * Collapse all, one press from the panels, beside Layout. The dialog and the
 * keys c and e do the same; its words say what the next press will do.
 */
export function FoldAllButton({ state, dispatch }: { state: LayoutState; dispatch: (a: LayoutAction) => void }) {
  const folded = visibleAllFolded(state)
  // With every panel hidden there is nothing to collapse, and a press would do nothing.
  if (visiblePanelIds(state).length === 0) return null
  return (
    <button
      type="button"
      onClick={() => dispatch({ type: folded ? 'unfold-all' : 'fold-all' })}
      className="border px-2 py-1 text-[11px]"
      style={{ borderColor: 'var(--hg-line-strong)', color: 'var(--hg-text)', background: 'var(--hg-surface-raised)' }}
      title={folded ? 'Expand all panels (e)' : 'Collapse all panels (c)'}
    >
      {folded ? 'Expand all' : 'Collapse all'}
    </button>
  )
}
