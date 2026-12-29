import { useEffect, useMemo, useState } from 'react'
import { chooseLayout, layoutChoices } from '../layout/choice'
import { STORAGE_KEYS, readLayout, resolveLayout, writeLayout, type LayoutState, type PresetName } from '../layout/schema'
import { readUserPresets } from '../layout/userPresets'
import { browserStorage, setShortcutsOn, shortcutsOn } from '../lib/shortcuts'

/**
 * Settings' two dashboard preferences: which layout, and whether one-key
 * shortcuts work. Both are kept in this browser, and both write what the
 * dashboard itself reads, so there is no second copy to drift from.
 */
export function LayoutPresetSelect({ configDefault, storage = browserStorage() }: {
  /** The operator's starting layout, from the settings document. */
  configDefault: string | null | undefined
  storage?: Storage | null
}) {
  // Bumped when this page writes, and when it comes back from the page cache: the dashboard may have saved meanwhile.
  const [seen, setSeen] = useState(0)
  const [failed, setFailed] = useState(false)
  useEffect(() => {
    const onShow = (e: PageTransitionEvent) => { if (e.persisted) setSeen((n) => n + 1) }
    window.addEventListener('pageshow', onShow)
    return () => window.removeEventListener('pageshow', onShow)
  }, [])

  const { state, userPresets } = useMemo((): { state: LayoutState; userPresets: ReturnType<typeof userPresetsOf> } => {
    const saved = storage ? readLayout(storage) : { kind: 'empty' as const }
    return { state: resolveLayout({ saved, configDefault }).state, userPresets: userPresetsOf(storage) }
    // `seen` is what says storage changed; it is not read here.
  }, [storage, configDefault, seen]) // eslint-disable-line react-hooks/exhaustive-deps

  const choices = layoutChoices(userPresets)
  // A layout named after a preset deleted since is the viewer's own arrangement now.
  const value = choices.some((c) => c.value === state.preset) ? state.preset : 'custom'

  function choose(choice: PresetName) {
    const next = chooseLayout(state, choice, userPresets, storage)
    // Custom started from here is kept under its own key as well, as an edit on the dashboard is.
    const ok = storage !== null && writeLayout(next, storage).ok
      && (next.preset !== 'custom' || writeLayout(next, storage, STORAGE_KEYS.custom).ok)
    setFailed(!ok)
    setSeen((n) => n + 1)
  }

  return (
    <div className="flex flex-col items-end gap-1">
      <select
        aria-label="Layout preset"
        value={value}
        onChange={(e) => choose(e.target.value as PresetName)}
        className="border px-3 py-1.5 text-[12px]"
        style={{ background: 'var(--hg-surface-sunken)', borderColor: 'var(--hg-line)', color: 'var(--hg-text)' }}
      >
        {choices.map((c) => <option key={c.value} value={c.value}>{c.label}</option>)}
      </select>
      {failed && <NotSaved />}
    </div>
  )
}

function userPresetsOf(storage: Storage | null) {
  if (!storage) return {}
  const r = readUserPresets(storage)
  return r.kind === 'ok' ? r.value : {}
}

export function ShortcutsToggle({ storage }: { storage?: Storage | null }) {
  const [on, setOn] = useState(() => shortcutsOn())
  const [failed, setFailed] = useState(false)
  return (
    <div className="flex flex-col items-end gap-1">
      <label className="flex items-center gap-2 text-[12px]" style={{ color: 'var(--hg-text)' }}>
        <input
          type="checkbox"
          role="switch"
          aria-label="Keyboard shortcuts"
          checked={on}
          onChange={(e) => { setOn(e.target.checked); setFailed(!setShortcutsOn(e.target.checked, storage)) }}
        />
        <span aria-hidden="true">{on ? 'On' : 'Off'}</span>
      </label>
      {failed && <NotSaved />}
    </div>
  )
}

function NotSaved() {
  return <p role="status" className="text-[11px]" style={{ color: 'var(--hg-warning)' }}>This browser didn't save the choice.</p>
}
