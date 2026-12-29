import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ComponentType } from 'react'
import App from './App'
import { WorkPage } from './components/WorkPage'
import { DASHBOARD } from './fixtures/dashboard'
import { ThemeProvider } from './theme/ThemeProvider'

/** With a server answering, the page says what the server said, and nothing from the sample it was first built on. */

const NOW = new Date('2026-12-28T20:00:00Z')
const repo = (name: string, over = {}) => ({
  owner: 'acme', name, url: '#', health: 'ACTIVE', stages: [], gate: '', polled: true, inPipeline: false, open: 3, goodFirst: 0, unassigned: 0, watching: 0, turnedDown: 0, newCount: 0, ageKnown: true, ageDays: 0, ...over,
})
const item = (n: number, over = {}) => ({ key: `acme/one#${n}`, kind: 'pr', repo: 'acme/one', number: n, title: `change ${n}`, url: '#', why: '', ago: 'Yesterday 14:05', agoTitle: '2026-12-27 14:05Z', level: '', yourMove: true, status: '', ...over })
const dashboard = (work = {}) => ({
  generatedAt: '2026-12-28T19:30:00Z', version: 'v9.9.9 (1)', stageHeads: [], watched: [], repoTotals: { newCount: 2, repoCount: 3 },
  kpis: [{ id: 'needs', value: 6, label: 'Needs you', sublabel: '', known: true }],
  repos: [repo('fresh'), repo('slow', { health: 'SLOW', ageDays: 40 }), repo('silent', { health: 'UNKNOWN', ageKnown: false }), repo('cold', { health: 'DORMANT', ageDays: 200 })],
  pipeline: { counts: [], opened: 0, open: 0, merged: 0, closed: 0, rate: '—', known: true },
  work: { known: true, partial: false, login: 'someone', needYou: 1, total: 1, items: [item(7)], ...work },
  conversations: { known: true, quiet: 0, needYou: 0, total: 0 },
})
const settings = {
  version: 'v9.9.9 (1) · Grey Manx', baby: true, hasPipeline: false,
  config: { listen: '', database: '', snapshot: '', reposFile: '', inbox: '', layoutDefault: '', maintain: [] },
  polling: { intervalMinutes: 60, workIntervalMinutes: 5, lastPollUnix: 0, lastPollUtc: '', nextPollUtc: '', known: false, lastCycleMs: 0 },
  api: { known: false, used: 0, limit: 0, percent: 0, resetUtc: '', callsPerCycle: 0 }, repos: { tracked: [], count: 0, removed: [], inPipeline: 0 },
}
const board = { known: true, partial: false, login: 'someone', scope: '', you: [], them: [], done: [], dismissed: [{ ...item(9), labels: [] }] }

let docs: Record<string, unknown>
let restored: { status: number; text: string }
let posts: { url: string; headers: Record<string, string>; body: unknown }[]
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'], now: NOW })
  docs = { '/app/api/dashboard.json': dashboard(), '/app/api/settings.json': settings, '/app/api/work.json': board, '/app/api/session.json': { token: 'a-test-token', writable: true } }
  restored = { status: 204, text: '' }
  posts = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    if (init?.method === 'POST') {
      posts.push({ url, headers: init.headers as Record<string, string>, body: JSON.parse(String(init.body)) })
      return { ok: restored.status < 300, status: restored.status, text: async () => restored.text }
    }
    if (!(url in docs)) throw new Error('not in this test')
    return { ok: true, status: 200, json: async () => docs[url] }
  }))
})
afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals(); localStorage.clear(); history.replaceState(null, '', '/') })

/** `Page` draws one page by itself, without waiting for the shell to load it on demand. */
function open(path: string, Page: ComponentType = App) {
  history.replaceState(null, '', path)
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={client}><ThemeProvider><Page /></ThemeProvider></QueryClientProvider>)
}
const line = (name: string) => screen.getByRole('link', { name }).closest('tr')!

describe('the dashboard on live data', () => {
  it('has nothing from the sample', async () => {
    const { container } = open('/')
    await screen.findByText('change 7')
    await screen.findByText(/Grey Manx/)
    const page = container.textContent!
    for (const s of [DASHBOARD.version, DASHBOARD.codename, `@${DASHBOARD.user}`, DASHBOARD.pipeline.latest, ...DASHBOARD.repos.map((r) => `${r.owner}/${r.name}`), ...DASHBOARD.work.items.map((i) => i.title), '4,755', '70 in pipeline', 'updated 1 min ago', '0 new']) {
      expect(page, s).not.toContain(s)
    }
  })

  it('the top names the running build', async () => {
    open('/')
    expect((await screen.findByText(/Grey Manx/)).textContent).toBe('v9.9.9 (1) · Grey Manx (baby)')
  })

  it('a codename is a baby only when the server says so, and nothing is named before it answers', async () => {
    docs['/app/api/settings.json'] = { ...settings, baby: undefined }
    const { container } = open('/')
    expect(container.querySelector('header h1 + p')!.textContent!.trim()).toBe('')
    expect((await screen.findByText(/Grey Manx/)).textContent).toBe('v9.9.9 (1) · Grey Manx')
  })

  it('a repository has its own health and the age the server counted', async () => {
    open('/')
    await screen.findByRole('link', { name: 'acme/fresh' })
    const seen = ['fresh', 'slow', 'silent', 'cold'].map((n) => {
      const row = line(`acme/${n}`)
      return [within(row).getAllByRole('img')[0].getAttribute('aria-label'), [...row.querySelectorAll('span')].map((e) => e.textContent!).find((t) => /^\d+ d$/.test(t)) ?? '—']
    })
    expect(seen).toEqual([['active', '0 d'], ['slowing', '40 d'], ['not checked', '—'], ['dormant', '200 d']])
  })

  it('counts ages from when the figures were gathered, however long ago that was', async () => {
    docs['/app/api/dashboard.json'] = { ...dashboard(), generatedAt: '2026-12-18T19:30:00Z', repos: [repo('fresh', { ageDays: 3 })] }
    open('/')
    await screen.findByRole('link', { name: 'acme/fresh' })
    expect(within(line('acme/fresh')).getByText('3 d')).toBeDefined()
  })

  it('Your work has no "new" beside it when the server sent no count', async () => {
    open('/')
    const panel = (await screen.findByText('change 7')).closest('section')!
    expect(panel.textContent).toContain('Show all (1)')
    expect(within(panel).queryByText(/^(\d+ )?new$/)).toBeNull()
  })

  it('an item of your work says when it moved in the server\'s words, and its full moment on hover', async () => {
    open('/')
    const time = (await screen.findByText('change 7')).closest('li')!.querySelector('time')!
    expect([time.textContent, time.title, time.dateTime]).toEqual(['Yesterday 14:05', '2026-12-27 14:05Z', '2026-12-27 14:05Z'])
  })

  it('says when the board was refreshed, and says nothing where the server does not', async () => {
    docs['/app/api/dashboard.json'] = dashboard({ refreshedAt: '2026-12-28T19:48:00Z' })
    const first = open('/')
    await screen.findByText('change 7')
    expect(screen.getByText(/@someone/).closest('p')!.textContent).toBe('Pull requests and issues @someone has out, anywhere on GitHub · updated 12 minutes ago')
    first.unmount()
    docs['/app/api/dashboard.json'] = dashboard({ login: '' })
    open('/')
    await screen.findByText('change 7')
    expect(screen.getByText(/^Pull requests and issues/).textContent).toBe('Pull requests and issues you have out, anywhere on GitHub')
  })
})

describe('Restore on Your work', () => {
  it('asks the route that restores work, for that item', async () => {
    open('/work?group=dismissed', WorkPage)
    fireEvent.click(await screen.findByRole('button', { name: 'Restore change 9' }))
    await waitFor(() => expect(posts).toHaveLength(1))
    expect(posts[0].url).toBe('/work/restore')
    expect(posts[0].body).toEqual({ key: 'acme/one#9' })
    expect(posts[0].headers['X-HelloGitty-Token']).toBe('a-test-token')
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('says why when it could not', async () => {
    restored = { status: 500, text: 'the database is locked\n' }
    open('/work?group=dismissed', WorkPage)
    fireEvent.click(await screen.findByRole('button', { name: 'Restore change 9' }))
    expect((await screen.findByRole('alert')).textContent).toBe('It could not be restored: the database is locked')
  })
})
