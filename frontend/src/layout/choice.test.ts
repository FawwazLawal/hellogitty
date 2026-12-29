import { afterEach, describe, expect, it } from 'vitest'
import { chooseLayout, layoutChoices } from './choice'
import { STORAGE_KEYS, defaultLayout, writeLayout, type LayoutState } from './schema'
import { reduce } from './reducer'

afterEach(() => localStorage.clear())
const mine = (): LayoutState => reduce(defaultLayout(), { type: 'toggle-hidden', id: 'feed' })

describe('chooseLayout', () => {
  it('a built-in name gives that layout', () => {
    const next = chooseLayout(defaultLayout(), 'focus', {}, localStorage)
    expect(next.preset).toBe('focus')
    expect(next.hidden).toContain('feed')
  })

  it('Custom brings back the arrangement last made by hand', () => {
    writeLayout(mine(), localStorage, STORAGE_KEYS.custom)
    const next = chooseLayout(reduce(defaultLayout(), { type: 'select-preset', preset: 'program' }), 'custom', {}, localStorage)
    expect(next.preset).toBe('custom')
    expect(next.hidden).toEqual(['feed'])
    expect(next.main[0]).toBe('your-work')
  })

  it('Custom with none saved keeps what is on screen and remembers where it came from', () => {
    const program = reduce(defaultLayout(), { type: 'select-preset', preset: 'program' })
    expect(chooseLayout(program, 'custom', {}, localStorage)).toEqual({ ...program, preset: 'custom', base: 'program' })
    expect(chooseLayout(program, 'custom', {}, null).preset).toBe('custom')
  })

  it('a layout already custom is left as it is, whatever is saved', () => {
    writeLayout({ ...defaultLayout(), hidden: ['checks'] }, localStorage, STORAGE_KEYS.custom)
    const now = mine()
    expect(chooseLayout(now, 'custom', {}, localStorage)).toBe(now)
  })

  it("the viewer's own preset by name; one that is gone changes nothing", () => {
    const now = defaultLayout()
    expect(chooseLayout(now, 'user:Work', { Work: mine() }, null)).toMatchObject({ preset: 'user:Work', hidden: ['feed'] })
    expect(chooseLayout(now, 'user:Gone', {}, null)).toBe(now)
  })

  it('offers the built-in ones first, then the viewer\'s by the name they gave', () => {
    expect(layoutChoices({ Work: mine() }).map((c) => c.label)).toEqual(['Everything', 'Contributor', 'Maintainer', 'Program', 'Focus', 'Custom', 'Work'])
  })
})
