package main

import (
	"slices"
	"testing"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/feed"
	"github.com/FawwazLawal/hellogitty/internal/overlap"
	"github.com/FawwazLawal/hellogitty/internal/store"
	"github.com/FawwazLawal/hellogitty/internal/work"
)

// The file check looks at your open pull requests in other people's repositories, and nothing else.
func TestOverlapPulls(t *testing.T) {
	at := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	pr := func(repo string, n int, change func(*work.Item)) work.Item {
		it := work.Item{PR: true, Repo: repo, Number: n, Role: work.RoleAuthor, State: "OPEN", CreatedAt: at}
		if change != nil {
			change(&it)
		}
		return it
	}
	b := &work.Board{Login: "me", Sent: []work.Item{
		pr("acme/rocket", 1, nil),
		pr("acme/rocket", 2, func(it *work.Item) { it.Draft = true }),
		pr("acme/rocket", 3, func(it *work.Item) { it.State = "MERGED" }),
		pr("acme/rocket", 4, func(it *work.Item) { it.PR = false }),
		pr("acme/rocket", 5, func(it *work.Item) { it.Role = "" }),
		pr("Me/tool", 6, nil),
	}}
	want := []overlap.Pull{{Repo: "acme/rocket", Number: 1, CreatedAt: at}, {Repo: "acme/rocket", Number: 2, CreatedAt: at}}
	if got := overlapPulls(b); !slices.Equal(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

// The page gets the reports on watched issues as before, then one row for each pair of your open
// pull requests, never a mark, then what was only partly checked.
func TestOverlapReports(t *testing.T) {
	r := func(n int, signal string) store.Overlap {
		return store.Overlap{Repo: "acme/rocket", Number: n, Signal: signal}
	}
	rows := []store.Overlap{r(0, "file-read"), r(10, "file-pr-11"), r(10, "quiet-file-pr-11"), r(3, "assigned-file-keeper"), r(4, "pr-5"), r(20, "file-pr-11")}
	// 10 is watched too: a pull request can be on a watch list.
	watching := map[string]bool{"acme/rocket#3": true, "acme/rocket#10": true}
	var got []string
	for _, o := range overlapReports(rows, watching, map[string]bool{"acme/rocket#10": true}, []store.Overlap{r(10, overlap.FilePartly)}) {
		got = append(got, o.Signal)
	}
	if want := []string{"assigned-file-keeper", "file-pr-11", overlap.FilePartly}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// The inbox and the feed get the same pairs, for your pull requests that are open on the board, and
// a file row is never taken for a report on an issue.
func TestWithReports(t *testing.T) {
	at := time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)
	r := func(n int, signal string) store.Overlap {
		return store.Overlap{Repo: "acme/rocket", Number: n, Signal: signal, Summary: signal, Hard: signal == "file-commit-c0ffee", OccurredAt: at, ReportedAt: at}
	}
	rows := []store.Overlap{r(0, "file-read"), r(10, "file-commit-c0ffee"), r(10, "gone-file-pr-9"), r(20, "file-pr-11"), r(3, "pr-5")}
	watching := map[string]bool{"acme/rocket#3": true, "acme/rocket#10": true}
	b := &work.Board{Login: "me", Sent: []work.Item{
		{PR: true, Repo: "acme/rocket", Number: 10, Role: work.RoleAuthor, State: "OPEN", MergeState: "DIRTY"},
		{PR: true, Repo: "acme/rocket", Number: 20, Role: work.RoleAuthor, State: "CLOSED"},
	}}
	entries := withReports(nil, rows, watching, b)
	var got []string
	for _, e := range entries {
		got = append(got, e.ID+" "+e.Priority)
	}
	if len(got) != 2 || got[0] != "hg-acme-rocket-10-file-commit-c0ffee high" || entries[1].Number != 3 {
		t.Errorf("got %q; want the commit on 10, high, and the report on issue 3", got)
	}
	b.Sent[0].MergeState = "CLEAN"
	if e := withReports(nil, rows, watching, b); len(e) != 2 || e[0].Priority != "" {
		t.Errorf("without a conflict: %+v; want normal priority", e)
	}
	var labels []string
	for _, row := range feed.Build(feed.Input{Entries: entries, Now: at.Add(time.Hour)}) {
		if row.Number == 10 {
			labels = append(labels, row.Kind+" "+row.Label)
		}
	}
	if !slices.Equal(labels, []string{"pr Same files"}) {
		t.Errorf("in the feed: %q; want one row, Same files", labels)
	}
}

// With more than three pairs for one pull request the page lists the same ones as the inbox, in the
// same words, and then nothing more about it.
func TestThePageAndTheInboxListTheSame(t *testing.T) {
	at := time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)
	var rows []store.Overlap
	for i, n := range []string{"11", "12", "13", "14", "15"} {
		rows = append(rows, store.Overlap{Repo: "acme/rocket", Number: 10, Signal: "file-pr-" + n, Summary: "pull request " + n,
			OccurredAt: at.Add(time.Duration(i) * time.Minute), ReportedAt: at})
	}
	b := &work.Board{Login: "me", Sent: []work.Item{{PR: true, Repo: "acme/rocket", Number: 10, Role: work.RoleAuthor, State: "OPEN"}}}
	var page, inbox []string
	for _, o := range overlapReports(rows, nil, map[string]bool{"acme/rocket#10": true}, nil) {
		page = append(page, o.Summary)
	}
	for _, e := range withReports(nil, rows, nil, b) {
		inbox = append(inbox, e.Summary)
	}
	want := []string{"pull request 11", "pull request 12", "pull request 13 (and 2 more like this)"}
	if !slices.Equal(page, want) || !slices.Equal(inbox, want) {
		t.Errorf("page %q\ninbox %q\nwant both %q", page, inbox, want)
	}
}
