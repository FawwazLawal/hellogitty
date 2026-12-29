import { useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { z } from 'zod'
import { usePageTitle } from '../hooks/usePageTitle'
import { useAddressState } from '../hooks/useAddressState'
import { GitPullRequest, AlertTriangle, ExternalLink } from 'lucide-react'
import { Panel, PanelHeader } from './chrome/Chrome'
import { PART_IDS, STATES, countPart, listed, type Part, type State } from '../lib/pipelineRows'

/**
 * The PR Pipeline page.
 *
 * THE LAYOUT IS THE FIX, and it is not mine. PR #222 reorganised this page
 * after the owner said of the old one: "there's a lot of numbers here that I'm
 * looking at and they do not seem like they're coherent numbers... all the
 * numbers on the top were like open and open twice for some reason". Eleven
 * figures sat as peers; several were subsets of Open, so they summed to
 * nothing, and "Opened" (lifetime) stood beside "Open" (right now) under
 * near-identical labels.
 *
 * The fix separated lifetime totals from what is open now, and demoted the
 * subsets — pending, approved, draft — to filters over the table, where a
 * subset reads as a subset because clicking it narrows the list.
 *
 * Porting this page faithfully therefore means porting that structure. A React
 * version built from a flat list of integers would reintroduce the exact
 * complaint in a new framework, which is the specific trap of converting a page
 * that has already been improved.
 */

const PullRequest = z.object({
  repo: z.string(),
  number: z.number().int(),
  title: z.string(),
  url: z.string(),
  state: z.string(),
  opened: z.string(),
  reviewDecision: z.string(),
  checks: z.string(),
  conflict: z.boolean(),
  draft: z.boolean(),
  unresolvedThreads: z.number().int(),
  requested: z.boolean(),
  /* Derived on the server so filters and counts cannot disagree. */
  pending: z.boolean(),
  checksFailing: z.boolean(),
  approved: z.boolean(),
  /** Empty when the board has nothing to go on — not the same as "no activity". */
  lastActivity: z.string(),
})
type PullRequest = z.infer<typeof PullRequest>

const Stage = z.object({
  abbr: z.string(),
  name: z.string(),
  count: z.number().int(),
})
type Stage = z.infer<typeof Stage>

const PipelineDoc = z.object({
  lifetime: z.object({
    opened: z.number().int(),
    merged: z.number().int(),
    closed: z.number().int(),
    rate: z.string(),
  }),
  openNow: z.object({
    open: z.number().int(),
    pending: z.number().int(),
    approved: z.number().int(),
    draft: z.number().int(),
  }),
  known: z.boolean(),
  error: z.string().optional(),
  pullRequests: z.array(PullRequest),
  repos: z.array(z.string()),
  /** True only when `pipeline_command` is configured and the per-stage board
   * has something to say. Mirrors the templated page's `{{if .HasPipeline}}`. */
  hasPipeline: z.boolean(),
  /** One entry per configured stage, in pipeline order. Empty when
   * `hasPipeline` is false — but the UI should gate on the flag, not on
   * length, so a pipeline configured with zero movement shows as "0 in each
   * stage" rather than disappearing. */
  stages: z.array(Stage),
})

function usePipeline() {
  return useQuery({
    queryKey: ['pipeline'],
    queryFn: async () => {
      const res = await fetch('/app/api/pipeline.json', { headers: { accept: 'application/json' } })
      if (!res.ok) throw new Error(`the pipeline service answered ${res.status}`)
      const parsed = PipelineDoc.safeParse(await res.json())
      if (!parsed.success) {
        const i = parsed.error.issues[0]
        throw new Error(`unexpected shape: ${i.path.join('.') || '(root)'} ${i.message}`)
      }
      return parsed.data
    },
    refetchInterval: 60_000,
    retry: 1,
  })
}

const STATE_LABELS: Record<State, string> = { open: 'Open', all: 'All', merged: 'Merged', closed: 'Closed' }

/** What an open one waits on: the action, and in the tip, whose it is. */
const WAITING: { id: Part; label: string; title: string }[] = [
  { id: 'changes', label: 'Changes requested', title: "You, to address a reviewer's requested changes" },
  { id: 'checks', label: 'Checks failing', title: 'You, to fix a failing check' },
  { id: 'conflicts', label: 'Conflicts', title: 'You, to resolve a merge conflict' },
  { id: 'review', label: 'Review requested', title: 'A requested reviewer still has to look' },
]
const PROGRESS: { id: Part; label: string; title: string }[] = [
  { id: 'pending', label: 'Pending', title: 'Threads to answer, changes requested or checks failing' },
  { id: 'approved', label: 'Approved', title: 'Open and approved — ready to merge' },
  { id: 'draft', label: 'Draft', title: 'Open drafts, not yet ready for review' },
]

/** One lifetime total. Deliberately plainer than a filter chip — it is not clickable. */
function Total({ label, value, accent }: { label: string; value: string; accent?: boolean }) {
  return (
    <div className="flex flex-col gap-0.5">
      <span className="text-[10.5px] uppercase tracking-wide" style={{ color: 'var(--hg-text-muted)' }}>{label}</span>
      <span
        className="font-mono text-[19px] font-bold tabular-nums leading-none"
        style={{ color: accent ? 'var(--hg-accent)' : 'var(--hg-text)' }}
      >
        {value}
      </span>
    </div>
  )
}

/** Relative age from an ISO instant, against a fixed "now" passed in. */
function ageFrom(iso: string, now: number): string {
  if (!iso) return '—'
  const t = Date.parse(iso)
  if (Number.isNaN(t)) return '—'
  const mins = Math.max(0, Math.round((now - t) / 60000))
  if (mins < 60) return `${mins}m`
  const hours = Math.round(mins / 60)
  if (hours < 48) return `${hours}h`
  return `${Math.round(hours / 24)}d`
}

export function PipelinePage() {
  usePageTitle('PR Pipeline · HelloGitty')
  const q = usePipeline()
  const [state, setState] = useAddressState<State>('state', 'open', STATES)
  const [part, setPart] = useAddressState<Part | ''>('show', '', PART_IDS)
  const [dir, setDir] = useAddressState<'asc' | 'desc'>('dir', 'desc', ['asc', 'desc'])
  const [asked, setRepo] = useAddressState<string>('repo', '')

  const d = q.data
  // A repository that is not on the board, from an old link, filters nothing.
  const repo = d?.repos.includes(asked) ? asked : ''
  // One timestamp for the whole render, so two rows cannot disagree about now.
  const now = useMemo(() => Date.now(), [d])
  const rows = useMemo(() => (d ? listed(d.pullRequests, { state, part, repo, dir }) : []), [d, state, part, repo, dir])

  // A part is of the open ones: choosing one shows Open, and choosing a state lets go of it. A second press lets go of it too.
  const choosePart = (next: Part) => { setState('open'); setPart(part === next ? '' : next) }
  const chooseState = (next: State) => { setState(next); setPart('') }
  const count = (id: Part) => (d ? countPart(d.pullRequests, id) : undefined)
  const totals: Record<State, number | undefined> = { open: d?.openNow.open, all: d?.pullRequests.length, merged: d?.lifetime.merged, closed: d?.lifetime.closed }

  return (
    <main className="min-w-0 overflow-x-hidden px-4 pb-24 pt-4">
      <h1 className="mb-3 text-[17px] font-bold" style={{ color: 'var(--hg-text)' }}>PR Pipeline</h1>

      {q.isError && (
        <div role="alert" className="mb-3 flex items-start gap-2 border px-4 py-3 text-[12px]"
          style={{ borderColor: 'var(--hg-danger)', color: 'var(--hg-danger)' }}>
          <AlertTriangle size={14} aria-hidden="true" className="mt-0.5 shrink-0" />
          <span>{q.error.message}</span>
        </div>
      )}

      <div className="flex flex-col gap-3">
        {/*
          LIFETIME. Its own panel, with its own heading, because the owner's
          "open twice" was this group's "Opened" standing beside the next
          group's "Open". Separating them is the whole point.
        */}
        <Panel>
          <PanelHeader title="Lifetime" />
          <div className="flex flex-wrap items-end gap-8 px-4 py-3">
            <Total label="Opened" value={d ? String(d.lifetime.opened) : '—'} />
            <Total label="Merged" value={d ? String(d.lifetime.merged) : '—'} />
            <Total label="Closed without merging" value={d ? String(d.lifetime.closed) : '—'} />
            <Total label="Merge rate" value={d?.lifetime.rate || '—'} accent />
          </div>
          <p className="border-t px-4 py-2 text-[11px] italic" style={{ borderColor: 'var(--hg-line)', color: 'var(--hg-text-muted)' }}>
            Rate is merged ÷ (merged + closed). Open ones don&rsquo;t count yet.
          </p>
        </Panel>

        {d?.hasPipeline && <StagesPanel stages={d.stages} />}

        {/*
          THE PARTS ARE FILTERS, NOT TOTALS. Each narrows the table below,
          which is what makes "a part of Open" legible: you can see the list
          get shorter. Rendered as headline figures beside Open — which is
          what the page used to do — they read as siblings that ought to sum,
          and they never will, because one pull request can be open and
          pending and conflicted at once.
        */}
        <Panel>
          <div className="flex flex-wrap items-center gap-x-8 gap-y-3 px-4 py-3">
            <div className="flex items-center gap-3">
              <span className="font-mono text-[30px] font-bold tabular-nums leading-none" style={{ color: 'var(--hg-accent)' }}>{d?.openNow.open ?? '—'}</span>
              <div>
                <h2 className="text-[13px] font-semibold" style={{ color: 'var(--hg-text)' }}>Open now</h2>
                <p className="text-[11px]" style={{ color: 'var(--hg-text-muted)' }}>Your pull requests still in flight</p>
              </div>
            </div>
            <div role="group" aria-labelledby="pipeline-waiting" className="flex flex-wrap items-center gap-2">
              <span id="pipeline-waiting" className="text-[11px]" style={{ color: 'var(--hg-text-muted)' }}>Of those, waiting on</span>
              {WAITING.map((f) => <FilterButton key={f.id} label={f.label} title={f.title} count={count(f.id)} active={part === f.id} onPress={() => choosePart(f.id)} />)}
            </div>
          </div>
        </Panel>

        <Panel>
          <PanelHeader
            icon={<GitPullRequest size={14} aria-hidden="true" />}
            title="Pull requests"
          >
            <span className="text-[11px]" style={{ color: 'var(--hg-text-muted)' }}>
              {d ? `${rows.length} of ${d.pullRequests.length} shown` : '—'}
            </span>
          </PanelHeader>

          <div className="flex flex-wrap items-center gap-2 border-b px-4 py-2.5" style={{ borderColor: 'var(--hg-line)' }}>
            <div role="group" aria-label="State" className="flex flex-wrap gap-2">
              {STATES.map((id) => <FilterButton key={id} label={STATE_LABELS[id]} count={totals[id]} active={(part ? 'open' : state) === id} onPress={() => chooseState(id)} />)}
            </div>
            <div role="group" aria-label="Of the open ones" className="flex flex-wrap gap-2 sm:border-l sm:pl-2" style={{ borderColor: 'var(--hg-line-strong)' }}>
              {PROGRESS.map((f) => <FilterButton key={f.id} label={f.label} title={f.title} count={count(f.id)} active={part === f.id} onPress={() => choosePart(f.id)} />)}
            </div>

            {d && d.repos.length > 0 && (
              <label className="flex min-w-0 max-w-full items-center gap-1.5 text-[11px] sm:ml-auto" style={{ color: 'var(--hg-text-muted)' }}>
                Repository
                <select
                  value={repo}
                  onChange={(e) => setRepo(e.target.value)}
                  className="min-w-0 max-w-full border px-2 py-1 text-[11.5px]"
                  style={{ background: 'var(--hg-surface-sunken)', borderColor: 'var(--hg-line)', color: 'var(--hg-text)' }}
                >
                  <option value="">All repositories</option>
                  {d.repos.map((r) => <option key={r} value={r}>{r}</option>)}
                </select>
              </label>
            )}
          </div>

          {d && d.pullRequests.length === 0 && (
            <p className="px-4 py-8 text-center text-[12px]" style={{ color: 'var(--hg-text-muted)' }}>
              {d.known ? 'No pull requests in the pipeline.' : 'The pipeline has not run yet.'}
            </p>
          )}

          {rows.length > 0 && (
            <div className="overflow-x-auto">
              <table className="w-full border-collapse text-[12px]">
                <caption className="sr-only">{`${part ? 'Open' : STATE_LABELS[state]} pull requests, ${dir === 'desc' ? 'newest' : 'oldest'} activity first`}</caption>
                <thead>
                  <tr style={{ color: 'var(--hg-text-muted)' }}>
                    <th scope="col" className="px-4 py-2 text-left font-medium">Pull request</th>
                    <th scope="col" className="hidden px-3 py-2 text-left font-medium sm:table-cell">State</th>
                    <th scope="col" className="hidden px-3 py-2 text-right font-medium sm:table-cell">Opened</th>
                    <th scope="col" className="px-3 py-2 text-right font-medium" aria-sort={dir === 'desc' ? 'descending' : 'ascending'}>
                      <button type="button" onClick={() => setDir(dir === 'desc' ? 'asc' : 'desc')} className="whitespace-nowrap font-medium" title={dir === 'desc' ? 'Newest first. Press for oldest first.' : 'Oldest first. Press for newest first.'}>
                        Last activity <span aria-hidden="true">{dir === 'desc' ? '↓' : '↑'}</span>
                      </button>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((pr) => (
                    <tr key={`${pr.repo}#${pr.number}`} className="border-t" style={{ borderColor: 'var(--hg-line)' }}>
                      <th scope="row" className="w-full max-w-0 px-4 py-2 text-left font-normal">
                        <a
                          href={pr.url}
                          target="_blank"
                          rel="noreferrer noopener"
                          className="flex items-center gap-1.5 no-underline hover:underline"
                          style={{ color: 'var(--hg-text)' }}
                        >
                          <span className="truncate">{pr.title}</span>
                          <ExternalLink size={11} aria-hidden="true" className="shrink-0 opacity-50" />
                        </a>
                        <span className="font-mono text-[11px]" style={{ color: 'var(--hg-text-muted)', overflowWrap: 'anywhere' }}>
                          {pr.repo}#{pr.number}
                        </span>
                        {/* A narrow window has no room for the column, so the states sit here instead. */}
                        <StateChips pr={pr} className="mt-1 flex flex-wrap gap-1.5 sm:hidden" />
                      </th>
                      <td className="hidden px-3 py-2 sm:table-cell">
                        <StateChips pr={pr} className="flex w-max max-w-[300px] flex-wrap gap-1.5" />
                      </td>
                      <td className="hidden whitespace-nowrap px-3 py-2 text-right font-mono tabular-nums sm:table-cell" style={{ color: 'var(--hg-text-muted)' }}>{pr.opened || '—'}</td>
                      <td
                        className="px-3 py-2 text-right font-mono tabular-nums"
                        style={{ color: 'var(--hg-text-muted)' }}
                        title={pr.lastActivity || 'The work board has nothing to go on for this one'}
                      >
                        {ageFrom(pr.lastActivity, now)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}

          {d && d.pullRequests.length > 0 && rows.length === 0 && (
            <p className="px-4 py-8 text-center text-[12px]" style={{ color: 'var(--hg-text-muted)' }}>
              Nothing matches that filter.
            </p>
          )}
        </Panel>
      </div>
    </main>
  )
}

/**
 * The per-stage board.
 *
 * Mirrors the templated page's Stages section — a card per configured stage,
 * each linking to `/list?stage=<name>`, which is still a templated route.
 *
 * LAYOUT AT 375PX, decided up front rather than retrofit. The templated grid
 * used `minmax(140px, 1fr)`, which at a 375-wide viewport with 32px of
 * padding leaves room for 2 cards per row — a readable wrap, not a scroll.
 * This grid uses `minmax(130px, 1fr)` so a long stage name still fits on a
 * phone, and the name itself truncates with an ellipsis for anything that
 * doesn't. No horizontal scroll container: a row of seven cards wrapping to
 * four rows on a phone is a cleaner read than a 640px-wide strip the viewer
 * has to swipe through.
 *
 * ZERO IS DIMMED, not hidden. An empty stage is information ("nothing is in
 * build right now") in the same way a 0-column on a stacked bar chart is; a
 * disappearing column changes the shape of the row without saying what
 * happened. The templated page uses `.zero` for the same reason.
 */
function StagesPanel({ stages }: { stages: Stage[] }) {
  return (
    <Panel>
      <PanelHeader title="Stages">
        <span className="text-[11px]" style={{ color: 'var(--hg-text-muted)' }}>
          {stages.length} stage{stages.length === 1 ? '' : 's'}
        </span>
      </PanelHeader>
      <ul
        className="grid gap-2 px-4 py-3"
        style={{ gridTemplateColumns: 'repeat(auto-fit, minmax(130px, 1fr))' }}
      >
        {stages.map((s) => (
          <li key={s.name} className="min-w-0">
            <a
              href={`/list?stage=${encodeURIComponent(s.name)}`}
              className="flex flex-col items-center justify-center gap-1 border px-3 py-3 text-center no-underline"
              style={{
                background: 'var(--hg-surface)',
                borderColor: 'var(--hg-line)',
                color: 'var(--hg-text)',
              }}
            >
              <span
                className="font-mono text-[22px] font-bold tabular-nums leading-none"
                style={{ color: s.count === 0 ? 'var(--hg-text-muted)' : 'var(--hg-text)' }}
              >
                {s.count}
              </span>
              <span
                className="w-full truncate text-[11px]"
                title={s.name}
                style={{ color: 'var(--hg-text-muted)' }}
              >
                {s.name}
              </span>
            </a>
          </li>
        ))}
      </ul>
    </Panel>
  )
}

function FilterButton({ label, count, title, active, onPress }: { label: string; count: number | undefined; title?: string; active: boolean; onPress: () => void }) {
  return (
    <button
      type="button"
      aria-pressed={active}
      title={title}
      onClick={onPress}
      className="flex items-center gap-1.5 border px-2.5 py-1 text-[11.5px] transition-colors"
      style={{
        background: active ? 'var(--hg-accent-fill)' : 'var(--hg-surface)',
        borderColor: active ? 'var(--hg-accent-fill)' : 'var(--hg-line-strong)',
        color: active ? 'var(--hg-accent-ink)' : 'var(--hg-text-muted)',
      }}
    >
      {label}
      <span className="font-mono tabular-nums">{count ?? '—'}</span>
    </button>
  )
}

/** Every state carries a word, never a colour alone. */
function StateChips({ pr, className }: { pr: PullRequest; className: string }) {
  return (
    <span className={className}>
      {pr.state !== 'Open' && <Chip label={pr.state} tone={pr.state === 'Merged' ? 'success' : 'muted'} />}
      {pr.reviewDecision === 'CHANGES_REQUESTED' && <Chip label="Changes requested" tone="warning" />}
      {pr.draft && <Chip label="Draft" tone="muted" />}
      {pr.approved && <Chip label="Approved" tone="success" />}
      {pr.checksFailing && <Chip label="Checks failing" tone="danger" />}
      {pr.conflict && <Chip label="Conflicts" tone="warning" />}
      {pr.unresolvedThreads > 0 && <Chip label={`${pr.unresolvedThreads} thread${pr.unresolvedThreads === 1 ? '' : 's'}`} tone="warning" />}
      {pr.requested && <Chip label="Review requested" tone="muted" />}
    </span>
  )
}

function Chip({ label, tone }: { label: string; tone: 'success' | 'danger' | 'warning' | 'muted' }) {
  const colour = {
    success: 'var(--hg-success)',
    danger: 'var(--hg-danger)',
    warning: 'var(--hg-warning)',
    muted: 'var(--hg-text-muted)',
  }[tone]
  return (
    <span className="whitespace-nowrap border px-1.5 py-0.5 text-[10.5px]" style={{ borderColor: colour, color: colour }}>
      {label}
    </span>
  )
}
