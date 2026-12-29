import { useMutation, useQueryClient } from '@tanstack/react-query'
import { DASHBOARD_QUERY_KEY } from './dashboard'

/**
 * How the server names an item when it is dismissed or restored: `owner/name#123`, the repository in lower case
 * (attention.go, rowKey). A row's own `key` is for telling rows apart and is written differently, so it is never sent:
 * the server would answer that all is well and change nothing.
 */
export function workKey(row: { repo: string; number: number }): string {
  return `${row.repo.toLowerCase()}#${row.number}`
}

/** What a list needs to draw Dismiss on its rows. A list given none draws none. */
export type DismissControl = {
  /** The session's token; undefined while it is being read, and the buttons wait for it. */
  token: string | undefined
}

/** Sets an item of your work aside, or brings it back. Both lists that show it are read again. */
export function useWorkMark(token: string | undefined, action: 'dismiss' | 'restore') {
  const qc = useQueryClient()
  const done = action === 'dismiss' ? 'dismissed' : 'restored'
  return useMutation({
    mutationFn: async (row: { repo: string; number: number }) => {
      if (!token) throw new Error(`It could not be ${done}: this session cannot change your work (reload the page)`)
      const res = await fetch(`/work/${action}`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'content-type': 'application/json', 'X-HelloGitty-Token': token },
        body: JSON.stringify({ key: workKey(row) }),
      })
      if (!res.ok) throw new Error(`It could not be ${done}: ${(await res.text()).trim() || `the server answered ${res.status}`}`)
    },
    // Awaited, so a button stays pressed until the lists are without the row.
    onSuccess: () => Promise.all([
      qc.invalidateQueries({ queryKey: ['work'] }),
      qc.invalidateQueries({ queryKey: DASHBOARD_QUERY_KEY }),
    ]),
  })
}
