package work

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/github"
)

// failLaterPages fronts openPRServer: the first open-PR page and every other
// search answer normally, and every open-PR page after the first fails with
// fail. The client retries a failed page, so each retry fails the same way.
func failLaterPages(t *testing.T, total int, fail func(http.ResponseWriter)) *httptest.Server {
	t.Helper()
	inner, _ := openPRServer(t, total)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var req struct {
			Variables map[string]any `json:"variables"`
		}
		_ = json.Unmarshal(b, &req)
		if _, open := req.Variables["prsOpen"]; open {
			if a, _ := req.Variables["after"].(string); a != "" {
				fail(w)
				return
			}
		}
		resp, err := http.Post(inner.URL+r.URL.Path, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Errorf("forwarding to the open-PR server: %v", err)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// When a later page of the open-PR search fails, the pages already fetched
// stay on the board: the refresh reports the error and marks the board
// partial, and the open PRs from the first page are still shown.
func TestFailedLaterOpenPRPageKeepsEarlierPages(t *testing.T) {
	const firstPage = 20 // the page size, written here rather than read from the code
	for _, c := range []struct {
		name string
		fail func(http.ResponseWriter)
	}{
		{"502", func(w http.ResponseWriter) { http.Error(w, "bad gateway", http.StatusBadGateway) }},
		{"truncated body", func(w http.ResponseWriter) {
			_, _ = io.WriteString(w, `{"data":{"prsOpen":{"pageInfo":{"hasNextPage":true,"endCursor":"c40"},"nodes":[{"__typename":"PullRequest","number":21,`)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			srv := failLaterPages(t, 45, c.fail)
			gh := github.New("t")
			gh.BaseURL = srv.URL
			tr := &Tracker{GH: gh, Now: func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) }}
			tr.login = "me"
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()

			err := tr.Refresh(ctx)
			if err == nil || !strings.Contains(err.Error(), "prsOpen") {
				t.Fatalf("Refresh error %v; want the failed open-PR page reported", err)
			}
			b, errText, partial := tr.Snapshot()
			if b == nil {
				t.Fatalf("no board after a failed second page; the first page's open PRs were dropped")
			}
			if got := sentPRs(b); got != firstPage {
				t.Errorf("the board shows %d open PRs; want the first page's %d", got, firstPage)
			}
			if !partial {
				t.Errorf("the board is not marked partial after its second page failed")
			}
			// The first page said there are 45, but a list that failed is missing, not cut.
			if st := tr.RefreshState(); len(st.Missing) != 1 || st.Missing[0] != "prsOpen" || st.Cut != nil {
				t.Errorf("missing %v, cut %+v; want prsOpen missing and nothing cut", st.Missing, st.Cut)
			}
			if !strings.Contains(errText, "prsOpen") {
				t.Errorf("Snapshot error %q; want the failed open-PR page named", errText)
			}
		})
	}
}
