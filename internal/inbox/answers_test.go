package inbox

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/work"
)

// day is one pull request or issue of yours through a few hours: what the board shows of it with
// these comments, as inbox entries by id.
func day(t *testing.T, search, kind, repo, rest string, comments ...string) map[string]Entry {
	t.Helper()
	body := fmt.Sprintf(`{"data": {%q: {"nodes": [{"__typename": %q, "number": 5, "url": "https://github.com/%s/pull/5",
		"repository": {"nameWithOwner": %q}, "author": {"login": "me", "__typename": "User"}, %s,
		"comments": {"totalCount": %d, "nodes": [%s]}}]}}}`, search, kind, repo, repo, rest, len(comments), strings.Join(comments, ","))
	b, err := work.Decode([]byte(body), "me", nil, "", t0)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Entry{}
	for _, e := range Build(b, nil, seenAt(map[string]time.Time{}, t0)) {
		got[e.ID] = e
	}
	return got
}

func hour(n int) time.Time { return time.Date(2026, 10, 17, n, 0, 0, 0, time.UTC) }

func by(id int, who string, at int, body, more string) string {
	return fmt.Sprintf(`{"author": {"login": %q, "__typename": "User"}, "authorAssociation": "MEMBER", "createdAt": %q, "body": %q, "url": "https://github.com/up/proj/pull/5#issuecomment-%d"%s}`,
		who, hour(at).Format(time.RFC3339), body, id, more)
}

func editedAt(n int) string {
	return fmt.Sprintf(`, "lastEditedAt": %q, "editor": {"login": "lead", "__typename": "User"}`, hour(n).Format(time.RFC3339))
}

// A reader knows an entry by its id. An edit after your last word is a new event, so the entry gets a
// new id and says so, in place of the old one; an earlier edit changes only the words.
func TestAnEditAfterYourLastWordIsANewEntry(t *testing.T) {
	mine := func(at int) string { return by(2, "me", at, "The newest one.", "") }
	for search, kind := range map[string]string{"prsOpen": "PullRequest", "issues": "Issue"} {
		got := day(t, search, kind, "up/proj", `"state": "OPEN"`, by(1, "lead", 1, "Which version, and which system?", editedAt(3)), mine(2))
		e, ok := got[fmt.Sprintf("hg-up-proj-5-comment-1-edited-%d", hour(3).Unix())]
		if !ok || len(got) != 1 {
			t.Errorf("%s: %+v; want the edit alone, under its own id", kind, got)
			continue
		}
		if !e.OccurredAt.Equal(hour(3)) || e.Actor != "lead" || e.Move != work.MoveYou || e.Body != "Which version, and which system?" ||
			!strings.HasPrefix(e.Summary, "Edited: ") || !strings.HasSuffix(e.Summary, "Which version, and which system?") {
			t.Errorf("%s: %+v; want the new words, when they came, and your move", kind, e)
		}
	}
	reacted := fmt.Sprintf(`, "reactions": {"nodes": [{"content": "EYES", "createdAt": %q, "user": {"login": "me", "__typename": "User"}}]}`, hour(3).Format(time.RFC3339))
	for name, comments := range map[string][]string{
		"answer":   {by(1, "lead", 1, "Which version, and which system?", editedAt(2)), mine(3)},
		"reaction": {by(1, "lead", 1, "Which version, and which system?", editedAt(2)+reacted)},
	} {
		got := day(t, "prsOpen", "PullRequest", "up/proj", `"state": "OPEN"`, comments...)
		if e := got["hg-up-proj-5-comment-1"]; len(got) != 1 || e.Summary != "Which version, and which system?" || !e.OccurredAt.Equal(hour(1)) {
			t.Errorf("edited before your %s: %+v; want the old entry with the new words", name, got)
		}
	}
}

// An edited change request is still one entry, not one for the review and one for the state.
func TestAnEditedChangeRequestIsOneEntry(t *testing.T) {
	review := fmt.Sprintf(`{"author": {"login": "lead", "__typename": "User"}, "state": "CHANGES_REQUESTED", "body": "Add two tests.", "submittedAt": %q, "url": "https://github.com/up/proj/pull/5#pullrequestreview-7"%s}`,
		hour(1).Format(time.RFC3339), editedAt(3))
	got := day(t, "prsOpen", "PullRequest", "up/proj", `"state": "OPEN", "reviewDecision": "CHANGES_REQUESTED", "reviews": {"nodes": [`+review+`]}, "latestOpinionatedReviews": {"nodes": [`+review+`]}`)
	e := got[fmt.Sprintf("hg-up-proj-5-review-7-edited-%d", hour(3).Unix())]
	if len(got) != 1 || e.Summary != "Edited: CHANGES_REQUESTED: Add two tests." || e.ReviewState != "CHANGES_REQUESTED" {
		t.Errorf("%+v; want the edited review alone", got)
	}
}

// What is written after a merge or a close is an entry beside the one that says so, which stays
// done. In your own repository a finished pull request is not news, but a question on it is, until
// you answer.
func TestAWordAfterTheMergeIsAnEntry(t *testing.T) {
	early, late := by(1, "lead", 4, "Looks good.", ""), by(3, "lead", 6, "This broke the build.", "")
	for state, id := range map[string]string{"MERGED": "merged", "CLOSED": "closed"} {
		rest := fmt.Sprintf(`"state": %q, "closedAt": %q, "mergedBy": {"login": "lead"}, "events": {"nodes": [{"__typename": "ClosedEvent", "createdAt": %q, "actor": {"login": "lead"}}]}`,
			state, hour(5).Format(time.RFC3339), hour(5).Format(time.RFC3339))
		got := day(t, "prsDone", "PullRequest", "up/proj", rest, early, late)
		end, word := got["hg-up-proj-5-"+id], got["hg-up-proj-5-comment-3"]
		if len(got) != 2 || end.Kind != KindState || end.Move != work.MoveDone || !end.OccurredAt.Equal(hour(5)) {
			t.Errorf("%s: %+v; want its end, done, and the one later comment", state, got)
		}
		if word.Kind != KindComment || word.Move != work.MoveYou || word.Summary != "This broke the build." || !word.OccurredAt.Equal(hour(6)) {
			t.Errorf("%s: the later comment: %+v; want it, as your move", state, word)
		}
		if got := day(t, "prsDone", "PullRequest", "me/tool", rest, early, late); len(got) != 1 || got["hg-me-tool-5-comment-3"].Move != work.MoveYou {
			t.Errorf("%s, in your own repository: %+v; want only the later comment", state, got)
		}
		if got := day(t, "prsDone", "PullRequest", "me/tool", rest, early, late, by(4, "me", 7, "Fixed.", "")); len(got) != 0 {
			t.Errorf("%s, in your own repository, answered: %+v; want nothing", state, got)
		}
	}
}
