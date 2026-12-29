// Package work builds the "your work" board: every pull request and issue the account has in
// flight on GitHub, and the pull requests and issues waiting on it in repositories it maintains,
// each sorted by whose move it is.
package work

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/github"
)

// Whose move an item is.
const (
	MoveYou  = "you"
	MoveThem = "them"
	MoveDone = "done"
)

// Why an item is on the board.
const (
	RoleAuthor    = "author"    // you opened it
	RoleAssigned  = "assigned"  // it is assigned to you
	RoleInvolved  = "involved"  // you commented on it or were mentioned
	RoleReviewer  = "reviewer"  // your review was requested, or you reviewed it
	RoleMaintains = "maintains" // it is in a repository you maintain
)

// Check states.
const (
	CheckPassed  = "passed"
	CheckFailed  = "failed"
	CheckPending = "pending"
)

// Check is one named status check on a pull request's latest commit.
type Check struct {
	Name   string
	State  string // CheckPassed, CheckFailed or CheckPending
	Detail string // the check's own one-line description, e.g. "CLA signature required"
	At     *time.Time
	// Stopped marks a check that was halted instead of reaching a verdict: cancelled by hand or by
	// a newer push, or left stale by a new merge commit. Its State is CheckFailed, because it is
	// not a pass and GitHub will not merge over it, but nothing in the code failed and the next
	// step is to run it again rather than to read a log.
	Stopped bool
}

// splitFailed names the non-passing checks in a list, separating the ones that failed from the
// ones that were only stopped. Both block a merge; only the first kind is something to fix.
func splitFailed(checks []Check) (failed, stopped []string) {
	for _, c := range checks {
		if c.State != CheckFailed {
			continue
		}
		if c.Stopped {
			stopped = append(stopped, c.Name)
		} else {
			failed = append(failed, c.Name)
		}
	}
	return failed, stopped
}

// Thread is an unresolved review thread: an inline comment someone expects answered before merge.
type Thread struct {
	Author            string
	Bot               bool
	Body              string
	URL               string
	Path              string
	At                time.Time
	Outdated          bool // the code it points at has changed since
	AuthorAssociation string
	// RepliedLast is set when the newest comment in the thread is yours: you answered and the
	// reviewer has yet to resolve it.
	RepliedLast bool
}

// Activity is the most recent comment or review on an item from a person (bots are skipped).
type Activity struct {
	Author            string
	Body              string
	URL               string
	At                time.Time
	AuthorAssociation string
	// Written is set when At is the time of an edit that came after your last word: it is when the
	// comment was first written. Zero otherwise.
	Written time.Time
	// Review holds the review state (APPROVED, CHANGES_REQUESTED, COMMENTED) when the activity
	// was a review rather than a comment.
	Review string
	// Path is set for an inline review comment: the file it is on.
	Path string
	// Bot marks an inline comment from a review bot; such threads still block a merge.
	Bot bool
	// Replied is set only for activities that came from a review thread. true means the newest
	// comment in that thread is yours; false means the other side has the last word. It is a
	// pointer because nil is meaningful: a nil Replied marks an activity that did NOT come from a
	// review thread (an issue comment, a review body), where "whose move is it" is answered by the
	// item's own Move instead.
	Replied *bool
}

// Edited reports whether the activity is an edit that came after your last word.
func (a Activity) Edited() bool { return !a.Written.IsZero() }

// React is a reaction that answers the newest comment on an item.
type React struct {
	By      string
	Content string // GitHub's name for it: THUMBS_UP, EYES, HEART...
	At      time.Time
}

// Item is one pull request or issue, with a plain-language status.
type Item struct {
	PR        bool
	Repo      string
	Number    int
	Title     string
	URL       string
	Author    string
	Role      string
	State     string // OPEN, CLOSED or MERGED
	Draft     bool
	CreatedAt time.Time
	UpdatedAt time.Time
	ClosedAt  *time.Time

	// Pull request detail.
	ReviewDecision string   // APPROVED, CHANGES_REQUESTED, REVIEW_REQUIRED or ""
	Checks         string   // SUCCESS, FAILURE, ERROR, PENDING, EXPECTED or ""
	Conflict       bool     // GitHub reports a merge conflict
	Requested      []string // reviewers still asked to review
	ApprovedBy     []string
	ChangesBy      []string
	ChangesAt      *time.Time // latest changes-requested review
	ReviewedByMeAt *time.Time // your latest review, for pull requests you review
	LastCommitAt   *time.Time
	MergedBy       string
	StateReason    string // issues: COMPLETED, NOT_PLANNED, DUPLICATE
	MergeState     string // BEHIND, BLOCKED, CLEAN, DIRTY, DRAFT, HAS_HOOKS, UNKNOWN, UNSTABLE
	Base           string // the branch it merges into
	Head           string // the branch it comes from
	Labels         []string

	// Detail fetched for your own open pull requests only.
	HeadOID          string // the latest commit
	Recent           []Activity
	Threads          []Thread // unresolved review threads
	CheckList        []Check
	AwaitingApproval []string   // workflows a maintainer must approve before they run
	Fixes            []IssueRef // issues this pull request closes when merged
	BotReviews       []Activity // the latest reviews by bots, oldest first, for their findings
	BotChanges       []string   // bots whose standing review requests changes

	// Fetched for your own pull requests: who closed it, and who added each label and when.
	ClosedBy  string
	LabeledBy map[string]LabelEvent

	Assignees []string
	Comments  int
	Last      *Activity
	React     *React // the reaction that answers Last, if there is one: yours to theirs, or theirs to yours

	// Set by Classify.
	Move   string
	Status string   // one sentence: "Changes requested by @alice"
	Notes  []string // extra facts worth a glance: "Checks failing", "Merge conflict"
	Level  string   // "caution" or "ok" for a coloured marker; "" for neutral
	Since  time.Time
	// Personal is set when the next step is one only you can take (sign a CLA, answer a reviewer
	// in your own words), as opposed to a fix anyone with the branch could make.
	Personal string
	// Quote, when set, is the comment most worth reading before acting, if it is not Last.
	Quote *Activity
}

// LabelEvent is who added a label, and when.
type LabelEvent struct {
	Actor string
	At    time.Time
}

// IssueRef names an issue anywhere on GitHub.
type IssueRef struct {
	Repo   string
	Number int
}

// Board is everything the dashboard shows about your own work.
type Board struct {
	Login string
	// Sent is the work you sent out: your pull requests and the issues you opened, were assigned
	// or joined. Incoming is what waits on you as a maintainer or reviewer.
	Sent      []Item
	Incoming  []Item
	FetchedAt time.Time
	// Scope describes the repositories counted as yours, e.g. "repos owned by alice + org/name".
	Scope string
	// Cost and Remaining are the GraphQL points the last refresh used and the points left this hour.
	Cost, Remaining int
	// Cut names the lists meant to hold everything that don't: GitHub had more than was read.
	Cut []Cut
}

// Cut is a list the board means to read in full and read only the newest part of.
type Cut struct {
	Search string `json:"search"` // such as "prsOpen"
	Read   int    `json:"read"`
	Of     int    `json:"of"` // how many GitHub has
}

// Tracker refreshes the board and keeps the last good one when a refresh fails.
type Tracker struct {
	GH *github.Client
	// Maintain lists extra repositories ("owner/name") or organisations ("org") whose incoming
	// pull requests and issues count as yours. Repositories your account owns always count.
	Maintain []string
	// FinishedWindow is how far back merged and closed work is shown.
	FinishedWindow time.Duration
	Now            func() time.Time
	// Extra names pull requests you opened that GitHub's search may have missed (it can lag, or
	// leave some out); each one it returns that the board lacks is fetched on its own.
	Extra func() []IssueRef

	mu      sync.Mutex
	notMine map[string]bool // pull requests Extra named that turned out not to be yours
	login   string
	board   *Board
	err     string
	errAt   time.Time
	// partial is true when the last refresh replaced the board but GitHub refused part of it:
	// what is on screen is new and incomplete, not old and whole. The two read the same from
	// outside and call for opposite responses, so they are not collapsed into one flag.
	partial bool
	running bool

	lastComplete time.Time // see RefreshState
	failures     int
	unread       []string
	cut          []Cut
}

// RefreshState is how the refreshes themselves are going, whatever board is on screen.
type RefreshState struct {
	LastComplete time.Time // the last refresh with no error; zero before the first
	Failures     int       // refreshes in a row that ended in an error, partial ones included
	LastError    string    // the latest failure's text; "" after a complete refresh
	LastErrorAt  time.Time // when that was; it stays after a complete refresh
	// Missing names the board searches the latest refresh couldn't read, such as "prsOpen". It is
	// nil after a complete refresh, and when only the lookup of missed pull requests failed.
	Missing []string
	// Cut names the lists the latest refresh meant to read in full and couldn't, because GitHub had
	// more than the board's limit. It is nil when there is none, and when the refresh brought
	// nothing. Lists that show the latest few on purpose are never in it.
	Cut []Cut
}

// RefreshState says when the board was last read in full, and what has gone wrong since.
func (t *Tracker) RefreshState() RefreshState {
	t.mu.Lock()
	defer t.mu.Unlock()
	return RefreshState{LastComplete: t.lastComplete, Failures: t.failures, LastError: t.err, LastErrorAt: t.errAt,
		Missing: slices.Clone(t.unread), Cut: slices.Clone(t.cut)}
}

// Snapshot returns the last good board (nil before the first success), the last error if the most
// recent refresh failed, and whether that board is itself the partial result of a failed refresh.
func (t *Tracker) Snapshot() (*Board, string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.board, t.err, t.partial
}

// Refresh fetches the board once. Concurrent calls collapse into one.
func (t *Tracker) Refresh(ctx context.Context) error {
	t.mu.Lock()
	if t.running {
		t.mu.Unlock()
		return nil
	}
	t.running = true
	login := t.login
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		t.running = false
		t.mu.Unlock()
	}()

	now := t.now()
	if login == "" {
		l, err := viewerLogin(ctx, t.GH)
		if err != nil {
			t.fail(err, now)
			return err
		}
		login = l
	}
	window := t.FinishedWindow
	if window <= 0 {
		window = 30 * 24 * time.Hour
	}
	b, err := fetch(ctx, t.GH, login, t.Maintain, now.Add(-window))
	if b != nil && t.Extra != nil {
		if t.notMine == nil {
			t.notMine = map[string]bool{} // only Refresh touches it, and Refresh runs one at a time
		}
		if xerr := addMissing(ctx, t.GH, b, login, t.Extra(), now.Add(-window), t.notMine); xerr != nil && err == nil {
			err = xerr
		}
	}
	if b != nil {
		b.FetchedAt = now
		Classify(b, now)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.login, t.cut = login, nil
	if b != nil {
		t.cut = b.Cut
	}
	replaced := b != nil && (err == nil || len(b.Sent)+len(b.Incoming) > 0)
	if replaced {
		t.board = b
	}
	if err != nil {
		// Replaced despite the error means the board on screen is the partial one.
		t.err, t.errAt, t.partial = err.Error(), now, replaced
		t.failures++
		t.unread = nil
		var inc *incomplete
		if errors.As(err, &inc) {
			t.unread = inc.searches
		}
		return err
	}
	t.err, t.partial = "", false
	t.lastComplete, t.failures, t.unread = now, 0, nil
	return nil
}

// fail records a refresh that ended before its first search, so whatever is on screen is simply old.
func (t *Tracker) fail(err error, at time.Time) {
	t.mu.Lock()
	t.err, t.errAt = err.Error(), at
	t.failures++
	t.unread, t.cut = nil, nil
	for _, s := range boardSearches {
		t.unread = append(t.unread, s.Name)
	}
	t.mu.Unlock()
}

func (t *Tracker) now() time.Time {
	if t.Now != nil {
		return t.Now().UTC()
	}
	return time.Now().UTC()
}
