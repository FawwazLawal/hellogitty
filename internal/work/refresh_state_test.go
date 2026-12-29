package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/github"
)

// boardServer answers every board search, with one open pull request among them, but refuses the
// searches refused names; "viewer" is the question whose board it is.
func boardServer(t *testing.T, refused *[]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		name, answer := "viewer", `{"viewer": {"login": "me"}}`
		for _, s := range boardSearches {
			if _, ok := req.Variables[s.Name]; ok {
				name, answer = s.Name, `{"`+s.Name+`": {"nodes": []}}`
			}
		}
		if name == "prsOpen" {
			answer = `{"prsOpen": {"nodes": [{"__typename": "PullRequest", "number": 1, "url": "https://github.com/o/r/pull/1", "state": "OPEN", "repository": {"nameWithOwner": "o/r"}, "author": {"login": "me"}}]}}`
		}
		if slices.Contains(*refused, name) {
			fmt.Fprint(w, `{"errors": [{"message": "refused"}]}`)
			return
		}
		fmt.Fprint(w, `{"data": `+answer+`}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// RefreshState says when the board was last read in full, how many refreshes in a row have failed
// since, and which searches the latest one couldn't read: some, all, or none.
func TestRefreshStateTellsACompleteRefreshFromAPartialOne(t *testing.T) {
	var refused []string
	gh := github.New("fake-token")
	gh.BaseURL = boardServer(t, &refused).URL
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	tr := &Tracker{GH: gh, Now: func() time.Time { return at }}
	if s := tr.RefreshState(); !s.LastComplete.IsZero() || s.Failures != 0 || s.LastError != "" || s.Missing != nil {
		t.Fatalf("before the first refresh: %+v; want nothing", s)
	}

	var all []string
	for _, s := range boardSearches {
		all = append(all, s.Name)
	}
	var complete, failed time.Time
	failures := 0
	for i, step := range []struct {
		name    string
		refused []string
		missing []string
		partial bool
	}{
		{"nobody knows whose board it is", []string{"viewer"}, all, false},
		{"complete", nil, nil, false},
		{"two searches refused", []string{"prsDone", "triage"}, []string{"prsDone", "triage"}, true},
		{"one search refused", []string{"incoming"}, []string{"incoming"}, true},
		{"every search refused", all, all, false},
		{"complete again", nil, nil, false},
	} {
		at = at.Add(5 * time.Minute)
		refused = step.refused
		err := tr.Refresh(context.Background())
		if step.refused == nil {
			complete, failures = at, 0
		} else {
			failed = at
			failures++
		}
		s := tr.RefreshState()
		if (err != nil) != (step.refused != nil) || !s.LastComplete.Equal(complete) || s.Failures != failures ||
			!s.LastErrorAt.Equal(failed) || !slices.Equal(s.Missing, step.missing) {
			t.Errorf("%d, %s: err %v, %+v; want complete %v, %d failures, last at %v, missing %v", i, step.name, err, s, complete, failures, failed, step.missing)
		}
		if (s.LastError != "") != (step.refused != nil) || (step.refused != nil && s.LastError != err.Error()) {
			t.Errorf("%d, %s: last error %q; the refresh said %v", i, step.name, s.LastError, err)
		}
		if _, text, partial := tr.Snapshot(); text != s.LastError || partial != step.partial {
			t.Errorf("%d, %s: snapshot %q, partial %v; want the same text, partial %v", i, step.name, text, partial, step.partial)
		}
		var ge *github.GraphQLError
		if step.partial && (!errors.As(err, &ge) || !strings.Contains(err.Error(), step.refused[0]+": ")) {
			t.Errorf("%d, %s: %v; want GitHub's own error, with the search's name", i, step.name, err)
		}
	}
}

// What RefreshState hands out is a copy: writing to it doesn't change what the next caller reads.
func TestRefreshStateHandsOutACopy(t *testing.T) {
	refused := []string{"incoming"}
	gh := github.New("fake-token")
	gh.BaseURL = boardServer(t, &refused).URL
	tr := &Tracker{GH: gh}
	if err := tr.Refresh(context.Background()); err == nil {
		t.Fatal("the refresh passed; want the refused search's error")
	}
	tr.RefreshState().Missing[0] = "changed"
	if got := tr.RefreshState().Missing; !slices.Equal(got, []string{"incoming"}) {
		t.Errorf("missing %v; want incoming", got)
	}
}
