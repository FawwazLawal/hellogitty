package work

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// clock is n hours into the day these tests happen on.
func clock(n int) string {
	return time.Date(2026, 10, 17, n, 0, 0, 0, time.UTC).Format(time.RFC3339)
}

// spoken is one comment as GitHub returns it, written at the given hour; more adds an edit or
// reactions.
func spoken(id int, who, association string, hour int, body, more string) string {
	return fmt.Sprintf(`{"author": {"login": %q, "__typename": "User"}, "authorAssociation": %q, "createdAt": %q, "body": %q, "url": "https://github.com/up/proj/pull/5#issuecomment-%d"%s}`,
		who, association, clock(hour), body, id, more)
}

func edited(who, kind string, hour int) string {
	return fmt.Sprintf(`, "lastEditedAt": %q, "editor": {"login": %q, "__typename": %q}`, clock(hour), who, kind)
}

func reacted(who, kind, content string, hour int) string {
	return fmt.Sprintf(`, "reactions": {"nodes": [{"content": %q, "createdAt": %q, "user": {"login": %q, "__typename": %q}}]}`, content, clock(hour), who, kind)
}

// boardWith is the classified item a board shows for one pull request or issue you opened.
func boardWith(t *testing.T, search, kind, rest string, comments ...string) Item {
	t.Helper()
	b, err := Decode([]byte(fmt.Sprintf(`{"data": {%q: {"nodes": [{"__typename": %q, "number": 5, "url": "https://github.com/up/proj/pull/5",
		"repository": {"nameWithOwner": "up/proj"}, "author": {"login": "me", "__typename": "User"}, %s,
		"comments": {"totalCount": %d, "nodes": [%s]}}]}}}`, search, kind, rest, len(comments), strings.Join(comments, ","))), "me", nil, "", now)
	if err != nil || len(b.Sent) != 1 {
		t.Fatalf("board %+v, %v; want one item", b, err)
	}
	return b.Sent[0]
}

// An edit of someone's comment is news when it comes after your last word, and nothing but a new
// text when it doesn't, on your pull requests and on your issues.
func TestAnEditAfterYourLastWordIsYourMove(t *testing.T) {
	asked := func(more string) string { return spoken(1, "lead", "MEMBER", 1, "Which version?", more) }
	mine := func(hour int) string { return spoken(2, "me", "NONE", hour, "The newest one.", "") }
	for name, c := range map[string]struct {
		comments []string
		move     string
		status   string
	}{
		"edited after your answer":            {[]string{asked(edited("lead", "User", 3)), mine(2)}, MoveYou, "@lead edited a comment"},
		"edited before your answer":           {[]string{asked(edited("lead", "User", 2)), mine(3)}, MoveThem, "You replied; waiting for a response"},
		"edited by a bot after your answer":   {[]string{asked(edited("tidy[bot]", "Bot", 3)), mine(2)}, MoveThem, "You replied; waiting for a response"},
		"edited by you after your answer":     {[]string{asked(edited("me", "User", 3)), mine(2)}, MoveThem, "You replied; waiting for a response"},
		"edited after your reaction":          {[]string{asked(edited("lead", "User", 3) + reacted("me", "User", "EYES", 2))}, MoveYou, "@lead edited a comment"},
		"edited before your reaction":         {[]string{asked(edited("lead", "User", 2) + reacted("me", "User", "EYES", 3))}, MoveThem, "You reacted \U0001F440 to @lead's comment"},
		"your own comment, edited afterwards": {[]string{asked(""), spoken(2, "me", "NONE", 2, "The newest one.", edited("me", "User", 3))}, MoveThem, "You replied; waiting for a response"},
	} {
		for search, kind := range map[string]string{"prsOpen": "PullRequest", "issues": "Issue"} {
			it := boardWith(t, search, kind, `"state": "OPEN"`, c.comments...)
			if it.Move != c.move || it.Status != c.status {
				t.Errorf("%s, %s: move %q, %q; want %q, %q", kind, name, it.Move, it.Status, c.move, c.status)
			}
		}
	}
}

// A reaction answers a comment, both ways. Theirs counts from a person who can write to the
// repository; yours counts for the newest comment only.
func TestAReactionIsAnAnswer(t *testing.T) {
	asked := spoken(1, "lead", "MEMBER", 1, "Which version?", "")
	mine := func(more string) string { return spoken(2, "me", "NONE", 2, "The newest one.", more) }
	const waiting = "You replied; waiting for a response"
	for name, c := range map[string]struct {
		comments []string
		move     string
		status   string
	}{
		"a maintainer to yours":                {[]string{asked, mine(reacted("lead", "User", "THUMBS_UP", 3))}, MoveThem, "@lead reacted \U0001F44D to your comment"},
		"a maintainer to yours, then edits it": {[]string{asked, mine(edited("lead", "User", 4) + reacted("lead", "User", "THUMBS_UP", 3))}, MoveThem, "@lead reacted \U0001F44D to your comment"},
		"a passer-by to yours":                 {[]string{asked, mine(reacted("someone", "User", "THUMBS_UP", 3))}, MoveThem, waiting},
		"a bot to yours":                       {[]string{asked, mine(reacted("lead-bot", "User", "THUMBS_UP", 3))}, MoveThem, waiting},
		"you to your own":                      {[]string{asked, mine(reacted("me", "User", "THUMBS_UP", 3))}, MoveThem, waiting},
		"you to theirs":                        {[]string{spoken(1, "lead", "MEMBER", 1, "Thanks!", reacted("me", "User", "HEART", 2))}, MoveThem, "You reacted \u2764\uFE0F to @lead's comment"},
		"a maintainer to another's":            {[]string{spoken(1, "user", "NONE", 1, "Any news?", reacted("lead", "User", "EYES", 2))}, MoveYou, ""},
		"you to an older one, then they ask":   {[]string{spoken(1, "lead", "MEMBER", 1, "Thanks!", reacted("me", "User", "HEART", 4)), spoken(3, "lead", "MEMBER", 3, "And this?", "")}, MoveYou, ""},
	} {
		for search, kind := range map[string]string{"prsOpen": "PullRequest", "issues": "Issue"} {
			it := boardWith(t, search, kind, `"state": "OPEN"`, c.comments...)
			if it.Move != c.move || (c.status != "" && it.Status != c.status) {
				t.Errorf("%s, %s: move %q, %q; want %q, %q", kind, name, it.Move, it.Status, c.move, c.status)
			}
		}
	}
}

// A bot's reaction answers nothing, even on an issue the bot opened, where a person's would count.
func TestABotsReactionNeverAnswers(t *testing.T) {
	for who, status := range map[string]string{"tidy-bot": "You replied; waiting for a response", "opener": "@opener reacted \U0001F44D to your comment"} {
		b, err := Decode([]byte(fmt.Sprintf(`{"data": {"issues": {"nodes": [{"__typename": "Issue", "number": 5, "url": "https://github.com/up/proj/issues/5", "state": "OPEN",
			"repository": {"nameWithOwner": "up/proj"}, "author": {"login": %q, "__typename": "User"}, "comments": {"totalCount": 1, "nodes": [%s]}}]}}}`,
			who, spoken(1, "me", "NONE", 1, "Is this still so?", reacted(who, "User", "THUMBS_UP", 2)))), "me", nil, "", now)
		if err != nil || len(b.Sent) != 1 {
			t.Fatalf("board %+v, %v; want one item", b, err)
		}
		if it := b.Sent[0]; it.Move != MoveThem || it.Status != status {
			t.Errorf("opened and answered by %s: move %q, %q; want theirs, %q", who, it.Move, it.Status, status)
		}
	}
}

// The threads a board lists are the ones that block a merge, so a finished pull request has none,
// though a thread was left open.
func TestAFinishedPullRequestListsNoOpenThreads(t *testing.T) {
	const threads = `, "reviewThreads": {"nodes": [{"isResolved": false, "path": "a.go",
		"comments": {"nodes": [{"author": {"login": "lead", "__typename": "User"}, "body": "Why?", "createdAt": "2026-10-17T01:00:00Z", "url": "https://github.com/up/proj/pull/5#discussion_r1"}]}}]}`
	for state, want := range map[string]int{"OPEN": 1, "MERGED": 0, "CLOSED": 0} {
		it := boardWith(t, "prsOpen", "PullRequest", fmt.Sprintf(`"state": %q, "closedAt": %q%s`, state, clock(5), threads))
		if len(it.Threads) != want {
			t.Errorf("%s: %d open threads; want %d", state, len(it.Threads), want)
		}
	}
}

// What someone writes on your pull request after it was merged or closed is your move until you
// answer, react or settle the thread; what came before that is over.
func TestAWordAfterTheMergeIsYourMove(t *testing.T) {
	lead := func(hour int, more string) string {
		return spoken(1, "lead", "MEMBER", hour, "This broke the build.", more)
	}
	mine := spoken(2, "me", "NONE", 7, "On it.", "")
	thread := func(who, kind string, hour int, resolved bool) string {
		return fmt.Sprintf(`, "reviewThreads": {"nodes": [{"isResolved": %v, "path": "a.go",
			"comments": {"nodes": [{"author": {"login": "lead", "__typename": "User"}, "body": "Why?", "createdAt": %q, "url": "https://github.com/up/proj/pull/5#discussion_r1"}]},
			"latest": {"nodes": [{"author": {"login": %q, "__typename": %q}, "body": "And here?", "createdAt": %q, "url": "https://github.com/up/proj/pull/5#discussion_r2"}]}}]}`,
			resolved, clock(1), who, kind, clock(hour))
	}
	for name, c := range map[string]struct {
		threads  string
		comments []string
		yours    bool
	}{
		"nothing after it":               {"", nil, false},
		"a comment before it":            {"", []string{lead(4, "")}, false},
		"a comment after it":             {"", []string{lead(6, "")}, true},
		"an edit after it":               {"", []string{lead(4, edited("lead", "User", 6))}, true},
		"answered":                       {"", []string{lead(6, ""), mine}, false},
		"answered by a reaction":         {"", []string{lead(6, reacted("me", "User", "EYES", 7))}, false},
		"a bot's comment after it":       {"", []string{spoken(1, "lead-bot", "NONE", 6, "Released.", "")}, false},
		"your own comment after it":      {"", []string{mine}, false},
		"a comment on the code after it": {thread("lead", "User", 6, false), nil, true},
		"one before it":                  {thread("lead", "User", 4, false), nil, false},
		"one you answered":               {thread("me", "User", 6, false), nil, false},
		"one in a settled thread":        {thread("lead", "User", 6, true), nil, false},
		"one by a bot":                   {thread("lead-bot", "User", 6, false), nil, false},
	} {
		for state, says := range map[string]string{"MERGED": "Merged by @lead", "CLOSED": "Closed without merging"} {
			it := boardWith(t, "prsDone", "PullRequest", fmt.Sprintf(`"state": %q, "closedAt": %q, "mergedBy": {"login": "lead"}%s`, state, clock(5), c.threads), c.comments...)
			if !c.yours {
				if it.Move != MoveDone || it.Status != says {
					t.Errorf("%s, %s: move %q, %q; want done, %q", state, name, it.Move, it.Status, says)
				}
				continue
			}
			if it.Move != MoveYou || !strings.HasPrefix(it.Status, says+"; @lead ") || !strings.HasSuffix(it.Status, " after that") || it.Since.Format(time.RFC3339) != clock(6) {
				t.Errorf("%s, %s: move %q since %v, %q; want yours since %s, and why", state, name, it.Move, it.Since, it.Status, clock(6))
			}
		}
	}
}

var (
	defines = regexp.MustCompile(`fragment (\w+) on `)
	spreads = regexp.MustCompile(`\.\.\.(\w+)`)
)

// GitHub refuses a query that uses a fragment it doesn't define, or defines one it doesn't use.
func TestEachQueryDefinesTheFragmentsItUses(t *testing.T) {
	names := func(re *regexp.Regexp, q string) []string {
		var out []string
		for _, m := range re.FindAllStringSubmatch(q, -1) {
			out = append(out, m[1])
		}
		slices.Sort(out)
		return out
	}
	queries := map[string]string{"the whole board": boardQuery, "missed pull requests": prFragments + "{ ...pr ...detail ...mine }"}
	for _, s := range boardSearches {
		queries[s.Name] = subQuery(s.Name, s.First, s.Body, s.Frags)
		queries[s.Name+", paged"] = pagedSubQuery(s.Name, s.First, s.Body, s.Frags)
	}
	for name, q := range queries {
		defined, used := names(defines, q), slices.Compact(names(spreads, q))
		if !slices.Equal(defined, used) {
			t.Errorf("%s defines %v and uses %v; want the same", name, defined, used)
		}
	}
}
