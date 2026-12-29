import { describe, expect, it, vi } from 'vitest'
import { QueryClient } from '@tanstack/react-query'
import { applyWatch } from './watch'

describe('applyWatch', () => {
  it('tells every list that has the issue, and only about that issue', () => {
    const qc = new QueryClient()
    const again = vi.spyOn(qc, 'invalidateQueries')
    const issues = () => ({ issues: [{ k: 'a/b#1', watched: false }, { k: 'a/b#2', watched: false }], total: 2 })
    qc.setQueryData(['issues', 1, ''], issues())
    qc.setQueryData(['issues', 2, 'crash'], issues())
    qc.setQueryData(['recent-issues'], issues())
    qc.setQueryData(['feed'], { known: true, canWatch: true, rows: [{ key: 'a/b#1', watched: false }, { key: 'a/b#2', watched: false }, { text: 'no key' }] })

    applyWatch(qc, 'a/b#1', true)

    for (const key of [['issues', 1, ''], ['issues', 2, 'crash'], ['recent-issues']]) {
      expect(qc.getQueryData(key)).toEqual({ issues: [{ k: 'a/b#1', watched: true }, { k: 'a/b#2', watched: false }], total: 2 })
    }
    expect((qc.getQueryData(['feed']) as { rows: { watched?: boolean }[] }).rows.map((r) => r.watched)).toEqual([true, false, undefined])
    expect(again).toHaveBeenCalledWith({ queryKey: ['dashboard'] })
  })

  it('a list not read yet stays not read', () => {
    const qc = new QueryClient()
    applyWatch(qc, 'a/b#1', false)
    expect(qc.getQueryData(['recent-issues'])).toBeUndefined()
    expect(qc.getQueryData(['feed'])).toBeUndefined()
  })
})
