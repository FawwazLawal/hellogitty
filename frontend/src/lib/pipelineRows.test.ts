import { describe, expect, it } from 'vitest'
import { PART_IDS, countPart, listed, type PipelineRow, type View } from './pipelineRows'

const row = (id: string, over: Partial<PipelineRow> = {}) => ({
  id, state: 'Open', repo: 'a/one', reviewDecision: '', conflict: false, draft: false, requested: false, pending: false, checksFailing: false, approved: false, lastActivity: '', ...over,
})
const rows = [
  row('old', { lastActivity: '2026-12-01T00:00:00Z', reviewDecision: 'CHANGES_REQUESTED', pending: true, conflict: true }),
  row('merged', { state: 'Merged', repo: 'b/two' }),
  row('quiet-1'),
  row('new', { lastActivity: '2026-12-20T00:00:00Z', checksFailing: true, pending: true, repo: 'b/two' }),
  row('closed', { state: 'Closed' }),
  row('quiet-2', { requested: true, approved: true, draft: true }),
]
const ids = (v: Partial<View>) => listed(rows, { state: 'open', part: '', repo: '', dir: 'desc', ...v }).map((r) => r.id)

describe('the pipeline list', () => {
  it('lists open ones as open, and each other state by its name', () => {
    expect(ids({})).toEqual(['new', 'old', 'quiet-1', 'quiet-2'])
    expect(ids({ state: 'merged' })).toEqual(['merged'])
    expect(ids({ state: 'closed' })).toEqual(['closed'])
    expect(ids({ state: 'all' })).toHaveLength(rows.length)
  })

  it('oldest or newest activity first; one with none known is last either way, in the order given', () => {
    expect(ids({ dir: 'asc' })).toEqual(['old', 'new', 'quiet-1', 'quiet-2'])
    expect(ids({ dir: 'desc' })).toEqual(['new', 'old', 'quiet-1', 'quiet-2'])
  })

  it('each part is counted as it is listed, among open ones only', () => {
    const got = Object.fromEntries(PART_IDS.map((part) => [part, ids({ part })]))
    expect(got).toEqual({ changes: ['old'], checks: ['new'], conflicts: ['old'], review: ['quiet-2'], pending: ['new', 'old'], approved: ['quiet-2'], draft: ['quiet-2'] })
    for (const part of PART_IDS) expect(countPart(rows, part), part).toBe(got[part].length)
    expect(countPart([row('x', { state: 'Merged', conflict: true })], 'conflicts')).toBe(0)
    expect(listed([row('x', { state: 'Merged', conflict: true })], { state: 'all', part: 'conflicts', repo: '', dir: 'desc' })).toEqual([])
  })

  it('the repository narrows whatever is listed', () => {
    expect(ids({ repo: 'b/two' })).toEqual(['new'])
    expect(ids({ repo: 'b/two', state: 'all' })).toEqual(['new', 'merged'])
    expect(ids({ repo: 'b/two', part: 'changes' })).toEqual([])
  })

  it('a name that is not a part holds nothing, and never throws', () => {
    for (const name of ['constructor', 'toString', '__proto__', 'bogus']) {
      const part = name as (typeof PART_IDS)[number]
      expect(ids({ part }), name).toEqual([])
      expect(countPart(rows, part), name).toBe(0)
    }
  })
})
