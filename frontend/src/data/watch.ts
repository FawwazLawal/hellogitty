import { useCallback } from 'react'
import { useQueryClient, type QueryClient } from '@tanstack/react-query'
import type { FeedDoc } from './feed'
import { DASHBOARD_QUERY_KEY } from './dashboard'

/** What a list needs to draw the eye on its rows. A list given none draws none. */
export type WatchControl = {
  /** The session's token; undefined while it is being read, and the eyes wait for it. */
  token: string | undefined
  onToggled: (key: string, watched: boolean) => void
}

type IssueList = { issues: { k: string; watched: boolean }[] }

const flip = <T extends IssueList>(key: string, watched: boolean) => (doc: T | undefined) =>
  doc && { ...doc, issues: doc.issues.map((i) => (i.k === key ? { ...i, watched } : i)) }

/**
 * An issue the server has just started or stopped watching is on several
 * lists at once. Each one held in memory is told now; without it an eye
 * snaps back until that list's next refresh, and two lists on the dashboard
 * disagree. The dashboard's own document lists what is watched, so it is
 * read again.
 */
export function applyWatch(qc: QueryClient, key: string, watched: boolean): void {
  qc.setQueriesData<IssueList>({ queryKey: ['issues'] }, flip(key, watched))
  qc.setQueriesData<IssueList>({ queryKey: ['recent-issues'] }, flip(key, watched))
  qc.setQueryData<FeedDoc>(['feed'], (doc) => doc && { ...doc, rows: doc.rows.map((r) => (r.key === key ? { ...r, watched } : r)) })
  void qc.invalidateQueries({ queryKey: DASHBOARD_QUERY_KEY })
}

export function useApplyWatch(): (key: string, watched: boolean) => void {
  const qc = useQueryClient()
  return useCallback((key: string, watched: boolean) => applyWatch(qc, key, watched), [qc])
}
