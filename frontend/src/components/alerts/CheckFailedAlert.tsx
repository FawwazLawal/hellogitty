import { AlertTriangle } from 'lucide-react'
import { useAlerts, type AlertFailedRepo } from '../../data/alerts'
import { AlertPage, type Stat } from '../AlertPage'
import { AlertList, EmptyNote } from './parts'
import { usePageTitle } from '../../hooks/usePageTitle'

/** /alerts/check-failed — repositories whose last poll failed. */
export function CheckFailedAlert() {
  usePageTitle('Check failed · HelloGitty')
  const q = useAlerts()
  const d = q.data
  const c = d?.checks

  const stats: Stat[] = c
    ? [
        {
          label: 'Failed checks',
          value: c.failed.length,
          known: c.known,
          tone: c.failed.length > 0 ? 'caution' : 'neutral',
        },
        { label: 'Total tracked', value: d!.totals.repoCount, known: true },
      ]
    : []

  return (
    <AlertPage
      title="Check failed"
      subtitle="Repositories and services that failed their last check — HelloGitty will retry on the next poll."
      known={!!c?.known}
      notFetchedNote="No poll has completed yet. Once the first check runs, any that failed will appear here."
      stats={stats}
      sections={
        c && c.known
          ? [
              {
                key: 'failed',
                heading: `Failed repositories (${c.failed.length})`,
                body:
                  c.failed.length === 0 ? (
                    <EmptyNote>All checks passed.</EmptyNote>
                  ) : (
                    <AlertList>
                      {c.failed.map((f) => <FailedRow key={f.name} f={f} />)}
                    </AlertList>
                  ),
              },
            ]
          : []
      }
      recovery={
        <p>
          HelloGitty tries again on the next check.
        </p>
      }
      loading={q.isPending}
      error={q.error ? q.error.message : null}
      onRetry={() => void q.refetch()}
    />
  )
}

/**
 * One failed check: what it was, why in plain words, and GitHub's own text for
 * a bug report. That text is somebody else's and may be long, so it is plain
 * text that wraps and stays folded, with a warning beside it: it can name a
 * private repository.
 */
function FailedRow({ f }: { f: AlertFailedRepo }) {
  return (
    <li className="border-b px-4 py-2.5 last:border-b-0" style={{ borderColor: 'var(--hg-line)' }}>
      {f.url ? (
        <a
          href={f.url}
          target="_blank"
          rel="noreferrer noopener"
          className="text-[12.5px] font-medium no-underline hover:underline"
          style={{ color: 'var(--hg-text)', overflowWrap: 'anywhere' }}
        >
          {f.name}
        </a>
      ) : (
        <span className="text-[12.5px] font-medium" style={{ color: 'var(--hg-text)', overflowWrap: 'anywhere' }}>{f.name}</span>
      )}
      {f.error && (
        <p className="mt-1 flex items-start gap-1.5 text-[11.5px]" style={{ color: 'var(--hg-danger)' }}>
          <AlertTriangle size={12} aria-hidden="true" className="mt-0.5 shrink-0" />
          <span className="min-w-0" style={{ overflowWrap: 'anywhere' }}>{f.error}</span>
        </p>
      )}
      {f.errorRaw && (
        <details className="mt-1 text-[11.5px]" style={{ color: 'var(--hg-text-muted)' }}>
          <summary className="cursor-pointer">GitHub&rsquo;s own text<span className="sr-only"> for {f.name}</span></summary>
          <p className="mt-1 font-mono text-[11px]" style={{ color: 'var(--hg-text)', overflowWrap: 'anywhere', whiteSpace: 'pre-wrap' }}>{f.errorRaw}</p>
          <p className="mt-1">May name private repositories. Read it before you share it.</p>
        </details>
      )}
    </li>
  )
}
