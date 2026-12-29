package overlap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/github"
	"github.com/FawwazLawal/hellogitty/internal/store"
)

// Limits of one look at a repository. Each run says when it met one, so what was not read is
// never taken for "no overlap".
const (
	otherPRs    = 50  // the other open pull requests looked at, most recently updated first
	filesPerPR  = 100 // the files read of one pull request
	watchedPath = 20  // the files of yours whose history on the base branch is read
	perPath     = 5   // the commits read for one file
	crowd       = 5   // a file that so many other open pull requests change is everyone's
)

// Pull is one of your open pull requests.
type Pull struct {
	Repo      string
	Number    int
	CreatedAt time.Time
}

// Change is someone else's change to a file that one of your pull requests changes: an open pull
// request, or a commit that has landed on the base branch.
type Change struct {
	PR     int    // the pull request, or the one the commit came with; 0 for a commit without one
	Commit string // the commit, once the change has landed
	Title  string
	URL    string
	Author string
	At     time.Time // opened, or landed
	Files  []string  // the shared files, sorted
	Gone   []string  // those of them it deleted or renamed, sorted
	Crowd  bool      // the shared files are all files everyone changes, and none is gone
}

// Landed reports whether the change is on the base branch.
func (c Change) Landed() bool { return c.Commit != "" }

// FileSignal names the pair of your pull request and c in the overlap table. A pull request keeps
// its name when it lands, so the pair stays one pair.
func (c Change) FileSignal() string {
	if c.PR > 0 {
		return "file-pr-" + strconv.Itoa(c.PR)
	}
	return "file-commit-" + c.Commit
}

// Marks recorded beside a pair, each once. A report is never rewritten, so what becomes true of a
// pair later is a row of its own, named by the mark and the pair.
const (
	MarkLanded = "landed-" // the other pull request has landed
	MarkGone   = "gone-"   // the change deleted or renamed a shared file
	MarkQuiet  = "quiet-"  // it was there when this check was switched on: shown, not announced
	MarkCrowd  = "crowd-"  // it shares only files that everyone changes: not shown
	MarkShares = "shares-" // it did, and now shares another file too: shown again
)

func (c Change) marks(quiet bool) []string {
	var out []string
	if c.Landed() && c.PR > 0 {
		out = append(out, MarkLanded)
	}
	if len(c.Gone) > 0 {
		out = append(out, MarkGone)
	}
	if quiet {
		out = append(out, MarkQuiet)
	}
	return out
}

// Summary is the report's text: who changed what, and which files both change.
func (c Change) Summary() string {
	files := named(c.Files)
	if len(c.Gone) > 0 {
		files += "; deleted or renamed: " + named(c.Gone)
	}
	by := ""
	if c.Author != "" {
		by = " by @" + c.Author
	}
	switch {
	case c.Landed() && c.PR > 0:
		return "Merged pull request #" + strconv.Itoa(c.PR) + by + " changed files your pull request changes (" + files + "): " + clip(c.Title, 100)
	case c.Landed():
		return "Commit " + c.Commit[:min(7, len(c.Commit))] + by + " changed files your pull request changes (" + files + "): " + clip(c.Title, 100)
	}
	return "Open pull request #" + strconv.Itoa(c.PR) + by + " changes files your pull request changes (" + files + "): " + clip(c.Title, 100)
}

// named lists up to three files, or says how many there are and names three.
func named(files []string) string {
	if n := len(files); n > 3 {
		return strconv.Itoa(n) + " files, " + strings.Join(files[:3], ", ") + " among them"
	}
	return strings.Join(files, ", ")
}

// everyones matches files most changes in a repository touch, so sharing one says nothing.
var everyones = regexp.MustCompile(`(?i)^(changelog|changes|history|news|releases?)(\.[a-z]+)?$|^(package-lock\.json|npm-shrinkwrap\.json|yarn\.lock|pnpm-lock\.yaml|cargo\.lock|go\.sum|poetry\.lock|uv\.lock|pipfile\.lock|gemfile\.lock|composer\.lock|flake\.lock)$`)

func isEveryones(file string) bool { return everyones.MatchString(path.Base(file)) }

// telling keeps the files worth matching on.
func telling(files []string) []string {
	return slices.DeleteFunc(slices.Clone(files), isEveryones)
}

// crowded lists the files that at least crowd of the open pull requests in others change, whoever
// they are by, except login.
func crowded(others []otherNode, login string) map[string]bool {
	n := map[string]int{}
	for _, o := range others {
		if strings.EqualFold(o.Author.name(), login) {
			continue
		}
		for _, f := range o.Files.paths() {
			n[f]++
		}
	}
	out := map[string]bool{}
	for f, c := range n {
		if c >= crowd {
			out[f] = true
		}
	}
	return out
}

// busyFiles adds to busy the files of repo that were everyone's before, and records the new ones. A
// file stays so when fewer pull requests change it for a while: they would all read as new otherwise.
func (w *Watcher) busyFiles(repo string, busy map[string]bool, known map[string]bool, now time.Time) map[string]bool {
	k := Key(repo, 0) + " " + fileBusy
	for f := range busy {
		if !known[k+f] {
			if err := w.Store.AddOverlap(store.Overlap{Repo: repo, Signal: fileBusy + f, OccurredAt: now, ReportedAt: now}); err != nil {
				continue // it is recorded at a later run
			}
			known[k+f] = true
		}
	}
	for s := range known {
		if f, ok := strings.CutPrefix(s, k); ok {
			busy[f] = true
		}
	}
	return busy
}

// onlyCrowd reports whether files has nothing but files everyone changes.
func onlyCrowd(files []string, busy map[string]bool) bool {
	return !slices.ContainsFunc(files, func(f string) bool { return !busy[f] })
}

// sharedFiles lists the files in both a and b, sorted.
func sharedFiles(a, b []string) []string {
	in := map[string]bool{}
	for _, f := range b {
		in[f] = true
	}
	var out []string
	for _, f := range telling(a) {
		if in[f] {
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// fileRead marks a repository as read in full once; its row has no pull request's number.
const fileRead = "file-read"

// fileBusy, with a path, marks a file of a repository as one that everyone changes.
const fileBusy = "file-busy:"

// FilesResult is what one run of RunFiles did.
type FilesResult struct {
	Checked   int             // your pull requests GitHub answered for
	Reported  []store.Overlap // new reports, the landed marks left out
	Limits    []string        // what was not read, in words
	Busy      []string        // the files left out because everyone changes them, by repository
	Requests  int
	Cost      int
	Remaining int
}

type fileNodes struct {
	TotalCount int `json:"totalCount"`
	Nodes      []struct {
		Path   string `json:"path"`
		Change string `json:"changeType"` // asked for your files only
	} `json:"nodes"`
}

// onBase lists the files that were on the base branch when the pull request was opened under the
// name it uses, so one that is missing there now was deleted or renamed since.
func (n fileNodes) onBase() map[string]bool {
	out := map[string]bool{}
	for _, f := range n.Nodes {
		if f.Change == "MODIFIED" || f.Change == "CHANGED" || f.Change == "DELETED" {
			out[f.Path] = true
		}
	}
	return out
}

// watched lists the files whose history is read, those worth matching on first: of the files
// everyone changes, only the ones that can go missing.
func (n fileNodes) watched() []string {
	all, base := n.paths(), n.onBase()
	return append(telling(all), slices.DeleteFunc(all, func(f string) bool { return !isEveryones(f) || !base[f] })...)
}

func (n fileNodes) paths() []string {
	out := make([]string, 0, len(n.Nodes))
	for _, f := range n.Nodes {
		out = append(out, f.Path)
	}
	return out
}

// PartlyChecked reports whether the last run could not look at everything for that pull request, so
// finding nothing there does not mean there is nothing.
func (w *Watcher) PartlyChecked(repo string, number int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.partly[Key(repo, number)]
}

type otherNode struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"createdAt"`
	Base      string    `json:"baseRefName"`
	Author    *who      `json:"author"`
	Files     fileNodes `json:"files"`
}

type commitNode struct {
	OID    string    `json:"oid"`
	Title  string    `json:"messageHeadline"`
	URL    string    `json:"url"`
	At     time.Time `json:"committedDate"`
	Author struct {
		User *who `json:"user"`
	} `json:"author"`
	PRs struct {
		Nodes []struct {
			Number     int    `json:"number"`
			Title      string `json:"title"`
			URL        string `json:"url"`
			Author     *who   `json:"author"`
			Repository struct {
				NameWithOwner string `json:"nameWithOwner"`
			} `json:"repository"`
		} `json:"nodes"`
	} `json:"associatedPullRequests"`
}

const commitFields = `nodes { oid messageHeadline url committedDate author { user { login __typename } }
        associatedPullRequests(first: 1) { nodes { number title url author { login __typename } repository { nameWithOwner } } } }`

// historyOf asks for the commits on p's base branch, since p was opened, that changed each of paths,
// under the aliases h0, h1 and so on, and whether the file is still there, under f0, f1.
func historyOf(p Pull, paths []string) string {
	var q strings.Builder
	q.WriteString("baseRef { target { ... on Commit {\n")
	for j, f := range paths[:min(len(paths), watchedPath)] {
		name, _ := json.Marshal(f) // GraphQL reads JSON's escapes, not all of Go's
		fmt.Fprintf(&q, "      f%d: file(path: %s) { oid }\n", j, name)
		fmt.Fprintf(&q, "      h%d: history(first: %d, path: %s, since: %q) { %s }\n", j, perPath, name, p.CreatedAt.UTC().Format(time.RFC3339), commitFields)
	}
	q.WriteString("    } } }")
	return q.String()
}

// RunFiles looks for other people's changes to the files your open pull requests change, and
// records each pair of your pull request and another change once. It asks once per repository. The
// history needs the names of your files, which are remembered from the run before; a pull request
// that is new, or whose files changed, costs its repository a second request.
func (w *Watcher) RunFiles(ctx context.Context, login string, pulls []Pull) (FilesResult, error) {
	now := time.Now().UTC()
	if w.Now != nil {
		now = w.Now()
	}
	var res FilesResult
	rows, err := w.Store.Overlaps()
	if err != nil {
		return res, err
	}
	known := map[string]bool{}
	for _, o := range rows {
		known[Key(o.Repo, o.Number)+" "+o.Signal] = true
		if o.Signal == fileRead {
			known["read "+strings.ToLower(o.Repo)] = true
		}
	}

	byRepo, given := map[string][]Pull{}, map[string]bool{}
	var order []string
	for _, p := range pulls {
		if !safeName.MatchString(p.Repo) || p.Number <= 0 {
			continue
		}
		k := strings.ToLower(p.Repo)
		if byRepo[k] == nil {
			order = append(order, k)
		}
		byRepo[k] = append(byRepo[k], p)
		given[Key(p.Repo, p.Number)] = true
	}

	// What overlaps already when this check first runs is recorded quietly: for each repository,
	// the pull requests that were open then, at its first complete answer.
	began, err := w.Store.FirstSeen("file-overlap", now)
	if err != nil {
		return res, err
	}

	var errs []error
	paths, partly, crowds := map[string][]string{}, map[string]bool{}, map[string]int{}
	for _, k := range order {
		found, err := w.repoChanges(ctx, login, byRepo[k], paths, partly, crowds, known, now, &res)
		first := !known["read "+k]
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", byRepo[k][0].Repo, err))
		} else if first {
			o := store.Overlap{Repo: byRepo[k][0].Repo, Signal: fileRead, OccurredAt: now, ReportedAt: now}
			if err := w.Store.AddOverlap(o); err != nil {
				errs = append(errs, err)
			}
		}
		for _, p := range byRepo[k] {
			for _, c := range found[p.Number] {
				if err := w.record(p, c, first && !p.CreatedAt.After(began), now, known, &res); err != nil {
					errs = append(errs, err)
				}
			}
		}
	}
	w.mu.Lock()
	w.paths, w.partly, w.crowds, w.pulls = paths, partly, crowds, given // pull requests that are gone are forgotten
	w.mu.Unlock()
	return res, errors.Join(errs...)
}

// record adds the pair to the table the first time it is seen, and each mark the first time it is
// true.
func (w *Watcher) record(p Pull, c Change, quiet bool, now time.Time, known map[string]bool, res *FilesResult) error {
	o := store.Overlap{Repo: p.Repo, Number: p.Number, Signal: c.FileSignal(), Hard: c.Landed(), Actor: c.Author, URL: c.URL,
		Summary: c.Summary(), OccurredAt: c.At, ReportedAt: now}
	pair, k := o.Signal, Key(p.Repo, p.Number)+" "
	if c.Crowd {
		// A pair that was recorded before this rule, or before the file got busy, is taken off.
		if known[k+pair] && !known[k+MarkCrowd+pair] && !known[k+MarkShares+pair] {
			o.Signal = MarkCrowd + pair
			known[k+o.Signal] = true
			return w.Store.AddOverlap(o)
		}
		return nil
	}
	signals := []string{pair}
	if known[k+MarkCrowd+pair] {
		signals = append(signals, MarkShares+pair)
	}
	for _, m := range c.marks(quiet && !known[k+pair]) {
		signals = append(signals, m+pair)
	}
	for _, s := range signals {
		if known[k+s] {
			continue
		}
		o.Signal = s
		if err := w.Store.AddOverlap(o); err != nil {
			return err
		}
		known[k+s] = true
		if s == pair {
			res.Reported = append(res.Reported, o)
		}
	}
	return nil
}

// repoChanges asks one repository about your pull requests there. The changes are by the number of
// your pull request. next receives the files each one changes, for the next run, and partly the ones
// that were not looked at in full. crowds receives how many files of each one everyone changes.
func (w *Watcher) repoChanges(ctx context.Context, login string, ps []Pull, next map[string][]string, partly map[string]bool, crowds map[string]int, known map[string]bool, now time.Time, res *FilesResult) (map[int][]Change, error) {
	owner, name, _ := strings.Cut(ps[0].Repo, "/")
	w.mu.Lock()
	remembered := map[int][]string{}
	for _, p := range ps {
		if f, ok := w.paths[Key(p.Repo, p.Number)]; ok {
			remembered[p.Number] = f
			next[Key(p.Repo, p.Number)] = f // kept if this run cannot read them
		}
	}
	w.mu.Unlock()

	var q strings.Builder
	fmt.Fprintf(&q, "query {\n  rateLimit { cost remaining }\n  repo: repository(owner: %q, name: %q) {\n", owner, name)
	fmt.Fprintf(&q, "    others: pullRequests(states: OPEN, first: %d, orderBy: {field: UPDATED_AT, direction: DESC}) { totalCount\n"+
		"      nodes { number title url createdAt baseRefName author { login __typename } files(first: %d) { totalCount nodes { path } } } }\n", otherPRs, filesPerPR)
	for i, p := range ps {
		history := ""
		if f := remembered[p.Number]; len(f) > 0 {
			history = historyOf(p, f)
		}
		fmt.Fprintf(&q, "    p%d: pullRequest(number: %d) { baseRefName files(first: %d) { totalCount nodes { path changeType } } %s }\n", i, p.Number, filesPerPR, history)
	}
	q.WriteString("  }\n}")
	got, err := w.askRepo(ctx, q.String(), res)
	if err != nil || got.partial != nil {
		for _, p := range ps {
			partly[Key(p.Repo, p.Number)] = true
		}
	}
	if err != nil {
		return nil, err
	}
	partial := got.partial

	var others struct {
		TotalCount int         `json:"totalCount"`
		Nodes      []otherNode `json:"nodes"`
	}
	json.Unmarshal(got.fields["others"], &others)
	if others.TotalCount > otherPRs {
		res.Limits = append(res.Limits, fmt.Sprintf("%s: %d of %d open pull requests", ps[0].Repo, otherPRs, others.TotalCount))
	}

	busy := w.busyFiles(ps[0].Repo, crowded(others.Nodes, login), known, now)
	left := map[string]bool{} // the busy files of yours, for the log
	defer func() {
		if len(left) > 0 {
			names := slices.Sorted(maps.Keys(left))
			res.Busy = append(res.Busy, ps[0].Repo+": "+named(names))
		}
	}()
	out := map[int][]Change{}
	mine, onBase := map[int][]string{}, map[int]map[string]bool{}
	var again []int
	for i, p := range ps {
		pr := pullAt(got.fields, i)
		if pr.Files == nil {
			partly[Key(p.Repo, p.Number)] = true
			continue // GitHub did not answer for it this time
		}
		res.Checked++
		if others.TotalCount > otherPRs || pr.Files.TotalCount > filesPerPR || len(pr.Files.watched()) > watchedPath {
			partly[Key(p.Repo, p.Number)] = true
		}
		if pr.Files.TotalCount > filesPerPR {
			res.Limits = append(res.Limits, fmt.Sprintf("%s#%d: %d of its %d files", p.Repo, p.Number, filesPerPR, pr.Files.TotalCount))
		}
		files, base := pr.Files.watched(), pr.Files.onBase()
		mine[p.Number], next[Key(p.Repo, p.Number)] = files, files
		onBase[p.Number] = base
		for _, f := range telling(files) {
			if busy[f] {
				left[f] = true
				crowds[Key(p.Repo, p.Number)]++
			}
		}
		if len(files) > watchedPath {
			res.Limits = append(res.Limits, fmt.Sprintf("%s#%d: the history of %d of its %d files", p.Repo, p.Number, watchedPath, len(files)))
		}
		for _, o := range others.Nodes {
			if strings.EqualFold(o.Author.name(), login) || o.Author.bot() || o.Base != pr.Base {
				continue
			}
			if s := sharedFiles(files, o.Files.paths()); len(s) > 0 {
				out[p.Number] = append(out[p.Number], Change{PR: o.Number, Title: o.Title, URL: o.URL, Author: o.Author.name(), At: o.CreatedAt, Files: s, Crowd: onlyCrowd(s, busy)})
			}
		}
		if len(files) > 0 && !slices.Equal(files, remembered[p.Number]) {
			again = append(again, i)
			continue
		}
		out[p.Number] = append(out[p.Number], landed(pr, p, login, files, base, got.missing, busy)...)
	}
	if len(again) == 0 {
		return out, partial
	}

	q.Reset()
	fmt.Fprintf(&q, "query {\n  rateLimit { cost remaining }\n  repo: repository(owner: %q, name: %q) {\n", owner, name)
	for _, i := range again {
		fmt.Fprintf(&q, "    p%d: pullRequest(number: %d) { %s }\n", i, ps[i].Number, historyOf(ps[i], mine[ps[i].Number]))
	}
	q.WriteString("  }\n}")
	got, err = w.askRepo(ctx, q.String(), res)
	if err == nil {
		err = got.partial
	}
	for _, i := range again {
		k := Key(ps[i].Repo, ps[i].Number)
		if err != nil {
			// The history was not read, or not in full: ask for it again next time.
			delete(next, k)
			partly[k] = true
		}
		out[ps[i].Number] = append(out[ps[i].Number], landed(pullAt(got.fields, i), ps[i], login, mine[ps[i].Number], onBase[ps[i].Number], got.missing, busy)...)
	}
	return out, errors.Join(partial, err)
}

// answer is what GitHub said about one repository.
type answer struct {
	fields  map[string]json.RawMessage
	missing map[string]bool // files that are not on the branch asked about
	partial error           // set when something else asked for did not come: a field that is null then says nothing
}

// askRepo runs one request about one repository.
func (w *Watcher) askRepo(ctx context.Context, q string, res *FilesResult) (answer, error) {
	var data map[string]json.RawMessage
	cost, remaining, partial, err := w.query(ctx, q, &data)
	res.Requests++
	res.Cost += cost
	if remaining > 0 {
		res.Remaining = remaining
	}
	if err != nil {
		return answer{}, err
	}
	a := answer{missing: map[string]bool{}}
	json.Unmarshal(data["repo"], &a.fields)
	if len(a.fields) == 0 {
		if partial != nil {
			return answer{}, partial
		}
		return answer{}, errors.New("GitHub has no such repository")
	}
	// A file that is not there comes back as null and as an error that names it. So does anything
	// GitHub could not read in time, with another error.
	var ge *github.GraphQLError
	if errors.As(partial, &ge) {
		var rest []string
		for _, m := range ge.Messages {
			if f, ok := strings.CutPrefix(m, "Could not resolve file for path '"); ok {
				a.missing[strings.TrimSuffix(f, "'.")] = true
			} else {
				rest = append(rest, m)
			}
		}
		if len(rest) > 0 {
			a.partial = &github.GraphQLError{Messages: rest}
		}
	}
	return a, nil
}

// ownNode is one of your pull requests, as askRepo's answer has it.
type ownNode struct {
	Base    string     `json:"baseRefName"`
	Files   *fileNodes `json:"files"`
	BaseRef struct {
		Target map[string]json.RawMessage `json:"target"`
	} `json:"baseRef"`
}

// pullAt is the i-th pull request asked about; its Files are nil when GitHub did not answer for it.
func pullAt(repo map[string]json.RawMessage, i int) (n ownNode) {
	json.Unmarshal(repo["p"+strconv.Itoa(i)], &n)
	return n
}

// landed reads the commits on p's base branch that changed files: one change per pull request they
// came with, or per commit without one. A file that was on the base branch and is missing now went
// with the newest of them.
func landed(pr ownNode, p Pull, login string, files []string, onBase, missing, busy map[string]bool) []Change {
	at := map[string]int{}
	var out []Change
	for j, f := range files[:min(len(files), watchedPath)] {
		var history struct {
			Nodes []commitNode `json:"nodes"`
		}
		json.Unmarshal(pr.BaseRef.Target["h"+strconv.Itoa(j)], &history)
		// The error does not name the branch, and two of your pull requests can have two.
		gone := missing[f] && string(pr.BaseRef.Target["f"+strconv.Itoa(j)]) == "null" && onBase[f]
		if isEveryones(f) && !gone {
			continue
		}
		for age, n := range history.Nodes {
			if age > 0 && isEveryones(f) {
				break // only the change that removed it counts
			}
			c := Change{Commit: n.OID, Title: n.Title, URL: n.URL, At: n.At}
			by := n.Author.User
			if by != nil {
				c.Author = by.Login
			}
			for _, from := range n.PRs.Nodes {
				if strings.EqualFold(from.Repository.NameWithOwner, p.Repo) {
					c.PR, c.Title, c.URL, c.Author, by = from.Number, from.Title, from.URL, from.Author.name(), from.Author
				}
			}
			if c.PR == p.Number || strings.EqualFold(c.Author, login) || by.bot() {
				continue
			}
			k := c.FileSignal()
			x, ok := at[k]
			if !ok {
				x, at[k] = len(out), len(out)
				out = append(out, c)
			}
			if !slices.Contains(out[x].Files, f) {
				out[x].Files = append(out[x].Files, f)
			}
			if gone && age == 0 {
				out[x].Gone = append(out[x].Gone, f)
			}
		}
	}
	for x := range out {
		slices.Sort(out[x].Files)
		slices.Sort(out[x].Gone)
		out[x].Crowd = len(out[x].Gone) == 0 && onlyCrowd(out[x].Files, busy)
	}
	return out
}
