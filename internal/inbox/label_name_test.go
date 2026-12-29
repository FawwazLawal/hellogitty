package inbox

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/github"
	"github.com/FawwazLawal/hellogitty/internal/work"
)

var lastEvents = regexp.MustCompile(`events: timelineItems\(last: (\d+), itemTypes: \[CLOSED_EVENT, LABELED_EVENT\]\)`)

// labelServer answers the board's searches the way GitHub does for one open pull request of yours:
// it returns as many of the label events as the query asks for, counted from the newest.
func labelServer(t *testing.T, labels, events []string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Variables) == 0 { // only the question whose board this is has none
			fmt.Fprint(w, `{"data": {"viewer": {"login": "me"}}}`)
			return
		}
		if _, ok := req.Variables["prsOpen"]; !ok {
			fmt.Fprint(w, `{"data": {}}`)
			return
		}
		m := lastEvents.FindStringSubmatch(req.Query)
		if m == nil {
			t.Error("the open pull request search doesn't ask for label events")
			fmt.Fprint(w, `{"data": {}}`)
			return
		}
		n, _ := strconv.Atoi(m[1])
		sent := events[max(0, len(events)-n):]
		fmt.Fprintf(w, `{"data": {"prsOpen": {"nodes": [{"__typename": "PullRequest", "number": 5, "url": "https://github.com/me/tool/pull/5",
			"state": "OPEN", "repository": {"nameWithOwner": "me/tool"}, "author": {"login": "me", "__typename": "User"},
			"labels": {"nodes": [%s]}, "events": {"nodes": [%s]}}]}}}`, strings.Join(labels, ","), strings.Join(sent, ","))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Two labels were put on a pull request early on, one by its author and one by someone else, and
// then a third was taken off and put back many times. Each is still known by who added it: the
// author's own is not reported, and the other one is, by name, in the author's own repository too.
func TestALabelKeepsItsNameAfterManyLaterEvents(t *testing.T) {
	event := func(minute int, who, label string) string {
		at := t0.Add(time.Duration(minute) * time.Minute).Format(time.RFC3339)
		return fmt.Sprintf(`{"__typename": "LabeledEvent", "createdAt": %q, "actor": {"login": %q}, "label": {"name": %q}}`, at, who, label)
	}
	events := []string{event(0, "me", "phase: one"), event(1, "maint", "needs decision")}
	for i := range 40 {
		events = append(events, event(2+i, "me", "in review"))
	}
	labels := []string{`{"name": "phase: one"}`, `{"name": "needs decision"}`, `{"name": "in review"}`}
	gh := github.New("fake-token")
	gh.BaseURL = labelServer(t, labels, events).URL
	tr := &work.Tracker{GH: gh}
	if err := tr.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	b, _, _ := tr.Snapshot()
	if len(b.Sent) != 1 || len(b.Sent[0].Labels) != 3 {
		t.Fatalf("the board has %+v; want the pull request with its three labels", b.Sent)
	}
	got := map[string]Entry{}
	for _, e := range Build(b, nil, seenAt(map[string]time.Time{}, t0.Add(time.Hour))) {
		got[e.ID] = e
	}
	for _, own := range []string{"phase-one", "in-review"} {
		if e, ok := got["hg-me-tool-5-label-"+own]; ok {
			t.Errorf("the author's own label is reported: %+v", e)
		}
	}
	if e := got["hg-me-tool-5-label-needs-decision"]; e.Priority != "high" || e.Actor != "maint" ||
		e.Summary != "Labelled “needs decision” by @maint" || !e.OccurredAt.Equal(t0.Add(time.Minute)) {
		t.Errorf("someone else's label: %+v; want it high, by name, at its own time", e)
	}
}

// Three labels on two pull requests, as a board had them on 2026-12-28 with no event to say who
// added them. In your own repositories they are taken for yours and write nothing. In someone
// else's, a label with no name on it may be a maintainer's: it is written, and says so.
func TestALabelWithNoNameIsYoursOnlyInYourOwnRepository(t *testing.T) {
	entries := func(owner, login string) []Entry {
		item := func(number int, labels ...string) work.Item {
			return work.Item{PR: true, Role: work.RoleAuthor, Repo: owner + "/tool", Number: number, State: "OPEN",
				URL: "https://github.com/" + owner + "/tool/pull/" + strconv.Itoa(number), Move: work.MoveYou, Labels: labels}
		}
		b := &work.Board{Login: login, Sent: []work.Item{item(24, "phase: one"), item(32, "design", "needs a look")}}
		return Build(b, nil, seenAt(map[string]time.Time{}, t0))
	}
	for _, login := range []string{"me", "Me"} { // GitHub's casing of the login may differ
		if got := entries("me", login); len(got) != 0 {
			t.Errorf("in your own repository, as %s: %+v; want nothing", login, got)
		}
	}
	for owner, login := range map[string]string{"up": "me", "me-too": "me", "me": ""} {
		got := entries(owner, login)
		if len(got) != 3 {
			t.Errorf("%s/tool, as %q: %d entries; want the three labels", owner, login, len(got))
		}
		for _, e := range got {
			if e.Priority != "high" || e.Actor != "" || !strings.HasSuffix(e.Summary, "” (who added it is not known)") {
				t.Errorf("%s/tool, as %q: %+v; want it high, and saying that nobody is known", owner, login, e)
			}
		}
	}
}
