package feed

import (
	"testing"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/inbox"
)

// Someone else's change to the files of your pull request is a row about that pull request.
func TestAFileOverlapInTheFeed(t *testing.T) {
	at := time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)
	rows := Build(Input{Now: at.Add(time.Hour), Entries: []inbox.Entry{
		{ID: "hg-acme-rocket-10-file-pr-11", Kind: inbox.KindFileOverlap, Repo: "acme/rocket", Number: 10, Summary: "Open pull request #11", OccurredAt: at}}})
	if len(rows) != 1 || rows[0].Kind != "pr" || rows[0].Label != "Same files" || rows[0].Number != 10 {
		t.Errorf("%+v; want one row on pull request 10, Same files", rows)
	}
}
