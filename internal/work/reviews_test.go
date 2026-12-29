package work

import (
	"encoding/json"
	"testing"
)

// reviewed is one open pull request of yours as GitHub returns it: reviews holds only the newest
// review, botReviews the last ten by anyone. After the one that asks for something come an empty
// one, a bot's, and your own, which is what a reply on a line of the code leaves behind.
const reviewed = `{"__typename": "PullRequest", "number": 5, "url": "https://github.com/up/proj/pull/5", "state": "OPEN",
 "repository": {"nameWithOwner": "up/proj"}, "author": {"login": "me", "__typename": "User"},
 "reviews": {"nodes": [
   {"author": {"login": "me", "__typename": "User"}, "state": "COMMENTED", "body": "", "submittedAt": "2026-10-17T04:00:00Z", "url": "https://github.com/up/proj/pull/5#pullrequestreview-14"}]},
 "botReviews": {"nodes": [
   {"author": {"login": "lead", "__typename": "User"}, "state": "COMMENTED", "body": "Please merge main and renumber the section.", "submittedAt": "2026-10-17T01:00:00Z", "url": "https://github.com/up/proj/pull/5#pullrequestreview-11", "authorAssociation": "MEMBER"},
   {"author": {"login": "lead", "__typename": "User"}, "state": "COMMENTED", "body": " ", "submittedAt": "2026-10-17T02:00:00Z", "url": "https://github.com/up/proj/pull/5#pullrequestreview-12"},
   {"author": {"login": "coderabbitai", "__typename": "Bot"}, "state": "COMMENTED", "body": "Actionable comments posted: 0", "submittedAt": "2026-10-17T03:00:00Z", "url": "https://github.com/up/proj/pull/5#pullrequestreview-13"},
   {"author": {"login": "me", "__typename": "User"}, "state": "COMMENTED", "body": "", "submittedAt": "2026-10-17T04:00:00Z", "url": "https://github.com/up/proj/pull/5#pullrequestreview-14"}]}}`

// A review that asks for something is still the newest word from a person, and still recent
// activity, after empty, automatic and own reviews come behind it.
func TestAReviewIsNotHiddenByLaterOnes(t *testing.T) {
	var n node
	if err := json.Unmarshal([]byte(reviewed), &n); err != nil {
		t.Fatal(err)
	}
	it := toItem(n, RoleAuthor, "me")
	if len(it.Recent) != 1 || it.Recent[0].Author != "lead" || it.Recent[0].Review != "COMMENTED" ||
		it.Recent[0].Body != "Please merge main and renumber the section." || it.Recent[0].AuthorAssociation != "MEMBER" {
		t.Errorf("recent: %+v; want only the review that asks for something", it.Recent)
	}
	if it.Last == nil || it.Last.Author != "lead" || it.Last.Review != "COMMENTED" {
		t.Errorf("last: %+v; want the review that asks for something", it.Last)
	}
	b := &Board{Login: "me", Sent: []Item{it}}
	Classify(b, now)
	if got := b.Sent[0]; got.Move != MoveYou {
		t.Errorf("move %q, %q; want yours: a person asked for something", got.Move, got.Status)
	}
}

// The newest review counts once when both lists carry it, and still counts when only the short
// list does, as on a pull request that isn't yours.
func TestReviewsJoinsBothLists(t *testing.T) {
	var both, short node
	a := comment{URL: "u#pullrequestreview-1", State: "APPROVED"}
	b := comment{URL: "u#pullrequestreview-2", State: "APPROVED"}
	both.BotReviews.Nodes, both.Reviews.Nodes = []comment{a, b}, []comment{b}
	short.Reviews.Nodes = []comment{b}
	if got := both.reviews(); len(got) != 2 || got[0].URL != a.URL || got[1].URL != b.URL {
		t.Errorf("both lists: %+v; want the two reviews once each, in order", got)
	}
	if got := short.reviews(); len(got) != 1 || got[0].URL != b.URL {
		t.Errorf("short list only: %+v; want its review", got)
	}
	both.BotReviews.Nodes = []comment{a}
	if got := both.reviews(); len(got) != 2 || len(both.BotReviews.Nodes) != 1 {
		t.Errorf("a review only the short list has: %+v; want both", got)
	}
}
