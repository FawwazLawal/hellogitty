package inbox

import (
	"strconv"
	"strings"

	"github.com/FawwazLawal/hellogitty/internal/overlap"
)

// KindFileOverlap is someone else's change to a file that one of your open pull requests changes:
// another open pull request, or a commit on the base branch.
const KindFileOverlap = "pr_file_overlap"

// WithFileOverlaps adds one entry for each pair of your open pull request and someone else's
// change. The entry keeps its id while the pair lasts. It is high priority when the change deleted
// or renamed a shared file, or when it has landed and GitHub reports that your pull request, in
// conflicts by overlap.Key, no longer merges. What overlapped already when the check was switched
// on is left out, unless it removed a shared file, and does not count against the few that are shown.
func WithFileOverlaps(entries []Entry, pairs []overlap.Pair, conflicts map[string]bool) []Entry {
	var news []overlap.Pair
	for _, p := range pairs {
		if !p.Quiet || p.Gone {
			news = append(news, p)
		}
	}
	out := entries
	for _, p := range overlap.First(news) {
		e := Entry{ID: "hg-" + slug(p.Repo) + "-" + strconv.Itoa(p.Number) + "-" + strings.ToLower(p.Signal), Kind: KindFileOverlap,
			Repo: p.Repo, Number: p.Number, URL: p.URL, Actor: p.Actor, OccurredAt: p.OccurredAt.UTC(), Summary: p.Summary}
		if p.Gone || p.Landed && conflicts[overlap.Key(p.Repo, p.Number)] {
			e.Priority = "high"
		}
		out = append(out, e)
	}
	return Sorted(out)
}
