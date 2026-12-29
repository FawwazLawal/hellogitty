import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import type { ComponentType } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ThemeProvider } from '../theme/ThemeProvider'
import { ConversationsPage } from './ConversationsPage'
import { IssuesPage } from './IssuesPage'
import { PipelinePage } from './PipelinePage'
import { ReposPage } from './ReposPage'
import { WorkPage } from './WorkPage'
import { YourReposPage } from './YourReposPage'

/** Each page's filters, sort and search, opened from a link and written back to one. */

let board: unknown = null
beforeEach(() => {
  board = null
  vi.stubGlobal('fetch', vi.fn(async () => { if (!board) throw new Error('no server in this test'); return { ok: true, status: 200, json: async () => board } }))
})
afterEach(() => { vi.unstubAllGlobals(); history.replaceState(null, '', '/') })

function open(Page: ComponentType, address: string) {
  history.replaceState(null, '', address)
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={client}><ThemeProvider><Page /></ThemeProvider></QueryClientProvider>)
}
const address = () => location.pathname + location.search
const on = (group: string) => [...screen.getByRole('group', { name: group }).querySelectorAll('[aria-pressed=true]')].map((b) => b.textContent)
const button = (name: RegExp | string) => screen.getByRole('button', { name })
const box = () => screen.getByRole('searchbox') as HTMLInputElement
const type = (words: string) => fireEvent.change(box(), { target: { value: words } })

describe('a view is an address', () => {
  it('Your work: the group and the search', () => {
    open(WorkPage, '/work?group=done&q=crash')
    expect(on('Work groups')[0]).toMatch(/^Finished/)
    expect(box().value).toBe('crash')
    fireEvent.click(button(/^Waiting on them/))
    type('')
    expect(address()).toBe('/work?group=them')
  })

  it('Your work: a group it does not know opens as usual', () => {
    open(WorkPage, '/work?group=bogus')
    expect(on('Work groups')).toEqual([expect.stringMatching(/^Waiting on you/)])
  })

  it('Tracked repos: health, sort and search', () => {
    open(ReposPage, '/repos?health=SLOW&sort=gfi&q=lamp')
    const [health, sort] = screen.getAllByRole('combobox') as HTMLSelectElement[]
    expect([health.value, sort.value, box().value]).toEqual(['SLOW', 'gfi', 'lamp'])
    fireEvent.change(health, { target: { value: '' } })
    fireEvent.change(sort, { target: { value: 'commit' } })
    expect(address()).toBe('/repos?sort=commit&q=lamp')
  })

  it('Your repositories: kind, sort, its direction and the search', () => {
    open(YourReposPage, '/your-repos?kind=PR&sort=repo&dir=desc&q=x')
    expect(on('Filter by kind')).toEqual(['Pull requests'])
    expect(on('Sort')[0]).toMatch(/^Repository/)
    expect(box().value).toBe('x')
    fireEvent.click(button(/^Repository/))
    expect(address()).toBe('/your-repos?kind=PR&sort=repo&q=x')
    fireEvent.click(button(/^Repository/))
    fireEvent.click(button(/^Updated/))
    expect(address()).toBe('/your-repos?kind=PR&sort=updated&q=x')
  })

  it('Conversations: who it waits on, sort, and a direction only when it was turned round', () => {
    open(ConversationsPage, '/conversations?show=you&sort=updated&dir=asc')
    expect(button('Needs me').getAttribute('aria-pressed')).toBe('true')
    fireEvent.click(button(/^Updated/))
    expect(address()).toBe('/conversations?show=you&sort=updated')
    fireEvent.click(button(/^Updated/))
    expect(address()).toBe('/conversations?show=you&sort=updated&dir=asc')
    fireEvent.click(button(/^Repo/))
    expect(address()).toBe('/conversations?show=you&sort=repo')
  })

  it('PR Pipeline: the subset and the repository; one that is not on the board filters nothing', async () => {
    const pr = (repo: string, number: number) => ({ repo, number, title: `${repo} ${number}`, url: '#', state: 'Open', opened: '', reviewDecision: '', checks: '', conflict: false, draft: true, unresolvedThreads: 0, requested: false, pending: false, checksFailing: false, approved: false, lastActivity: '' })
    board = { lifetime: { opened: 2, merged: 0, closed: 0, rate: '' }, openNow: { open: 2, pending: 0, approved: 0, draft: 2 }, known: true, pullRequests: [pr('a/one', 1), pr('b/two', 2)], repos: ['a/one', 'b/two'], hasPipeline: false, stages: [] }
    const first = open(PipelinePage, '/pipeline?show=draft&repo=b/two')
    const repo = await screen.findByRole('combobox', { name: 'Repository' }) as HTMLSelectElement
    expect(repo.value).toBe('b/two')
    expect(button(/^Draft/).getAttribute('aria-pressed')).toBe('true')
    expect([screen.queryByText(/a\/one 1/), screen.queryByText(/b\/two 2/) !== null]).toEqual([null, true])
    fireEvent.change(repo, { target: { value: '' } })
    expect(address()).toBe('/pipeline?show=draft')
    first.unmount()
    open(PipelinePage, '/pipeline?repo=gone/away')
    expect((await screen.findByRole('combobox', { name: 'Repository' }) as HTMLSelectElement).value).toBe('')
    expect(screen.queryByText(/a\/one 1/)).not.toBeNull()
  })

  it('Issues: the repository, beside the page and search it already had', async () => {
    const issue = (repo: string, number: number) => ({ number, title: `${repo} ${number}`, url: '#', repo, ago: '', agoTitle: '', labels: [], watched: false, k: `${repo}#${number}`, search: '' })
    board = { issues: [issue('a/one', 1), issue('b/two', 2)], total: 2, page: 1, pages: 1, query: 'x', canWatch: false }
    open(IssuesPage, '/issues?q=x&repo=b%2Ftwo')
    const filter = await screen.findByRole('combobox', { name: 'Filter by repository' }) as HTMLSelectElement
    await screen.findByRole('table')
    expect(filter.value).toBe('b/two')
    expect(address()).toBe('/issues?q=x&repo=b%2Ftwo')
    fireEvent.change(filter, { target: { value: '' } })
    expect(address()).toBe('/issues?q=x')
  })
})

describe('the search box of each page', () => {
  it.each([['/work', WorkPage], ['/issues', IssuesPage], ['/repos', ReposPage], ['/your-repos', YourReposPage], ['/conversations', ConversationsPage]] as const)('%s: "/" goes to it', (path, Page) => {
    open(Page, path)
    expect(document.activeElement).toBe(document.body)
    fireEvent.keyDown(document.body, { key: '/' })
    expect(document.activeElement).toBe(box())
  })
})
