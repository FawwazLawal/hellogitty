import { useEffect, type RefObject } from 'react'

/**
 * One-key shortcuts, on unless turned off in Settings.
 *
 * The key and its one value are a contract with the templated pages
 * (web/index.html:540, web/settings.html:463): the preference is absent for
 * on and "off" for off, and every handler reads `<html data-shortcuts>`. A
 * viewer who turned shortcuts off on those pages finds them off here too.
 */
export const SHORTCUTS_KEY = 'hellogitty-shortcuts'

/** Whether shortcuts are on now. The attribute is what the handlers obey, so it is what Settings shows. */
export function shortcutsOn(root: HTMLElement = document.documentElement): boolean {
  return root.dataset.shortcuts !== 'off'
}

/**
 * Turns them on or off for this page, and remembers it. Returns false when it
 * could not be remembered (storage full or blocked): the page then obeys the
 * choice only until it is reloaded, and Settings says so.
 */
export function setShortcutsOn(on: boolean, storage: Storage | null = browserStorage(), root: HTMLElement = document.documentElement): boolean {
  if (on) delete root.dataset.shortcuts
  else root.dataset.shortcuts = 'off'
  if (!storage) return false
  try {
    if (on) storage.removeItem(SHORTCUTS_KEY)
    else storage.setItem(SHORTCUTS_KEY, 'off')
    return true
  } catch {
    return false
  }
}

/** Reading `localStorage` can itself throw when site data is blocked. */
export function browserStorage(): Storage | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage
  } catch {
    return null
  }
}

/** Typing and modifier combinations are never shortcuts. */
export function isTyping(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false
  const el = target as HTMLElement
  return el.matches('input, textarea, select') || el.isContentEditable || el.getAttribute('contenteditable') === 'true'
}

/**
 * "/" goes to the page's search box and selects what is in it, so typing
 * replaces the last search. Shift and "/" is "?", which opens Help.
 */
export function useSearchShortcut(box: RefObject<HTMLInputElement | null>): void {
  useEffect(() => {
    function onKeyDown(e: KeyboardEvent) {
      if (e.key !== '/' || e.shiftKey || e.ctrlKey || e.metaKey || e.altKey) return
      if (!box.current || !shortcutsOn() || isTyping(e.target)) return
      e.preventDefault()
      box.current.focus()
      box.current.select()
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [box])
}

/** Not a reload when Help is already open. One function for the app's life, so the listener below attaches once. */
export function openHelp(at: Pick<Location, 'pathname' | 'href'> = location): void {
  if (at.pathname !== '/help') at.href = '/help'
}

/**
 * "?" opens Help, from every page. Some layouts report it as Shift and "/",
 * so both are taken, as the templated handler does (web/index.html:5963).
 */
export function useHelpShortcut(open: () => void = openHelp): void {
  useEffect(() => {
    function onKeyDown(e: KeyboardEvent) {
      if (e.key !== '?' && !(e.key === '/' && e.shiftKey)) return
      if (e.ctrlKey || e.metaKey || e.altKey || !shortcutsOn() || isTyping(e.target)) return
      e.preventDefault()
      open()
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [open])
}
