import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ThemeProvider } from '../theme/ThemeProvider'
import { IssuesPage } from './IssuesPage'

const issue = (repo: string, number: number, more = {}) => ({
  number, title: `${repo} ${number}`, url: `https://github.com/${repo}/issues/${number}`, repo, ago: '2 days ago', agoTitle: '2026-12-27 10:00Z',
  labels: [], watched: false, k: `${repo.toLowerCase()}#${number}`, search: '', ...more,
})
const page = (over = {}) => ({
  issues: [issue('acme/Rocket', 12, { labels: ['bug', 'help wanted'], taken: 'claimed' }), issue('acme/Rocket', 7), issue('zeta/lamp', 3, { watched: true })],
  total: 3, page: 1, pages: 1, query: '', canWatch: true, ...over,
})
let doc = page()
const posts: unknown[] = []
const reply = (body: unknown) => ({ ok: true, status: 200, json: async () => body })

beforeEach(() => {
  doc = page(); posts.length = 0
  history.replaceState(null, '', '/issues')
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    if (url === '/watch') { const b = JSON.parse(String(init?.body)); posts.push(b); return reply({ on: b.on }) }
    if (url.startsWith('/app/api/session.json')) return reply({ token: 't', writable: true })
    return reply(doc)
  }))
})
afterEach(() => vi.unstubAllGlobals())

async function open() {
  render(<QueryClientProvider client={new QueryClient()}><ThemeProvider><IssuesPage /></ThemeProvider></QueryClientProvider>)
  await screen.findByRole('table')
}
const numbers = () => screen.getAllByRole('row').slice(1).map((r) => within(r).getAllByRole('cell')[0].textContent)

describe('IssuesPage', () => {
  it('has a column for the number, the issue, its labels, when it was opened and the eye', async () => {
    await open()
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['#', 'Issue', 'Labels', 'Opened', 'Watch'])
    const cells = within(screen.getAllByRole('row')[1]).getAllByRole('cell')
    expect(cells[0].textContent).toBe('12')
    expect(cells[1].textContent).toContain('acme/Rocket')
    expect(cells[1].textContent).toContain('claimed')
    expect(cells[2].textContent).toBe('bughelp wanted')
    expect(screen.getByText(/updated in the last 90 days/)).toBeDefined()
    expect(screen.getByPlaceholderText('Search by #number, repo, title or label…')).toBeDefined()
  })

  it('narrows this page to one repository, says how much is shown, and goes back', async () => {
    await open()
    const filter = screen.getByLabelText('Filter by repository') as HTMLSelectElement
    expect([...filter.options].map((o) => o.textContent)).toEqual(['All repos', 'acme/Rocket', 'zeta/lamp'])
    fireEvent.change(filter, { target: { value: 'acme/Rocket' } })
    expect(numbers()).toEqual(['12', '7'])
    expect(screen.getByText('2 of 3 on this page')).toBeDefined()
    fireEvent.change(filter, { target: { value: '' } })
    expect(numbers()).toEqual(['12', '7', '3'])
    expect(screen.getByText('3 total')).toBeDefined()
  })

  it('a repository the next results do not have filters nothing', async () => {
    await open()
    fireEvent.change(screen.getByLabelText('Filter by repository'), { target: { value: 'zeta/lamp' } })
    expect(numbers()).toEqual(['3'])
    doc = page({ issues: [issue('acme/Rocket', 40)], total: 1, query: 'forty' })
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search open issues' }), { target: { value: 'forty' } })
    fireEvent.click(screen.getByRole('button', { name: 'Search' }))
    await waitFor(() => expect(numbers()).toEqual(['40']))
    expect((screen.getByLabelText('Filter by repository') as HTMLSelectElement).value).toBe('')
  })

  it('the eye watches the issue by the server\u2019s key, and its row shows it at once', async () => {
    await open()
    const eye = () => screen.getByRole('button', { name: /acme\/rocket#12$/ }) as HTMLButtonElement
    expect(screen.getByRole('button', { name: 'Stop watching zeta/lamp#3' }).getAttribute('aria-pressed')).toBe('true')
    await waitFor(() => expect(eye().disabled).toBe(false))
    fireEvent.click(eye())
    await waitFor(() => expect(eye().getAttribute('aria-pressed')).toBe('true'))
    expect(posts).toEqual([{ key: 'acme/rocket#12', on: true }])
  })

  it('has no eye, and no column for one, where this build cannot watch', async () => {
    doc = page({ canWatch: false })
    await open()
    expect(screen.queryByRole('button', { name: /watch/i })).toBeNull()
    expect(screen.getAllByRole('columnheader')).toHaveLength(4)
  })
})
