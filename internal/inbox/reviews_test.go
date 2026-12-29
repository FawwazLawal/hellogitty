package inbox

import (
	"testing"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/work"
)

// Five reviews on one of your open pull requests between two refreshes, as GitHub returns them:
// first a comment-review that asks for something, then approvals, one of them dismissed. Each is
// an entry, and the one with the request has the priority of a pull request comment.
func TestEveryReviewBetweenTwoRefreshesReachesTheInbox(t *testing.T) {
	const body = `{"data": {"prsOpen": {"nodes": [{
 "__typename": "PullRequest", "number": 5, "title": "Add a section", "url": "https://github.com/up/proj/pull/5", "state": "OPEN",
 "repository": {"nameWithOwner": "up/proj"}, "author": {"login": "me", "__typename": "User"}, "reviewDecision": "APPROVED",
 "reviews": {"nodes": [
   {"author": {"login": "lead", "__typename": "User"}, "state": "APPROVED", "body": "", "submittedAt": "2026-10-17T23:47:08Z", "url": "https://github.com/up/proj/pull/5#pullrequestreview-15"}]},
 "botReviews": {"nodes": [
   {"author": {"login": "lead", "__typename": "User"}, "state": "COMMENTED", "body": "Please merge main and renumber the section.", "submittedAt": "2026-10-17T17:57:27Z", "url": "https://github.com/up/proj/pull/5#pullrequestreview-11", "authorAssociation": "MEMBER"},
   {"author": {"login": "lead", "__typename": "User"}, "state": "APPROVED", "body": "", "submittedAt": "2026-10-17T21:15:02Z", "url": "https://github.com/up/proj/pull/5#pullrequestreview-12"},
   {"author": {"login": "lead", "__typename": "User"}, "state": "DISMISSED", "body": "", "submittedAt": "2026-10-17T21:15:18Z", "url": "https://github.com/up/proj/pull/5#pullrequestreview-13"},
   {"author": {"login": "lead", "__typename": "User"}, "state": "APPROVED", "body": "", "submittedAt": "2026-10-17T23:46:49Z", "url": "https://github.com/up/proj/pull/5#pullrequestreview-14"},
   {"author": {"login": "lead", "__typename": "User"}, "state": "APPROVED", "body": "", "submittedAt": "2026-10-17T23:47:08Z", "url": "https://github.com/up/proj/pull/5#pullrequestreview-15"}]},
 "comments": {"totalCount": 1, "nodes": [
   {"author": {"login": "lead", "__typename": "User"}, "body": "Thanks!", "createdAt": "2026-10-17T12:00:00Z", "url": "https://github.com/up/proj/pull/5#issuecomment-9"}]}}]}}}`
	b, err := work.Decode([]byte(body), "me", nil, "", t0)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Entry{}
	entries := Build(b, nil, seenAt(map[string]time.Time{}, t0))
	for _, e := range entries {
		byID[e.ID] = e
	}
	for id, state := range map[string]string{"11": "COMMENTED", "12": "APPROVED", "13": "DISMISSED", "14": "APPROVED", "15": "APPROVED"} {
		e, ok := byID["hg-up-proj-5-review-"+id]
		if !ok || e.Kind != KindReview || e.ReviewState != state || e.Actor != "lead" {
			t.Errorf("review %s: %+v; want a %s entry for the %s review", id, e, KindReview, state)
		}
	}
	comment, asks := byID["hg-up-proj-5-comment-9"], byID["hg-up-proj-5-review-11"]
	if asks.Body != "Please merge main and renumber the section." || asks.AuthorAssociation != "MEMBER" ||
		asks.Summary != "COMMENTED: Please merge main and renumber the section." {
		t.Errorf("the review that asks for something: %+v; want its words", asks)
	}
	if comment.ID == "" || asks.Priority != comment.Priority {
		t.Errorf("priority %q, a comment's %q; want the same", asks.Priority, comment.Priority)
	}
	if len(entries) != 6 {
		t.Errorf("%d entries; want the comment and the five reviews, once each", len(entries))
	}
}
