import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import App from './App'
import page from '../index.html?raw'
import { STORAGE_KEYS } from './layout/schema'
import { ThemeProvider } from './theme/ThemeProvider'
import { SHORTCUTS_KEY } from './lib/shortcuts'

/**
 * What the shell itself wires up: each piece has its own tests, and all of
 * them stay green when the shell forgets to use one. No server answers here,
 * so the dashboard draws its fixture.
 */

beforeEach(() => { vi.stubGlobal('fetch', vi.fn(async () => { throw new Error('no server in this test') })) })
afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
  delete document.documentElement.dataset.shortcuts
  history.replaceState(null, '', '/')
})

function open(path: string) {
  history.replaceState(null, '', path)
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={client}><ThemeProvider><App /></ThemeProvider></QueryClientProvider>)
}
const savedLayout = () => localStorage.getItem(STORAGE_KEYS.layout)
/** Whether the page took the key. */
const press = (key: string) => !fireEvent.keyDown(document.body, { key, cancelable: true })

describe('the dashboard', () => {
  it('has Collapse all, and c does the same', () => {
    open('/')
    fireEvent.click(screen.getByRole('button', { name: 'Collapse all' }))
    fireEvent.click(screen.getByRole('button', { name: 'Expand all' }))
    expect(press('c')).toBe(true)
    expect(screen.getByRole('button', { name: 'Expand all' })).toBeDefined()
    expect(savedLayout()).toContain('your-work')
  })
})

describe('the lists of issues on the dashboard', () => {
  const issues = (canWatch: boolean) => ({ total: 1, page: 1, pages: 1, query: '', canWatch, issues: [{ number: 7, title: 'a crash', url: '#', repo: 'a/one', ago: '', agoTitle: '', labels: [], watched: false, k: 'a/one#7', search: '' }] })
  const answer = (canWatch: boolean) => vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    if (!url.startsWith('/issues')) throw new Error('no server in this test')
    return { ok: true, status: 200, json: async () => issues(canWatch) }
  }))

  it('have the eye where this build can watch, and none where it cannot', async () => {
    answer(true)
    const first = open('/')
    expect(await screen.findByRole('button', { name: 'Watch a/one#7' })).toBeDefined()
    first.unmount()
    answer(false)
    open('/')
    expect(await screen.findByText('a crash')).toBeDefined()
    expect(screen.queryByRole('button', { name: 'Watch a/one#7' })).toBeNull()
  })
})

describe('any other page', () => {
  it('leaves the panel keys alone: they would change a dashboard nobody is looking at', () => {
    open('/work')
    for (const key of ['c', 'e', '1']) expect(press(key)).toBe(false)
    expect(savedLayout()).toBeNull()
  })

  // On Help itself, so that the press is taken without the test leaving its page.
  it('takes "?" for Help', () => {
    open('/help')
    expect(press('?')).toBe(true)
  })
})

describe('index.html, before the app starts', () => {
  const early = new Function(new DOMParser().parseFromString(page, 'text/html').querySelector('script:not([src])')!.textContent!)

  it('turns shortcuts off for a viewer who turned them off, and leaves them on for everyone else', () => {
    early()
    expect(document.documentElement.dataset.shortcuts).toBeUndefined()
    localStorage.setItem(SHORTCUTS_KEY, 'off')
    early()
    expect(document.documentElement.dataset.shortcuts).toBe('off')
  })
})
