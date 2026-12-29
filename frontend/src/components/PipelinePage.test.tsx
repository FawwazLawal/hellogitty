import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ThemeProvider } from '../theme/ThemeProvider'
import { PipelinePage } from './PipelinePage'

const pr = (number: number, over = {}) => ({
  repo: 'a/one', number, title: `change ${number}`, url: '#', state: 'Open', opened: '2026-12-01', reviewDecision: '', checks: '', conflict: false, draft: false,
  unresolvedThreads: 0, requested: false, pending: false, checksFailing: false, approved: false, lastActivity: '', ...over,
})
const doc = {
  lifetime: { opened: 5, merged: 2, closed: 1, rate: '67%' }, openNow: { open: 2, pending: 1, approved: 0, draft: 0 }, known: true, repos: ['a/one'], hasPipeline: false, stages: [],
  pullRequests: [
    pr(1, { lastActivity: '2026-12-01T00:00:00Z', reviewDecision: 'CHANGES_REQUESTED', pending: true, conflict: true }),
    pr(2, { state: 'Merged' }), pr(3, { state: 'Merged' }), pr(4, { state: 'Closed' }),
    pr(5, { lastActivity: '2026-12-20T00:00:00Z' }),
  ],
}
beforeEach(() => vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, status: 200, json: async () => doc }))))
afterEach(() => { vi.unstubAllGlobals(); history.replaceState(null, '', '/') })

async function open(address = '/pipeline') {
  history.replaceState(null, '', address)
  render(<QueryClientProvider client={new QueryClient()}><ThemeProvider><PipelinePage /></ThemeProvider></QueryClientProvider>)
  await screen.findByRole('table')
}
const listed = () => screen.queryAllByRole('rowheader').map((r) => r.textContent!.match(/change (\d)/)![1]).join('')
const press = (name: RegExp) => fireEvent.click(screen.getByRole('button', { name }))
const on = () => screen.getAllByRole('button', { pressed: true }).map((b) => b.textContent)

describe('PipelinePage', () => {
  it('opens on what is open: a merged one is never listed as open', async () => {
    await open()
    expect(listed()).toBe('51')
    expect(on()).toEqual(['Open2'])
    expect(screen.getByText('2 of 5 shown')).toBeDefined()
    expect(screen.queryAllByText('Merged', { selector: 'table *' })).toEqual([])
  })

  it('lists each state, and says which one a row is in', async () => {
    await open()
    press(/^Merged/)
    expect([listed(), on(), location.search]).toEqual(['23', ['Merged2'], '?state=merged'])
    expect(within(screen.getAllByRole('row')[1]).getAllByText('Merged')).not.toHaveLength(0)
    press(/^Closed/)
    expect(listed()).toBe('4')
    press(/^All/)
    expect(listed()).toHaveLength(5)
    press(/^Open/)
    expect([listed(), location.search]).toEqual(['51', ''])
  })

  it('what they wait on: a count that narrows the list to it, from any state, and lets go on a second press', async () => {
    await open('/pipeline?state=merged')
    press(/^Conflicts/)
    expect([listed(), on(), location.search]).toEqual(['1', ['Conflicts1', 'Open2'], '?show=conflicts'])
    expect(within(screen.getAllByRole('row')[1]).getAllByText('Changes requested')).not.toHaveLength(0)
    press(/^Checks failing/)
    expect(listed()).toBe('')
    expect(screen.getByText('Nothing matches that filter.')).toBeDefined()
    press(/^Checks failing/)
    expect([listed(), on()]).toEqual(['51', ['Open2']])
    press(/^Conflicts/)
    press(/^Closed/)
    expect([listed(), location.search]).toEqual(['4', '?state=closed'])
  })

  it('sorts by last activity either way, and says which', async () => {
    await open()
    const column = screen.getByRole('columnheader', { name: /Last activity/ })
    expect(column.getAttribute('aria-sort')).toBe('descending')
    press(/^Last activity/)
    expect([listed(), column.getAttribute('aria-sort'), location.search]).toEqual(['15', 'ascending', '?dir=asc'])
  })

  it('an address with a state and a part shows the part, and presses what is shown', async () => {
    await open('/pipeline?state=merged&show=conflicts')
    expect([listed(), on()]).toEqual(['1', ['Conflicts1', 'Open2']])
  })
})
