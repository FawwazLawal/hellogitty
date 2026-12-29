/**
 * Which pull requests the pipeline page lists, and in what order.
 *
 * The document carries every one of them, merged and closed included. The
 * page used to draw them all under "Open now".
 */

export const STATES = ['open', 'all', 'merged', 'closed'] as const
export type State = (typeof STATES)[number]

export type PipelineRow = {
  state: string
  repo: string
  reviewDecision: string
  conflict: boolean
  draft: boolean
  requested: boolean
  pending: boolean
  checksFailing: boolean
  approved: boolean
  lastActivity: string
}

/** Parts of what is open, by what they wait on or how far they are. One pull request can be in several, so they never add up. */
export const PART_IDS = ['changes', 'checks', 'conflicts', 'review', 'pending', 'approved', 'draft'] as const
export type Part = (typeof PART_IDS)[number]

/** Each name is written out, never looked up: a part can come from the address, and one that isn't here holds nothing. */
function inPart(r: PipelineRow, part: Part): boolean {
  switch (part) {
    case 'changes': return r.reviewDecision === 'CHANGES_REQUESTED'
    case 'checks': return r.checksFailing
    case 'conflicts': return r.conflict
    case 'review': return r.requested
    case 'pending': return r.pending
    case 'approved': return r.approved
    case 'draft': return r.draft
    default: return false
  }
}

const isOpen = (r: PipelineRow) => r.state === 'Open'

export function countPart(rows: readonly PipelineRow[], part: Part): number {
  return rows.filter((r) => isOpen(r) && inPart(r, part)).length
}

export type View = { state: State; part: Part | ''; repo: string; dir: 'asc' | 'desc' }

/** A part is of the open ones, so choosing one lists open ones only, whatever state the address asks for beside it. */
export function listed<R extends PipelineRow>(rows: readonly R[], { state, part, repo, dir }: View): R[] {
  const kept = rows.filter((r) => {
    if (repo && r.repo !== repo) return false
    if (part) return isOpen(r) && inPart(r, part)
    return state === 'all' || r.state.toLowerCase() === state
  })
  // Unknown is not old: one with no known activity goes last either way, in the order the server gave.
  const at = (r: R) => { const t = Date.parse(r.lastActivity); return Number.isNaN(t) ? null : t }
  return kept
    .map((r, i) => ({ r, i, t: at(r) }))
    .sort((a, b) => {
      if (a.t === null || b.t === null) return a.t === b.t ? a.i - b.i : a.t === null ? 1 : -1
      return (dir === 'asc' ? a.t - b.t : b.t - a.t) || a.i - b.i
    })
    .map((x) => x.r)
}
