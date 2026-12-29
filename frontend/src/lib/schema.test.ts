import { describe, expect, it } from 'vitest'
import { SettingsDoc } from '../data/settings'
import { z } from './schema'

describe('the schema library', () => {
  it('says what was wrong in words, which the pages quote', () => {
    const got = z.object({ rows: z.array(z.object({ n: z.int() })) }).safeParse({ rows: [{ n: 'x' }] })
    expect(got.error!.issues[0].path.join('.')).toBe('rows.0.n')
    expect(got.error!.issues[0].message).toBe('Invalid input: expected number, received string')
  })

  it('fills in what an older server leaves out, and still refuses a wrong kind', () => {
    const polling = SettingsDoc.shape.polling
    const old = { intervalMinutes: 60, workIntervalMinutes: 5, lastPollUtc: '', nextPollUtc: '', known: false, lastCycleMs: 0 }
    expect(polling.safeParse(old).data?.lastPollUnix).toBe(0)
    expect(polling.safeParse({ ...old, lastPollUnix: 7 }).data?.lastPollUnix).toBe(7)
    expect(polling.safeParse({ ...old, lastPollUnix: 1.5 }).success).toBe(false)
  })

  it('comes in here only: the full build beside it would bring its weight back', () => {
    const files = import.meta.glob('../**/*.{ts,tsx}', { query: '?raw', import: 'default', eager: true }) as Record<string, string>
    const from = Object.entries(files).filter(([, s]) => /from ['"]zod(\/[^'"]*)?['"]/.test(s)).map(([f]) => f)
    expect(Object.keys(files).length).toBeGreaterThan(50)
    expect(from).toEqual(['./schema.ts'])
  })
})
