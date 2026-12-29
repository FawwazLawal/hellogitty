package overlap

import (
	"slices"
	"strconv"
	"strings"

	"github.com/FawwazLawal/hellogitty/internal/store"
)

// maxPairs is how many pairs are shown for one of your pull requests, those that removed a shared
// file aside; the last says how many more there are.
const maxPairs = 3

// FilePartly is the signal of the row that says a pull request was not checked in full.
const FilePartly = "file-partly"

// IsFileSignal reports whether a row of the overlap table is this check's own: a pair, a mark, or a
// repository read. The rest are reports on issues.
func IsFileSignal(signal string) bool {
	for _, mark := range []string{MarkLanded, MarkGone, MarkQuiet} {
		signal = strings.TrimPrefix(signal, mark)
	}
	return strings.HasPrefix(signal, "file-")
}

// Pair is one of your open pull requests and someone else's change to a file it changes. Its
// Overlap is named by the pair, with the newest thing said about it as its summary.
type Pair struct {
	store.Overlap
	Landed bool // the change is on the base branch
	Gone   bool // it deleted or renamed a shared file
	Quiet  bool // it was there when the check was switched on, and nothing has changed since
}

// Pairs reads the pairs of the pull requests in open, by Key, out of the overlap table's rows: for
// each pull request first those that removed a shared file, then what is news, then what was there
// when the check was switched on, each in the order they were recorded.
func Pairs(rows []store.Overlap, open map[string]bool) []Pair {
	at, news := map[string]int{}, map[string]bool{}
	byPull := map[string][]Pair{}
	var order []string
	for _, o := range rows {
		k := Key(o.Repo, o.Number)
		if !open[k] || !strings.HasPrefix(o.Signal, "file-pr-") && !strings.HasPrefix(o.Signal, "file-commit-") {
			continue
		}
		if byPull[k] == nil {
			order = append(order, k)
		}
		at[k+" "+o.Signal] = len(byPull[k])
		byPull[k] = append(byPull[k], Pair{Overlap: o, Landed: o.Hard})
	}
	for _, o := range rows {
		for _, mark := range []string{MarkLanded, MarkGone, MarkQuiet} {
			signal, ok := strings.CutPrefix(o.Signal, mark)
			k := Key(o.Repo, o.Number)
			i, there := at[k+" "+signal]
			if !ok || !there {
				continue
			}
			p := &byPull[k][i]
			switch mark {
			case MarkLanded:
				p.Landed, p.Hard = true, true
			case MarkGone:
				p.Gone = true
			case MarkQuiet:
				p.Quiet = true
				continue // it says nothing new
			}
			p.Summary, p.URL = o.Summary, o.URL
			if o.ReportedAt.After(p.ReportedAt) {
				news[k+" "+signal] = true
			}
		}
	}
	var out []Pair
	for _, k := range order {
		ps := byPull[k]
		for i := range ps {
			ps[i].Quiet = ps[i].Quiet && !news[k+" "+ps[i].Signal]
		}
		rank := func(p Pair) int {
			switch {
			case p.Gone:
				return 0
			case !p.Quiet:
				return 1
			}
			return 2
		}
		slices.SortStableFunc(ps, func(a, b Pair) int { return rank(a) - rank(b) })
		out = append(out, ps...)
	}
	return out
}

// First keeps every pair that removed a shared file and the first maxPairs of the others, for each
// pull request. The last one kept says how many more there are. It leaves pairs as they are.
func First(pairs []Pair) []Pair {
	left, last := map[string]int{}, map[string]int{}
	var out []Pair
	for _, p := range pairs {
		k := Key(p.Repo, p.Number)
		if !p.Gone {
			if left[k]++; left[k] > maxPairs {
				continue
			}
			last[k] = len(out)
		}
		out = append(out, p)
	}
	for k, i := range last {
		if more := left[k] - maxPairs; more > 0 {
			out[i].Summary += " (and " + strconv.Itoa(more) + " more like this)"
		}
	}
	return out
}

// FilePulls returns your pull requests of the latest RunFiles, by Key.
func (w *Watcher) FilePulls() map[string]bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.pulls
}

// PartlyReports has a row for each pull request the latest run could not check in full.
func (w *Watcher) PartlyReports() []store.Overlap {
	w.mu.Lock()
	defer w.mu.Unlock()
	var keys []string
	for k := range w.partly {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var out []store.Overlap
	for _, k := range keys {
		repo, n, _ := strings.Cut(k, "#")
		number, _ := strconv.Atoi(n)
		out = append(out, store.Overlap{Repo: repo, Number: number, Signal: FilePartly,
			Summary: "Partly checked: not every file or pull request was read, so other people's changes to the same files may be missing here"})
	}
	return out
}
