package work

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/FawwazLawal/hellogitty/internal/github"
)

// listServer is a GitHub with has[name] results for each search. It gives as many as it is asked
// for, page by page, and refuses the searches named in refused.
func listServer(t *testing.T, has map[string]int, refused *[]string) *httptest.Server {
	t.Helper()
	first := regexp.MustCompile(`search\([^)]*first: (\d+)`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Variables) == 0 {
			fmt.Fprint(w, `{"data": {"viewer": {"login": "me"}}}`)
			return
		}
		var name string
		for _, s := range boardSearches {
			if _, ok := req.Variables[s.Name]; ok {
				name = s.Name
			}
		}
		if slices.Contains(*refused, name) {
			fmt.Fprint(w, `{"errors": [{"message": "refused"}]}`)
			return
		}
		size, _ := strconv.Atoi(first.FindStringSubmatch(req.Query)[1])
		start := 0
		if after, ok := req.Variables["after"].(string); ok {
			start, _ = strconv.Atoi(after)
		}
		end := min(start+size, has[name])
		kind := map[bool]string{true: "Issue", false: "PullRequest"}[name == "issues" || name == "issuesDone" || name == "triage"]
		var nodes []string
		for i := start; i < end; i++ {
			nodes = append(nodes, fmt.Sprintf(`{"__typename": %q, "number": %d, "url": "https://github.com/up/%s/pull/%d", "state": "OPEN", "repository": {"nameWithOwner": "up/%s"}, "author": {"login": "me"}}`,
				kind, i+1, name, i+1, name))
		}
		fmt.Fprintf(w, `{"data": {%q: {"issueCount": %d, "pageInfo": {"hasNextPage": %t, "endCursor": "%d"}, "nodes": [%s]}}}`,
			name, has[name], end < has[name], end, strings.Join(nodes, ","))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A list meant to be whole that the board reads only the start of is named, with how much was read
// and how much there is. One read in full is not, nor one that couldn't be read, which is missing and
// not cut, nor one that shows the latest few on purpose: that would be named every time.
func TestAListReadInPartIsNamed(t *testing.T) {
	has := map[string]int{"prsOpen": 230, "prsDone": 900, "issues": 940, "issuesDone": 600, "requested": 21, "reviewed": 20, "incoming": 31, "triage": 200}
	var refused []string
	gh := github.New("fake-token")
	gh.BaseURL = listServer(t, has, &refused).URL
	tr := &Tracker{GH: gh}
	refresh := func(what string, fails bool, want ...Cut) {
		t.Helper()
		if err := tr.Refresh(context.Background()); (err != nil) != fails {
			t.Fatalf("%s: the refresh ended with %v", what, err)
		}
		if got := tr.RefreshState().Cut; !slices.Equal(got, want) {
			t.Fatalf("%s: cut %+v; want %+v", what, got, want)
		}
	}
	requested, incoming := Cut{"requested", 20, 21}, Cut{"incoming", 30, 31}
	refresh("more than is read", false, Cut{"prsOpen", 200, 230}, requested, incoming)

	tr.RefreshState().Cut[0].Of = 1
	if got := tr.RefreshState().Cut[0].Of; got != 230 {
		t.Errorf("writing to what RefreshState gave out changed it to %d", got)
	}

	refused = []string{"incoming"}
	refresh("one of them refused", true, Cut{"prsOpen", 200, 230}, requested)

	refused = nil
	has["prsOpen"], has["requested"], has["incoming"] = 200, 0, 30
	refresh("all read in full", false)

	has["prsOpen"] = 230
	refresh("more again", false, Cut{"prsOpen", 200, 230})
	for _, s := range boardSearches {
		refused = append(refused, s.Name)
	}
	refresh("nothing could be read", true)
}

// A list can only be seen to be cut when GitHub is asked how much there is.
func TestEverySearchAsksHowManyThereAre(t *testing.T) {
	for _, s := range boardSearches {
		for how, q := range map[string]string{"at once": subQuery(s.Name, s.First, s.Body, s.Frags), "by page": pagedSubQuery(s.Name, s.First, s.Body, s.Frags)} {
			if !regexp.MustCompile(s.Name + `: search\([^)]*\) \{ issueCount `).MatchString(q) {
				t.Errorf("%s, %s, doesn't ask for issueCount", s.Name, how)
			}
		}
	}
}
