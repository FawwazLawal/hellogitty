package inbox

import (
	"testing"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/overlap"
	"github.com/FawwazLawal/hellogitty/internal/store"
)

// Each pair is one entry, normal unless the change removed a shared file, or landed while your pull
// request conflicts. What was there when the check was switched on is left out, unless it removed
// a shared file.
func TestFileOverlapEntries(t *testing.T) {
	at := time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)
	pair := func(signal string, change func(*overlap.Pair)) overlap.Pair {
		p := overlap.Pair{Overlap: store.Overlap{Repo: "Acme/Rocket.js", Number: 10, Signal: signal, Actor: "ann", URL: "https://x/" + signal, Summary: signal, OccurredAt: at}}
		if change != nil {
			change(&p)
		}
		return p
	}
	mine := map[string]bool{"acme/rocket.js#10": true}
	for _, c := range []struct {
		name      string
		pair      overlap.Pair
		conflicts map[string]bool
		want      string // the priority, or "left out"
	}{
		{"open", pair("file-pr-11", nil), nil, ""},
		{"open, and yours conflicts for another reason", pair("file-pr-11", nil), mine, ""},
		{"landed", pair("file-pr-11", func(p *overlap.Pair) { p.Landed = true }), nil, ""},
		{"landed, and yours conflicts", pair("file-pr-11", func(p *overlap.Pair) { p.Landed = true }), mine, "high"},
		{"landed, and another of yours conflicts", pair("file-pr-11", func(p *overlap.Pair) { p.Landed = true }), map[string]bool{"acme/rocket.js#9": true}, ""},
		{"removed a file", pair("file-pr-11", func(p *overlap.Pair) { p.Landed, p.Gone = true, true }), nil, "high"},
		{"there before", pair("file-pr-11", func(p *overlap.Pair) { p.Quiet = true }), nil, "left out"},
		{"there before, and removed a file", pair("file-pr-11", func(p *overlap.Pair) { p.Quiet, p.Landed, p.Gone = true, true, true }), nil, "high"},
	} {
		got := WithFileOverlaps(nil, []overlap.Pair{c.pair}, c.conflicts)
		if c.want == "left out" {
			if len(got) != 0 {
				t.Errorf("%s: %+v; want it left out", c.name, got)
			}
			continue
		}
		if len(got) != 1 || got[0].Priority != c.want {
			t.Errorf("%s: %+v; want one entry, priority %q", c.name, got, c.want)
			continue
		}
		if e := got[0]; e.ID != "hg-acme-rocket-js-10-file-pr-11" || e.Kind != "pr_file_overlap" || e.Repo != "Acme/Rocket.js" || e.Number != 10 ||
			e.Actor != "ann" || e.URL != "https://x/file-pr-11" || e.Summary != "file-pr-11" || !e.OccurredAt.Equal(at) {
			t.Errorf("%s: %+v", c.name, e)
		}
	}
	// Three that were there before leave room for three new ones, however many there are.
	var many []overlap.Pair
	for _, n := range []string{"1", "2", "3"} {
		many = append(many, pair("file-pr-"+n, func(p *overlap.Pair) { p.Quiet = true }))
	}
	for _, n := range []string{"4", "5", "6", "7"} {
		many = append(many, pair("file-pr-"+n, nil))
	}
	got := WithFileOverlaps(nil, many, nil)
	if len(got) != 3 || got[0].ID != "hg-acme-rocket-js-10-file-pr-4" || got[2].Summary != "file-pr-6 (and 1 more like this)" {
		t.Errorf("after three old ones: %+v; want 4, 5 and 6, with one more", got)
	}
	// It joins the others in order of time.
	older := Entry{ID: "a", OccurredAt: at.Add(-time.Hour)}
	newer := Entry{ID: "b", OccurredAt: at.Add(time.Hour)}
	if got := WithFileOverlaps([]Entry{older, newer}, []overlap.Pair{pair("file-pr-11", nil)}, nil); len(got) != 3 || got[0].ID != "a" || got[2].ID != "b" {
		t.Errorf("order %+v", got)
	}
}
