package overlap

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/github"
	"github.com/FawwazLawal/hellogitty/internal/store"
)

// fakeRepo is a repository in which your pull request #10 changes mine, into main. Commits are
// answered for a file only when its history is asked for.
type fakeRepo struct {
	mine    []string
	others  []string            // pull request nodes
	commits map[string][]string // file -> commit nodes
	gone    []string            // files that are no longer on main
	added   []string            // of mine, files that never were
	failing bool
	asked   []string
}

func (f *fakeRepo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var req struct{ Query string }
	json.Unmarshal(b, &req)
	f.asked = append(f.asked, req.Query)
	if f.failing {
		w.WriteHeader(http.StatusBadRequest) // the client asks once more, slowly, after a 502
		return
	}
	target := map[string]json.RawMessage{}
	for j := range watchedPath {
		for _, file := range f.mine {
			if strings.Contains(req.Query, fmt.Sprintf("f%d: file(path: %q)", j, file)) {
				target[fmt.Sprintf("f%d", j)] = json.RawMessage(`{"oid":"1"}`)
				if slices.Contains(f.gone, file) || slices.Contains(f.added, file) {
					target[fmt.Sprintf("f%d", j)] = json.RawMessage("null")
				}
			}
		}
	}
	for file, nodes := range f.commits {
		for j := range watchedPath {
			if strings.Contains(req.Query, fmt.Sprintf("h%d: history(first: 5, path: %q, since: \"2026-10-01T00:00:00Z\")", j, file)) {
				target[fmt.Sprintf("h%d", j)] = json.RawMessage(`{"nodes":[` + strings.Join(nodes, ",") + `]}`)
			}
		}
	}
	history, _ := json.Marshal(target)
	mine := files(f.mine...)
	for _, file := range f.added {
		mine = strings.Replace(mine, fmt.Sprintf(`{"path":%q,"changeType":"MODIFIED"}`, file), fmt.Sprintf(`{"path":%q,"changeType":"ADDED"}`, file), 1)
	}
	fmt.Fprintf(w, `{"data":{"rateLimit":{"cost":1,"remaining":4000},"repo":{"others":{"totalCount":%d,"nodes":[%s]},
		"p0":{"baseRefName":"main","files":%s,"baseRef":{"target":%s}}}}}`, len(f.others), strings.Join(f.others, ","), mine, history)
}

func files(paths ...string) string {
	var nodes []string
	for _, p := range paths {
		nodes = append(nodes, fmt.Sprintf(`{"path":%q,"changeType":"MODIFIED"}`, p))
	}
	return fmt.Sprintf(`{"totalCount":%d,"nodes":[%s]}`, len(paths), strings.Join(nodes, ","))
}

func otherPR(n int, author, base string, paths ...string) string {
	return fmt.Sprintf(`{"number":%d,"title":"Rework the parser","url":"https://github.com/acme/rocket/pull/%d","createdAt":"2026-10-05T00:00:00Z",
		"baseRefName":%q,"author":{"login":%q,"__typename":"User"},"files":%s}`, n, n, base, author, files(paths...))
}

func commitOn(oid, author string, pr int) string {
	from := ""
	if pr > 0 {
		from = fmt.Sprintf(`{"number":%d,"title":"Rework the parser","url":"https://github.com/acme/rocket/pull/%d","author":{"login":%q,"__typename":"User"},"repository":{"nameWithOwner":"Acme/Rocket"}}`, pr, pr, author)
	}
	return fmt.Sprintf(`{"oid":%q,"messageHeadline":"Rewrite it","url":"https://github.com/acme/rocket/commit/%s","committedDate":"2026-10-09T00:00:00Z",
		"author":{"user":{"login":%q,"__typename":"User"}},"associatedPullRequests":{"nodes":[%s]}}`, oid, oid, author, from)
}

var yourPR = []Pull{{Repo: "acme/rocket", Number: 10, CreatedAt: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)}}

func filesWatcher(t *testing.T, f *fakeRepo) *Watcher {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	gh := github.New("test")
	gh.BaseURL = srv.URL
	return &Watcher{GH: gh, Store: st, Now: func() time.Time { return now }}
}

// marksOf are the stored marks of a pair, without the pair's name.
func marksOf(t *testing.T, w *Watcher, number int, pair string) (out []string) {
	t.Helper()
	rows, err := w.Store.Overlaps()
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range rows {
		if m, ok := strings.CutSuffix(o.Signal, pair); ok && m != "" && o.Number == number {
			out = append(out, m)
		}
	}
	slices.Sort(out)
	return out
}

func runFiles(t *testing.T, w *Watcher) (FilesResult, []string) {
	t.Helper()
	res, err := w.RunFiles(context.Background(), "me", yourPR)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range res.Reported {
		got = append(got, o.Signal)
	}
	slices.Sort(got)
	return res, got
}

// Another person's open pull request into the same branch is reported when it changes a file yours
// changes; your own, a bot's, one for another branch, one that shares nothing and one that shares
// only a changelog or a lock file are not.
func TestAnotherPullRequestOnTheSameFile(t *testing.T) {
	f := &fakeRepo{mine: []string{"src/b.go", "src/a.go", "CHANGELOG.md", "web/package-lock.json"}, others: []string{
		otherPR(11, "ann", "main", "src/a.go", "docs/x.md", "src/b.go"),
		otherPR(12, "Me", "main", "src/a.go"),
		otherPR(13, "dependabot[bot]", "main", "src/a.go"),
		otherPR(14, "ann", "v1", "src/a.go"),
		otherPR(15, "ann", "main", "src/other.go"),
		otherPR(16, "ann", "main", "CHANGELOG.md", "web/package-lock.json"),
	}}
	res, got := runFiles(t, filesWatcher(t, f))
	if !slices.Equal(got, []string{"file-pr-11"}) {
		t.Fatalf("reported %v; want file-pr-11", got)
	}
	o := res.Reported[0]
	if o.Repo != "acme/rocket" || o.Number != 10 || o.Hard || o.Actor != "ann" || o.URL != "https://github.com/acme/rocket/pull/11" ||
		o.Summary != "Open pull request #11 by @ann changes files your pull request changes (src/a.go, src/b.go): Rework the parser" {
		t.Errorf("report %+v", o)
	}
}

// A commit that lands on the base branch is reported with its files together; one that came with a
// pull request is that pull request's, and yours are not reported.
func TestACommitThatLandsOnTheSameFile(t *testing.T) {
	f := &fakeRepo{mine: []string{"src/a.go", "src/b.go"}, commits: map[string][]string{
		"src/a.go": {commitOn("c0ffee1234", "bob", 0), commitOn("aaaa", "ann", 11), commitOn("bbbb", "me", 0), commitOn("cccc", "bob", 10)},
		"src/b.go": {commitOn("c0ffee1234", "bob", 0)},
	}}
	res, got := runFiles(t, filesWatcher(t, f))
	if !slices.Equal(got, []string{"file-commit-c0ffee1234", "file-pr-11"}) {
		t.Fatalf("reported %v; want the commit and pull request 11", got)
	}
	for _, o := range res.Reported {
		want := "Commit c0ffee1 by @bob changed files your pull request changes (src/a.go, src/b.go): Rewrite it"
		if o.Signal == "file-pr-11" {
			want = "Merged pull request #11 by @ann changed files your pull request changes (src/a.go): Rework the parser"
		}
		if o.Summary != want || !o.Hard {
			t.Errorf("%s: hard %v, %q\nwant %q", o.Signal, o.Hard, o.Summary, want)
		}
	}
}

// A pair is reported once, also after a restart. When the other pull request lands, the pair is
// the same one, and a mark says that it landed.
func TestAPairIsReportedOnce(t *testing.T) {
	f := &fakeRepo{mine: []string{"src/a.go"}, others: []string{otherPR(11, "ann", "main", "src/a.go")}}
	w := filesWatcher(t, f)
	if _, got := runFiles(t, w); !slices.Equal(got, []string{"file-pr-11"}) {
		t.Fatalf("first run: %v", got)
	}
	if _, got := runFiles(t, w); got != nil {
		t.Errorf("second run: %v; want nothing new", got)
	}
	signals := func() (out []string) {
		rows, err := w.Store.Overlaps()
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range rows {
			out = append(out, o.Signal)
		}
		slices.Sort(out)
		return out
	}
	if got := signals(); !slices.Equal(got, []string{"file-pr-11", "file-read", "quiet-file-pr-11"}) {
		t.Errorf("stored %v while it is open", got)
	}
	f.others, f.commits = nil, map[string][]string{"src/a.go": {commitOn("aaaa", "ann", 11)}}
	for _, run := range []*Watcher{w, {GH: w.GH, Store: w.Store, Now: w.Now}} { // the second is a restart
		if _, got := runFiles(t, run); got != nil {
			t.Errorf("landed: reported %v again", got)
		}
	}
	if got := signals(); !slices.Equal(got, []string{"file-pr-11", "file-read", "landed-file-pr-11", "quiet-file-pr-11"}) {
		t.Errorf("stored %v; want the pair with its landed mark", got)
	}
}

// One request per repository once your files are known. New or changed files cost one more, and a
// failed request is asked in full again.
func TestRequestsPerRun(t *testing.T) {
	f := &fakeRepo{mine: []string{"src/a.go"}}
	w := filesWatcher(t, f)
	run := func(when string, want int) {
		t.Helper()
		res, _ := runFiles(t, w)
		if res.Requests != want || res.Cost != want || res.Checked != 1 || res.Remaining != 4000 {
			t.Errorf("%s: %+v; want %d requests", when, res, want)
		}
	}
	run("first run", 2)
	run("second run", 1)
	f.mine = []string{"src/a.go", "src/b.go"}
	run("a file added", 2)
	run("after it", 1)
	if q := f.asked[len(f.asked)-1]; !strings.Contains(q, `path: "src/b.go"`) {
		t.Errorf("the new file's history is not asked for: %s", q)
	}
	f.failing = true
	if _, err := w.RunFiles(context.Background(), "me", yourPR); err == nil || !strings.Contains(err.Error(), "acme/rocket") {
		t.Errorf("a failed request: %v; want an error that names the repository", err)
	}
	f.failing = false
	run("after a failure", 1)
}

// What was not read is said.
func TestLimitsAreSaid(t *testing.T) {
	var many, others []string
	for i := range filesPerPR + 1 {
		many = append(many, fmt.Sprintf("src/f%03d.go", i))
	}
	for i := range otherPRs + 1 {
		others = append(others, otherPR(100+i, "ann", "main", "docs/x.md"))
	}
	f := &fakeRepo{mine: many, others: others}
	w := filesWatcher(t, f)
	res, _ := runFiles(t, w)
	want := []string{"acme/rocket: 50 of 51 open pull requests", "acme/rocket#10: 100 of its 101 files", "acme/rocket#10: the history of 20 of its 101 files"}
	if !slices.Equal(res.Limits, want) {
		t.Errorf("limits %q\nwant %q", res.Limits, want)
	}
	if !w.PartlyChecked("Acme/Rocket", 10) {
		t.Error("not said to be partly checked")
	}
	f.mine, f.others = many[:watchedPath], others[:otherPRs]
	if res, _ := runFiles(t, w); res.Limits != nil || w.PartlyChecked("acme/rocket", 10) {
		t.Errorf("at the limits: %q, partly %v; want neither", res.Limits, w.PartlyChecked("acme/rocket", 10))
	}
	f.failing = true
	if _, err := w.RunFiles(context.Background(), "me", yourPR); err == nil || !w.PartlyChecked("acme/rocket", 10) {
		t.Errorf("after a failed request: %v, partly %v; want both", err, w.PartlyChecked("acme/rocket", 10))
	}
}

func TestFileSummaryNamesThree(t *testing.T) {
	c := Change{PR: 11, Title: "T", Files: []string{"a", "b", "c", "d"}}
	if got := c.Summary(); got != "Open pull request #11 changes files your pull request changes (4 files, a, b, c among them): T" {
		t.Errorf("%q", got)
	}
}

// A file of yours that is gone from the base branch is named, and the pair marked, for the newest
// change to it alone. For a changelog or a lock file that is the only thing that counts. A file you
// add is not on the base branch and is not gone.
func TestADeletedOrRenamedFile(t *testing.T) {
	f := &fakeRepo{mine: []string{"src/a.go", "go.sum", "CHANGELOG.md", "src/new.go"}, gone: []string{"src/a.go", "go.sum"}, added: []string{"src/new.go"},
		commits: map[string][]string{
			"src/a.go":     {commitOn("dddd", "ann", 11), commitOn("eeee", "bob", 0)},
			"go.sum":       {commitOn("ffff", "cleo", 0), commitOn("eeee", "bob", 0)},
			"CHANGELOG.md": {commitOn("9999", "dan", 0)},
			"src/new.go":   {commitOn("eeee", "bob", 0)},
		}}
	w := filesWatcher(t, f)
	res, got := runFiles(t, w)
	if !slices.Equal(got, []string{"file-commit-eeee", "file-commit-ffff", "file-pr-11"}) {
		t.Fatalf("reported %v", got)
	}
	for _, o := range res.Reported {
		says := strings.Contains(o.Summary, "deleted or renamed")
		if want := o.Signal != "file-commit-eeee"; says != want || slices.Contains(marksOf(t, w, 10, o.Signal), MarkGone) != want {
			t.Errorf("%s: %q, marks %v; want gone %v", o.Signal, o.Summary, marksOf(t, w, 10, o.Signal), want)
		}
		if o.Signal == "file-pr-11" && !strings.Contains(o.Summary, "(src/a.go; deleted or renamed: src/a.go)") {
			t.Errorf("%q", o.Summary)
		}
		if o.Signal == "file-commit-eeee" && !strings.Contains(o.Summary, "(src/a.go, src/new.go)") {
			t.Errorf("%q", o.Summary)
		}
	}
}

// What overlaps when the check is switched on is marked quiet. What comes later is not, and
// neither is anything about a pull request you open later, in a repository new to the check too.
func TestOnlyTheFirstRunIsQuiet(t *testing.T) {
	f := &fakeRepo{mine: []string{"src/a.go"}, others: []string{otherPR(11, "ann", "main", "src/a.go")}}
	w := filesWatcher(t, f)
	f.failing = true
	if _, err := w.RunFiles(context.Background(), "me", yourPR); err == nil {
		t.Fatal("want the failed request's error")
	}
	f.failing = false // the first answer counts as the first run
	runFiles(t, w)
	f.others = append(f.others, otherPR(12, "bob", "main", "src/a.go"))
	runFiles(t, w)
	if a, b := marksOf(t, w, 10, "file-pr-11"), marksOf(t, w, 10, "file-pr-12"); !slices.Equal(a, []string{MarkQuiet}) || b != nil {
		t.Errorf("marks: there before %v, new %v; want only the first quiet", a, b)
	}
	later := []Pull{{Repo: "acme/lander", Number: 20, CreatedAt: now.Add(time.Hour)}}
	if res, err := w.RunFiles(context.Background(), "me", later); err != nil || len(res.Reported) != 2 {
		t.Fatalf("%+v, %v; want both pull requests reported", res, err)
	}
	if m := marksOf(t, w, 20, "file-pr-11"); m != nil {
		t.Errorf("a pull request opened later: marks %v; want none", m)
	}
}
