import { reduce } from './reducer'
import { BUILTIN_PRESETS, STORAGE_KEYS, readLayout, type LayoutState, type PresetName } from './schema'
import type { UserPresets } from './userPresets'

/**
 * Choosing a layout by its name, from Settings or from the Layout dialog.
 *
 * "Custom" is the arrangement last made by hand. It has a key of its own, so
 * trying a preset and coming back does not lose it. With none saved yet, the
 * arrangement on screen is kept and called custom, as the templated settings
 * page does (web/settings.html:492).
 */
export function chooseLayout(current: LayoutState, choice: PresetName, userPresets: UserPresets, storage: Storage | null): LayoutState {
  if (choice === 'custom') {
    if (current.preset === 'custom') return current
    const own = storage ? readLayout(storage, STORAGE_KEYS.custom) : { kind: 'empty' as const }
    return own.kind === 'ok' ? { ...own.value, preset: 'custom' } : { ...current, preset: 'custom', base: current.preset }
  }
  // A name with no preset behind it, such as one deleted since, changes nothing: the reducer's rule.
  const userPreset = choice.startsWith('user:') ? userPresets[choice.slice('user:'.length)] : undefined
  return reduce(current, { type: 'select-preset', preset: choice, userPreset })
}

export const PRESET_LABELS: Record<string, string> = {
  everything: 'Everything',
  contributor: 'Contributor',
  maintainer: 'Maintainer',
  program: 'Program',
  focus: 'Focus',
  custom: 'Custom',
}

/** Every layout there is to choose: the built-in ones, then the viewer's own by the name they gave it. */
export function layoutChoices(userPresets: UserPresets): { value: PresetName; label: string }[] {
  return [
    ...BUILTIN_PRESETS.map((p) => ({ value: p as PresetName, label: PRESET_LABELS[p] ?? p })),
    ...Object.keys(userPresets).map((name) => ({ value: `user:${name}` as PresetName, label: name })),
  ]
}
