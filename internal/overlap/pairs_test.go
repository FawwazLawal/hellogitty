package overlap

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/store"
)

func rowOf(n int, signal, summary string) store.Overlap {
	return store.Overlap{Repo: "Acme/Rocket", Number: n, Signal: signal, Summary: summary, Hard: strings.HasPrefix(signal, "file-commit-")}
}

// A pair is one row whatever marks it has, in the newest words. Rows about issues, repositories
// and pull requests that are no longer open are left out.
func TestPairsReadTheirMarks(t *testing.T) {
	rows := []store.Overlap{
		rowOf(0, fileRead, ""),
		rowOf(10, "file-pr-11", "open"), rowOf(10, MarkQuiet+"file-pr-11", "quiet"), rowOf(10, MarkLanded+"file-pr-11", "merged"),
		rowOf(10, "file-commit-c0ffee", "commit"), rowOf(10, MarkGone+"file-commit-c0ffee", "commit removed it"),
		rowOf(10, "pr-12", "an issue's report"), rowOf(20, "file-pr-11", "closed since"),
		rowOf(30, "file-pr-11", "still open"),
	}
	got := Pairs(rows, map[string]bool{"acme/rocket#10": true, "acme/rocket#30": true})
	type line struct {
		number                    int
		signal, summary           string
		hard, landed, gone, quiet bool
	}
	want := []line{
		{10, "file-commit-c0ffee", "commit removed it", true, true, true, false},
		{10, "file-pr-11", "merged", true, true, false, true},
		{30, "file-pr-11", "still open", false, false, false, false},
	}
	var lines []line
	for _, p := range got {
		lines = append(lines, line{p.Number, p.Signal, p.Summary, p.Hard, p.Landed, p.Gone, p.Quiet})
	}
	if !slices.Equal(lines, want) {
		t.Errorf("got  %+v\nwant %+v", lines, want)
	}
}

// Three pairs at most for a pull request, the last with how many more there are. One that removed a
// file is always there, and what is news comes before what was there already.
func TestPairsShowThree(t *testing.T) {
	open := map[string]bool{"acme/rocket#10": true}
	var rows []store.Overlap
	for _, n := range []string{"11", "12", "13"} {
		rows = append(rows, rowOf(10, "file-pr-"+n, n))
	}
	said := func() (out []string) {
		for _, p := range First(Pairs(rows, open)) {
			out = append(out, p.Summary)
		}
		return out
	}
	if got := said(); !slices.Equal(got, []string{"11", "12", "13"}) {
		t.Errorf("three: %q", got)
	}
	rows = append(rows, rowOf(10, "file-pr-14", "14"), rowOf(10, "file-pr-15", "15"), rowOf(10, MarkGone+"file-pr-15", "15 removed it"))
	if got := said(); !slices.Equal(got, []string{"15 removed it", "11", "12", "13 (and 1 more like this)"}) {
		t.Errorf("five: %q", got)
	}
	rows = append(rows, rowOf(10, MarkQuiet+"file-pr-11", ""), rowOf(10, MarkQuiet+"file-pr-13", ""))
	if got := said(); !slices.Equal(got, []string{"15 removed it", "12", "14", "11 (and 1 more like this)"}) {
		t.Errorf("two of them there before: %q", got)
	}
	other := append(slices.Clone(rows), rowOf(20, "file-pr-11", "another of yours"))
	open["acme/rocket#20"] = true
	if got := First(Pairs(other, open)); len(got) != 5 || got[4].Summary != "another of yours" {
		t.Errorf("each pull request has its own three: %+v", got)
	}
}

// The page is told which of your pull requests were not checked in full.
func TestPartlyReports(t *testing.T) {
	var others []string
	for i := range otherPRs + 1 {
		others = append(others, otherPR(100+i, "ann", "main", "docs/x.md"))
	}
	w := filesWatcher(t, &fakeRepo{mine: []string{"src/a.go"}, others: others})
	if w.Notes() != nil || w.FilePulls() != nil {
		t.Error("something is said before the first run")
	}
	runFiles(t, w)
	got := w.Notes()
	if len(got) != 1 || got[0].Repo != "acme/rocket" || got[0].Number != 10 || got[0].Signal != FilePartly || !strings.HasPrefix(got[0].Summary, "Partly checked") {
		t.Errorf("%+v", got)
	}
	if open := w.FilePulls(); len(open) != 1 || !open["acme/rocket#10"] {
		t.Errorf("pull requests %v", open)
	}
}

// A pair that was there when the check was switched on is news once something changes: here the
// other pull request lands in a later run. A mark of the same run changes nothing.
func TestAQuietPairThatLandsIsNews(t *testing.T) {
	at := func(o store.Overlap, hour int) store.Overlap {
		o.ReportedAt = now.Add(time.Duration(hour) * time.Hour)
		return o
	}
	for later, quiet := range map[int]bool{0: true, 1: false} {
		got := Pairs([]store.Overlap{at(rowOf(10, "file-pr-11", "open"), 0), at(rowOf(10, MarkLanded+"file-pr-11", "merged"), later), at(rowOf(10, MarkQuiet+"file-pr-11", "open"), 0)},
			map[string]bool{"acme/rocket#10": true})
		if len(got) != 1 || got[0].Quiet != quiet || !got[0].Landed {
			t.Errorf("landed %d hours later: %+v; want quiet %v", later, got, quiet)
		}
	}
}

// A pair taken off the list because everyone changes its file is shown all the same once a shared
// file is deleted or renamed, whichever was recorded first. That it landed is not enough.
func TestAPairThatRemovedAFileIsAlwaysShown(t *testing.T) {
	pair, crowd := rowOf(10, "file-pr-11", "open"), rowOf(10, MarkCrowd+"file-pr-11", "")
	landed, gone := rowOf(10, MarkLanded+"file-pr-11", "merged"), rowOf(10, MarkGone+"file-pr-11", "removed it")
	for name, c := range map[string]struct {
		rows  []store.Overlap
		shown bool
	}{
		"off":                {[]store.Overlap{pair, crowd}, false},
		"off, then landed":   {[]store.Overlap{pair, crowd, landed}, false},
		"off, then removed":  {[]store.Overlap{pair, crowd, landed, gone}, true},
		"removed, then busy": {[]store.Overlap{pair, landed, gone, crowd}, true},
	} {
		got := Pairs(c.rows, map[string]bool{"acme/rocket#10": true})
		if (len(got) == 1) != c.shown || c.shown && (!got[0].Gone || got[0].Summary != "removed it") {
			t.Errorf("%s: %+v; want it shown: %v", name, got, c.shown)
		}
	}
}
