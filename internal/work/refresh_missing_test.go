package work

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/FawwazLawal/hellogitty/internal/github"
)

// Missing is about the latest refresh alone. One that read every search and failed only at looking
// up a missed pull request names none, though the refresh before it did.
func TestMissingForgetsTheRefreshBefore(t *testing.T) {
	refused := []string{"incoming"}
	board := boardServer(t, &refused)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "x0: repository") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(b))
		board.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	gh := github.New("fake-token")
	gh.BaseURL = srv.URL
	var missed []IssueRef
	tr := &Tracker{GH: gh, Extra: func() []IssueRef { return missed }}

	if err := tr.Refresh(context.Background()); err == nil {
		t.Fatal("the refresh passed; want the refused search's error")
	}
	if got := tr.RefreshState().Missing; !slices.Equal(got, []string{"incoming"}) {
		t.Fatalf("missing %v; want incoming", got)
	}
	refused, missed = nil, []IssueRef{{Repo: "o/other", Number: 2}}
	if err := tr.Refresh(context.Background()); err == nil {
		t.Fatal("the refresh passed; want the failed lookup's error")
	}
	if s := tr.RefreshState(); s.Missing != nil || s.Failures != 2 || s.LastError == "" {
		t.Errorf("%+v; want no search named, two failures and the lookup's error", s)
	}
}
