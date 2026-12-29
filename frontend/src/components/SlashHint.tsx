import { shortcutsOn } from '../lib/shortcuts'

/**
 * The "/" beside a search box: a label for the key (lib/shortcuts.ts), not a
 * control. Put it in a `relative` label, after an input with room at its end.
 * It is not drawn when shortcuts are off, since the key then does nothing.
 */
export function SlashHint() {
  if (!shortcutsOn()) return null
  return (
    <kbd
      aria-hidden="true"
      className="pointer-events-none absolute right-2 top-1/2 -translate-y-1/2 border px-1 text-[10.5px] font-mono leading-4"
      style={{ borderColor: 'var(--hg-line)', background: 'var(--hg-surface-raised)', color: 'var(--hg-text-muted)' }}
    >
      /
    </kbd>
  )
}
