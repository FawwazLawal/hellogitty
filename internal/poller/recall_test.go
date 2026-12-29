package poller

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/github"
	"github.com/FawwazLawal/hellogitty/internal/store"
)

// The pull requests a finished cycle found are there again after a restart, before anything is
// polled: those in the repositories still tracked. A cycle that has finished is never overwritten.
func TestOurPullRequestsOutliveARestart(t *testing.T) {
	now := time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)
	srv := fakeGitHub(t, now)
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "m.db")
	targets := []Target{{Owner: "o", Name: "r", Upstream: "https://github.com/o/r"}}
	start := func() (*Poller, *store.Store) {
		t.Helper()
		st, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		gh := github.New("t")
		gh.BaseURL = srv.URL
		return &Poller{GH: gh, Store: st, Now: func() time.Time { return now }, Targets: func() ([]Target, error) { return targets, nil }}, st
	}

	p, st := start()
	p.Expect(targets)
	if s := p.Status(); s.PRsKnown || len(s.OurPRs) != 0 {
		t.Errorf("before the very first cycle: %+v; want nothing known", s.OurPRs)
	}
	if err := p.PollAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	found := p.Status().OurPRs
	st.Close()

	p, st = start()
	p.Expect([]Target{{Owner: "O", Name: "R"}})
	s := p.Status()
	if !s.PRsKnown || len(s.OurPRs) != 1 || len(found) != 1 || s.OurPRs[0].Number != 77 || !s.OurPRs[0].Merged || s.OurPRs[0].URL != found[0].URL || !s.LastPoll.IsZero() {
		t.Errorf("after a restart: known %v, %+v, last poll %v; want the merged #77 and no poll yet", s.PRsKnown, s.OurPRs, s.LastPoll)
	}
	st.Close()

	p, st = start()
	p.Expect([]Target{{Owner: "o", Name: "another"}})
	if s := p.Status(); !s.PRsKnown || len(s.OurPRs) != 0 {
		t.Errorf("its repository is no longer tracked: %+v; want none", s.OurPRs)
	}
	if err := p.PollAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := st.Keep(keptPRs, []OurPR{}, now); err != nil {
		t.Fatal(err)
	}
	p.Expect(targets)
	if s := p.Status(); len(s.OurPRs) != 1 {
		t.Errorf("after a finished cycle: %+v; want what it found", s.OurPRs)
	}
	st.Close()
}
