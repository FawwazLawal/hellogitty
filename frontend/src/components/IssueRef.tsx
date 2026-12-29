/**
 * "owner/name#123" on one line of a panel. A long repository name gives way
 * in the middle of the reference, never the number, and never pushes the rest
 * of the row out of the panel; the whole of it is in the tooltip.
 */
export function IssueRef({ repo, number }: { repo: string; number: number }) {
  return (
    <span className="flex min-w-0 max-w-[60%] shrink-0" style={{ color: 'var(--hg-text-muted)' }} title={`${repo}#${number}`}>
      <span className="truncate">{repo}</span>
      <span className="shrink-0">#{number}</span>
    </span>
  )
}
