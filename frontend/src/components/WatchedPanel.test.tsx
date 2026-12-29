import { afterEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { WatchedPanel } from './WatchedPanel'
import { ThemeProvider } from '../theme/ThemeProvider'
import type { WatchItemFromApi } from '../data/dashboard'

function renderInTheme(ui: React.ReactElement) {
  return render(<ThemeProvider>{ui}</ThemeProvider>)
}

describe('WatchedPanel', () => {
  it('renders the empty state when nothing is watched', () => {
    renderInTheme(<WatchedPanel rows={[]} />)
    expect(screen.getByText(/Nothing watched/)).toBeDefined()
    expect(screen.getByText(/hellogitty watch owner\/name 123/)).toBeDefined()
    expect(screen.getByText('0 watched')).toBeDefined()
  })

  it('renders a row with the server status word, not a translation of it', () => {
    const rows: WatchItemFromApi[] = [
      {
        repo: 'acme/rocket',
        number: 123,
        title: 'engine sputters at altitude',
        url: 'https://github.com/acme/rocket/issues/123',
        status: 'CLAIMED',
        claimDetail: 'octocat',
        outside: false,
        seen: false,
        changedAt: '2026-11-07T10:00:00Z',
      },
    ]
    renderInTheme(<WatchedPanel rows={rows} />)
    expect(screen.getByTitle('acme/rocket#123').textContent).toBe('acme/rocket#123')
    expect(screen.getByText(/engine sputters/)).toBeDefined()
    // The badge element carries the server's raw status word on a data
    // attribute, so a theme can style per state without the component
    // deciding what a label means.
    const badge = document.querySelector('[data-status="CLAIMED"]')
    expect(badge).not.toBeNull()
    expect(screen.getByText(/octocat/)).toBeDefined()
    expect(screen.getByText(/changed 2026-11-07T10:00:00Z/)).toBeDefined()
  })

  // Seen rows dim. Testing the opacity is brittle, but the data attribute
  // the row lifts into the DOM is not.
  it('marks seen rows with reduced opacity on the list item', () => {
    const rows: WatchItemFromApi[] = [
      {
        repo: 'acme/rocket',
        number: 1,
        title: 'ok',
        url: 'https://github.com/acme/rocket/issues/1',
        status: 'CLAIMED',
        claimDetail: '',
        outside: false,
        seen: true,
        changedAt: '',
      },
    ]
    renderInTheme(<WatchedPanel rows={rows} />)
    const li = screen.getByText(/ok/).closest('li') as HTMLElement
    expect(li.style.opacity).toBe('0.55')
  })

  it('opens issue links in a new tab with noopener', () => {
    const rows: WatchItemFromApi[] = [
      {
        repo: 'acme/rocket',
        number: 1,
        title: 'ok',
        url: 'https://github.com/acme/rocket/issues/1',
        status: 'OPEN',
        claimDetail: '',
        outside: false,
        seen: false,
        changedAt: '',
      },
    ]
    renderInTheme(<WatchedPanel rows={rows} />)
    const link = screen.getByRole('link') as HTMLAnchorElement
    expect(link.target).toBe('_blank')
    expect(link.rel).toContain('noopener')
  })

  // An outside row is in a repo the owner does not track (watched with
  // the eye on another page's issue). The row still renders — the rule
  // is that the display styles it subtler, not that it hides it.
  it('still renders outside rows', () => {
    const rows: WatchItemFromApi[] = [
      {
        repo: 'elsewhere/thing',
        number: 42,
        title: 'remote issue',
        url: 'https://github.com/elsewhere/thing/issues/42',
        status: 'OPEN',
        claimDetail: '',
        outside: true,
        seen: false,
        changedAt: '',
      },
    ]
    renderInTheme(<WatchedPanel rows={rows} />)
    expect(screen.getByTitle('elsewhere/thing#42').textContent).toBe('elsewhere/thing#42')
    expect(screen.getByText('remote issue')).toBeDefined()
  })
})

describe('WatchedPanel, the eye', () => {
  afterEach(() => vi.unstubAllGlobals())
  const item = (number: number): WatchItemFromApi => ({ repo: 'Acme/Rocket', number, title: `issue ${number}`, url: '#', status: 'OPEN', claimDetail: '', outside: false, seen: false, changedAt: '' })
  const ui = (rows: WatchItemFromApi[], onToggled: (k: string, on: boolean) => void) =>
    <QueryClientProvider client={client}><ThemeProvider><WatchedPanel rows={rows} watch={{ token: 't', onToggled }} /></ThemeProvider></QueryClientProvider>
  const client = new QueryClient()
  const settled = (eye: HTMLElement) => waitFor(() => expect(eye.getAttribute('aria-disabled')).toBeNull())

  it('stops watching from here; until the row leaves, its eye says so and can be pressed again', async () => {
    vi.stubGlobal('fetch', vi.fn(async (_: string, init: RequestInit) => ({ status: 200, json: async () => ({ on: JSON.parse(String(init.body)).on }) })))
    const told: unknown[] = []
    const rows = [item(1), item(2)]
    const { rerender } = render(ui(rows, (...a) => told.push(a)))
    fireEvent.click(screen.getByRole('button', { name: 'Stop watching acme/rocket#1' }))
    const back = await screen.findByRole('button', { name: 'Watch acme/rocket#1' })
    expect(back.getAttribute('aria-pressed')).toBe('false')
    expect(screen.getByRole('button', { name: 'Stop watching acme/rocket#2' })).toBeDefined()
    await settled(back)
    fireEvent.click(back)
    await screen.findByRole('button', { name: 'Stop watching acme/rocket#1' })
    expect(told).toEqual([['acme/rocket#1', false], ['acme/rocket#1', true]])

    // Stopped again, and the server's next list is without it: the keyboard stays in the panel.
    const eye = screen.getByRole('button', { name: 'Stop watching acme/rocket#1' })
    await settled(eye)
    eye.focus()
    fireEvent.click(eye)
    const gone = await screen.findByRole('button', { name: 'Watch acme/rocket#1' })
    await settled(gone)
    expect(document.activeElement).toBe(gone)
    rerender(ui([rows[1]], (...a) => told.push(a)))
    expect(screen.queryByText('issue 1')).toBeNull()
    expect(document.activeElement?.contains(screen.getByText('issue 2'))).toBe(true)
    expect(document.activeElement).not.toBe(document.body)
  })

  it('a refresh nobody pressed for never takes the keyboard', () => {
    const { rerender } = render(ui([item(1), item(2)], () => {}))
    rerender(ui([item(2)], () => {}))
    expect(document.activeElement).toBe(document.body)
  })
})
