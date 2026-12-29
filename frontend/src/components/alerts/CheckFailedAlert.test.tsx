import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { CheckFailedAlert } from './CheckFailedAlert'
import { ThemeProvider } from '../../theme/ThemeProvider'

/** What failed, why in plain words, and GitHub's own text. The rows are the shapes the server sends (failedchecks_test.go). */

const RAW = 'github: 404 from https://api.github.com/repos/gone/x: Not Found'
const doc = (failed: unknown[]) => ({
  generatedAt: '', labels: { flagged: 'Flagged', failed: 'Stage failed' }, totals: { repoCount: 5, targetCount: 0 },
  work: { known: false, partial: false, yourMove: 0, you: [], inYou: [], convYou: [] },
  watch: { known: false, total: 0, claimed: [], closed: [] },
  checks: { known: true, failed }, health: { known: false, items: [] }, threads: { known: false, items: [] },
  pipeline: { known: false, flagged: [], failed: [] },
  poll: { known: true, intervalSeconds: 3600, failedRepos: failed }, api: { known: false, used: 0, limit: 0, percent: 0 },
})
function open(failed: unknown[]) {
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, status: 200, json: async () => doc(failed) })))
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><ThemeProvider><CheckFailedAlert /></ThemeProvider></QueryClientProvider>)
}
afterEach(() => vi.unstubAllGlobals())
const row = async (name: string) => (await screen.findByText(name)).closest('li')!

describe('the page about failed checks', () => {
  it('a repository links to its page, says why, and has GitHub\'s own text folded with its warning', async () => {
    open([{ name: 'gone/x', url: 'https://github.com/gone/x', error: "GitHub can't find it (renamed, deleted, or private?).", errorRaw: RAW }])
    const r = await row('gone/x')
    expect(within(r).getByRole('link', { name: 'gone/x' }).getAttribute('href')).toBe('https://github.com/gone/x')
    expect(within(r).getByText("GitHub can't find it (renamed, deleted, or private?).")).toBeDefined()
    const box = r.querySelector('details')!
    expect(box.open).toBe(false)
    expect(within(box).getByText(RAW)).toBeDefined()
    expect(box.textContent).toContain('May name private repositories. Read it before you share it.')
  })

  it('what is not a repository has no link', async () => {
    open([{ name: 'PR search', url: '', error: 'GitHub took too long to answer.', errorRaw: 'context deadline exceeded' }])
    expect((await row('PR search')).querySelector('a')).toBeNull()
  })

  it('with nothing more to say there is no second text and no warning; an older server sends neither', async () => {
    open([{ name: 'odd/y', url: 'https://github.com/odd/y', error: 'something nobody has words for', errorRaw: '' }, { name: 'old/z', error: 'x' }])
    expect((await row('odd/y')).querySelector('details')).toBeNull()
    expect((await row('old/z')).querySelector('details')).toBeNull()
    expect(document.body.textContent).not.toContain('May name private repositories')
  })

  it('GitHub\'s text is text: markup in it is shown, never run', async () => {
    open([{ name: 'odd/y', url: 'https://github.com/odd/y', error: 'x', errorRaw: '<img src=x onerror=alert(1)>' }])
    const r = await row('odd/y')
    expect(r.querySelector('img')).toBeNull()
    expect(within(r).getByText('<img src=x onerror=alert(1)>')).toBeDefined()
  })

  it('does not send anyone to hover over something', async () => {
    open([{ name: 'gone/x', url: 'https://github.com/gone/x', error: 'x', errorRaw: RAW }])
    await row('gone/x')
    expect(document.body.textContent).toContain('HelloGitty tries again on the next check.')
    expect(document.body.textContent).not.toMatch(/hover/i)
  })
})
