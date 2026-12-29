import { afterEach, describe, expect, it } from 'vitest'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { LayoutPresetSelect, ShortcutsToggle } from './LayoutSettings'
import { STORAGE_KEYS, defaultLayout, readLayout, writeLayout } from '../layout/schema'
import { reduce } from '../layout/reducer'
import { writeUserPresets } from '../layout/userPresets'
import { SHORTCUTS_KEY, shortcutsOn } from '../lib/shortcuts'

afterEach(() => { localStorage.clear(); delete document.documentElement.dataset.shortcuts })
const select = () => screen.getByLabelText('Layout preset') as HTMLSelectElement
const saved = (key: string = STORAGE_KEYS.layout) => { const r = readLayout(localStorage, key); return r.kind === 'ok' ? r.value : null }

describe('Layout preset, in Settings', () => {
  it('shows the layout in use: saved, else the operator\'s, else Everything', () => {
    const { unmount } = render(<LayoutPresetSelect configDefault={null} />)
    expect(select().value).toBe('everything')
    unmount()
    const second = render(<LayoutPresetSelect configDefault={JSON.stringify({ preset: 'maintainer' })} />)
    expect(select().value).toBe('maintainer')
    second.unmount()
    writeLayout(reduce(defaultLayout(), { type: 'select-preset', preset: 'program' }), localStorage)
    render(<LayoutPresetSelect configDefault={JSON.stringify({ preset: 'maintainer' })} />)
    expect(select().value).toBe('program')
  })

  it('a choice is what the dashboard reads next', () => {
    render(<LayoutPresetSelect configDefault={null} />)
    fireEvent.change(select(), { target: { value: 'focus' } })
    expect(select().value).toBe('focus')
    expect(saved()?.preset).toBe('focus')
    expect(saved()?.hidden).toContain('feed')
  })

  it('trying a preset does not lose the arrangement made by hand', () => {
    const mine = reduce(defaultLayout(), { type: 'toggle-hidden', id: 'feed' })
    writeLayout(mine, localStorage)
    writeLayout(mine, localStorage, STORAGE_KEYS.custom)
    render(<LayoutPresetSelect configDefault={null} />)
    expect(select().value).toBe('custom')
    fireEvent.change(select(), { target: { value: 'program' } })
    fireEvent.change(select(), { target: { value: 'custom' } })
    expect(saved()?.hidden).toEqual(['feed'])
  })

  it('lists the viewer\'s own presets, and calls one that was deleted Custom', () => {
    writeUserPresets({ Work: defaultLayout() })
    writeLayout({ ...defaultLayout(), preset: 'user:Gone' }, localStorage)
    render(<LayoutPresetSelect configDefault={null} />)
    expect(select().value).toBe('custom')
    fireEvent.change(select(), { target: { value: 'user:Work' } })
    expect(saved()?.preset).toBe('user:Work')
  })

  it('shows what the dashboard saved when the page comes back from the cache', () => {
    render(<LayoutPresetSelect configDefault={null} />)
    writeLayout(reduce(defaultLayout(), { type: 'select-preset', preset: 'contributor' }), localStorage)
    act(() => { window.dispatchEvent(Object.assign(new Event('pageshow'), { persisted: true })) })
    expect(select().value).toBe('contributor')
  })

  it('says so when the browser did not save the choice', () => {
    render(<LayoutPresetSelect configDefault={null} storage={null} />)
    fireEvent.change(select(), { target: { value: 'focus' } })
    expect(screen.getByRole('status').textContent).toBe("This browser didn't save the choice.")
    expect(select().value).toBe('everything')
  })
})

describe('Keyboard shortcuts, in Settings', () => {
  it('a viewer who turned them off before finds them off, and can turn them on', () => {
    document.documentElement.dataset.shortcuts = 'off'
    localStorage.setItem(SHORTCUTS_KEY, 'off')
    render(<ShortcutsToggle />)
    const box = screen.getByRole('switch', { name: 'Keyboard shortcuts' }) as HTMLInputElement
    expect(box.checked).toBe(false)
    fireEvent.click(box)
    expect(shortcutsOn()).toBe(true)
    expect(localStorage.getItem(SHORTCUTS_KEY)).toBeNull()
    fireEvent.click(box)
    expect(shortcutsOn()).toBe(false)
    expect(localStorage.getItem(SHORTCUTS_KEY)).toBe('off')
  })
})
