package main

import (
	"slices"
	"testing"
	"time"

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
