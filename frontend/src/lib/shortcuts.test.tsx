import { afterEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { SHORTCUTS_KEY, isTyping, openHelp, setShortcutsOn, shortcutsOn, useHelpShortcut } from './shortcuts'

afterEach(() => { delete document.documentElement.dataset.shortcuts; localStorage.clear() })

function Page({ open }: { open: () => void }) {
  useHelpShortcut(open)
  return <input aria-label="search" />
}

describe('the shortcuts preference', () => {
  it('is on until turned off, and is kept the way the templated pages keep it', () => {
    expect(shortcutsOn()).toBe(true)
    expect(setShortcutsOn(false)).toBe(true)
    expect(shortcutsOn()).toBe(false)
    expect(localStorage.getItem(SHORTCUTS_KEY)).toBe('off')
    expect(SHORTCUTS_KEY).toBe('hellogitty-shortcuts')
    expect(setShortcutsOn(true)).toBe(true)
    expect(shortcutsOn()).toBe(true)
    expect(localStorage.getItem(SHORTCUTS_KEY)).toBeNull()
  })

  it('still obeys the choice, and says it was not kept, when storage refuses', () => {
    const refuses = { setItem: () => { throw new Error('full') }, removeItem: () => { throw new Error('blocked') } } as unknown as Storage
    expect(setShortcutsOn(false, refuses)).toBe(false)
    expect(shortcutsOn()).toBe(false)
    expect(setShortcutsOn(true, null)).toBe(false)
    expect(shortcutsOn()).toBe(true)
  })
})

describe('"?" opens Help', () => {
  it('as "?" or as Shift and "/", from anywhere on the page', () => {
    const open = vi.fn()
    render(<Page open={open} />)
    fireEvent.keyDown(document.body, { key: '?' })
    fireEvent.keyDown(document.body, { key: '/', shiftKey: true })
    expect(open).toHaveBeenCalledTimes(2)
  })

  it('goes there, and is not a reload when Help is already open', () => {
    const from = (pathname: string) => { const at = { pathname, href: pathname }; openHelp(at); return at.href }
    expect(from('/work')).toBe('/help')
    const help = { pathname: '/help', href: '/help#keys' }
    openHelp(help)
    expect(help.href).toBe('/help#keys')
  })

  it('every kind of field counts as typing, and nothing else does', () => {
    const made = (html: string) => { const at = document.createElement('div'); at.innerHTML = html; return at.firstElementChild }
    for (const field of ['<input>', '<textarea></textarea>', '<select></select>', '<p contenteditable="true"></p>']) expect(isTyping(made(field)), field).toBe(true)
    for (const other of ['<button></button>', '<a href="/">x</a>', '<p></p>']) expect(isTyping(made(other)), other).toBe(false)
    expect(isTyping(window)).toBe(false)
  })

  it('never while typing, with a modifier, for a plain "/", or with shortcuts off', () => {
    const open = vi.fn()
    render(<Page open={open} />)
    fireEvent.keyDown(screen.getByLabelText('search'), { key: '?' })
    for (const held of ['ctrlKey', 'metaKey', 'altKey']) fireEvent.keyDown(document.body, { key: '?', [held]: true })
    fireEvent.keyDown(document.body, { key: '/' })
    setShortcutsOn(false)
    fireEvent.keyDown(document.body, { key: '?' })
    expect(open).not.toHaveBeenCalled()
  })
})
