// Package inbox writes a small JSON file of recent events on your own open pull requests, on
// watched issues, and on issues where someone else may be doing the work you planned, so a script can pick them up without calling GitHub. The file is rewritten in full
// after every refresh with everything currently pertinent; a reader tells new entries from seen ones
// by their ids, which stay the same for the same real-world event across rewrites.
package inbox

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/store"
	"github.com/FawwazLawal/hellogitty/internal/work"
)

// Entry kinds.
const (
	KindComment  = "pr_comment"
	KindReview   = "pr_review"
	KindState    = "pr_state"
	KindWatched  = "watched_issue"
	KindLabel    = "pr_label"      // a label someone added to a pull request you opened, unless it is a known-benign one
	KindBot      = "pr_bot"        // a bot's open findings on a pull request you opened: one entry per pull request
	KindNewIssue = "new_issue"     // a new issue plausibly yours to take, in a repository where you plan work
	KindIssue    = "issue_comment" // a reply on an issue that is your move: one you opened or were assigned, or one that mentions you
	KindOverlap      = "issue_overlap"       // someone else is on an issue you plan to take: a PR, an assignee, a claim, a close
	KindSimilar      = "issue_similar"       // another PR's title shares the subject; only worth a look
	KindCrossRef     = "pr_cross_reference"
	KindCommentReply = "issue_comment_reply" // someone replied to our comment on an issue
)

type Entry struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	Repo       string    `json:"repo"`
	Number     int       `json:"number"`
	URL        string    `json:"url"`
	Actor      string    `json:"actor"`
	OccurredAt time.Time `json:"occurred_at"`
	Summary    string    `json:"summary"`
	// Priority is "high" for what must never wait: your pull request closed without merging, or a
	// label nobody has said is harmless. Absent otherwise.
	Priority string `json:"priority,omitempty"`

	Body              string     `json:"body,omitempty"`
	ReviewState       string     `json:"review_state,omitempty"`
	Path              string     `json:"path,omitempty"`
	AuthorAssociation string     `json:"author_association,omitempty"`
	FirstSeenAt       *time.Time `json:"first_seen_at,omitempty"`
	AgeHours          float64    `json:"age_hours,omitempty"`

	// Move is the item's own whose-move-is-it answer ("you", "them", "done"), for every entry
	// built from a work.Item. Empty on entries that have no Item behind them (watched_issue,
	// new_issue, issue_overlap, issue_similar, pr_cross_reference, issue_comment_reply): guessing
	// Move from the other fields would be a derived answer standing in for a measured one.
	Move string `json:"move,omitempty"`

	// Replied is set only on entries built from a review-thread activity. true means the newest
	// comment in that thread is ours; false means the maintainer has the last word. It is a
	// pointer because `omitempty` on a plain bool omits false — and false is the one value a
	// drain reader needs most. Absent means this entry did not come from a review thread; the
	// caller should look at Move instead.
	Replied *bool `json:"replied,omitempty"`

	// ThreadURL is the review thread's permalink, set together with Replied and never on its own.
	// Reading one without the other would be a half-answer about a different URL than the entry's.
	ThreadURL string `json:"thread_url,omitempty"`

	// No thread_resolved field is shipped on purpose: fetch.go:489 drops resolved review threads
	// before Thread is ever built, so a field derived from this data would be a constant false — a
	// check that cannot go red. Resolved threads are not available here; they could be, by widening
	// Item.Threads's eight consumers across the product, and that is a separate change.
}

const SchemaVersion = 3

type File struct {
	SchemaVersion int       `json:"schema_version"`
	GeneratedAt   time.Time `json:"generated_at"`
	// RefreshIntervalMinutes is how often the work-board refresh rewrites this file. It is not a
	// poll interval (snapshot.json carries the poll loop's own value under its own key); every entry
	// here comes from the work-board fetch that runs on this cadence.
	RefreshIntervalMinutes int `json:"refresh_interval_minutes"`
	// BoardPartial is true when this file was written from a work-board refresh that GitHub refused
	// part of: the entries are the best available — the last-good set merged with whatever the
	// partial cycle produced — not fabricated as complete. Omitted on a full-cycle write so a tolerant
	// consumer can read every file without special-casing, while a consumer that needs a full view
	// can wait for a file where this is absent or false.
	BoardPartial bool    `json:"board_partial,omitempty"`
	Entries      []Entry `json:"entries"`
}

// MergeEntries returns every unique entry across prev and next, keyed by Entry.ID; where the id
// appears in both, next wins (its data is fresher). The result is Sorted, so a caller writing
// the file reads the same order it would from a single fetch. Nil inputs are treated as empty.
//
// A partial work-board refresh may drop entries wholesale rather than evict them one by one, so
// merging the last-good set with the partial's output preserves what is really pertinent now
// without relying on the partial fetch to have included it. Where it did, next's version (same id,
// possibly newer Body / Priority / Replied) replaces prev's.
func MergeEntries(prev, next []Entry) []Entry {
	if len(prev) == 0 {
		return append([]Entry(nil), next...)
	}
	byID := make(map[string]int, len(prev)+len(next))
	out := make([]Entry, 0, len(prev)+len(next))
	for _, e := range prev {
		byID[e.ID] = len(out)
		out = append(out, e)
	}
	for _, e := range next {
		if i, ok := byID[e.ID]; ok {
			out[i] = e
			continue
		}
		byID[e.ID] = len(out)
		out = append(out, e)
	}
	return Sorted(out)
}

// FirstSeen returns a stable time for an event GitHub does not timestamp (the first time it was
// seen); see store.FirstSeen.
type FirstSeen func(id string) time.Time

var fragment = regexp.MustCompile(`#(issuecomment|pullrequestreview|discussion_r)-?(\d+)$`)

// Build lists what is pertinent now: comments, reviews and state changes on pull requests you
// opened, replies that made an issue your move, and watched issues someone claimed or closed.
// Nothing else: no new issues, repo health, other people's pull requests, or our own finished
// work (a pull request the owner merged themselves is not news; one an upstream maintainer merged
// is, so the filter requires both Move == "done" AND the repo being ours).
func Build(b *work.Board, reports []store.RepoReport, seen FirstSeen) []Entry {
	var out []Entry
	if b != nil {
		for _, it := range b.Sent {
			if it.PR && it.Role == work.RoleAuthor {
				out = append(out, prEntries(it, b.Login, seen)...)
				out = append(out, labelEntries(it, b.Login, seen)...)
				if e, ok := botEntry(it); ok {
					out = append(out, e)
				}
			}
			if e, ok := issueEntry(it, b.Login, seen); ok {
				out = append(out, e)
			}
		}
		out = dropOwnDone(out, b.Login)
	}
	for _, r := range reports {
		for _, w := range r.Watch {
			if e, ok := watchEntry(r, w, seen); ok {
				out = append(out, e)
			}
		}
	}
	sortEntries(out)
	return out
}

// dropOwnDone removes entries whose Move is "done" AND whose repo's owner is the viewer's: a
// pull request the owner merged themselves is not news. An upstream maintainer merging our work is
// the outcome this product exists to surface, so the rule needs both halves. Owner casing on
// GitHub is not always the login's casing — FawwazLawal vs fawwazlawal — so the compare is
// case-insensitive on the owner segment.
func dropOwnDone(entries []Entry, login string) []Entry {
	if login == "" {
		return entries
	}
	out := entries[:0]
	for _, e := range entries {
		if e.Move == work.MoveDone && ownRepo(e.Repo, login) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// moveOf is whose move the pull request's own state is: a finished one asks for nothing, even while
// a comment someone wrote on it afterwards does.
func moveOf(it work.Item) string {
	if finished(it) {
		return work.MoveDone
	}
	return it.Move
}

func finished(it work.Item) bool { return it.State == "MERGED" || it.State == "CLOSED" }

// ownRepo reports whether login owns repo ("owner/name").
func ownRepo(repo, login string) bool {
	owner, _, _ := strings.Cut(repo, "/")
	return strings.EqualFold(owner, login)
}

// WithOverlaps adds what the overlap watcher reported, for the issues it is still watching: one
// entry per issue, the report of something that happened if there is one, else the "worth a look".
// An issue that leaves the watch list takes its entry with it. A watched-issue entry for the same
// issue is dropped, so each issue says one thing.
func WithOverlaps(entries []Entry, rows []store.Overlap, watching map[string]bool) []Entry {
	pick := map[string]store.Overlap{}
	var order []string
	for _, o := range rows {
		k := strings.ToLower(o.Repo) + "#" + strconv.Itoa(o.Number)
		if !watching[k] {
			continue
		}
		prev, ok := pick[k]
		if !ok {
			order = append(order, k)
		}
		if !ok || (o.Hard && !prev.Hard) {
			pick[k] = o
		}
	}
	if len(pick) == 0 {
		return entries
	}
	out := make([]Entry, 0, len(entries)+len(pick))
	for _, e := range entries {
		if _, dup := pick[strings.ToLower(e.Repo)+"#"+strconv.Itoa(e.Number)]; dup && e.Kind == KindWatched {
			continue
		}
		out = append(out, e)
	}
	for _, k := range order {
		o := pick[k]
		id, kind := "hg-"+slug(o.Repo)+"-"+strconv.Itoa(o.Number)+"-", KindSimilar
		if o.Hard {
			id, kind = id+"overlap-"+o.Signal, KindOverlap
		} else {
			id += o.Signal
		}
		at := o.OccurredAt
		if at.IsZero() {
			at = o.ReportedAt
		}
		out = append(out, Entry{ID: id, Kind: kind, Repo: o.Repo, Number: o.Number, URL: o.URL, Actor: o.Actor,
			OccurredAt: at.UTC(), Summary: o.Summary})
	}
	sortEntries(out)
	return out
}

func sortEntries(out []Entry) {
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].OccurredAt.Equal(out[j].OccurredAt) {
			return out[i].OccurredAt.Before(out[j].OccurredAt)
		}
		return out[i].ID < out[j].ID
	})
}

// said lists what others wrote on the pull request, one entry each: on an open one everything the
// board fetched, on a finished one only what came after it was merged or closed.
func said(it work.Item, entry func(id, kind, url, actor string, at time.Time, summary string) Entry) []Entry {
	var out []Entry
	for _, a := range it.Recent {
		if a.Bot {
			continue // a bot's findings are one pr_bot entry for the whole pull request, not one per comment
		}
		if finished(it) && (it.ClosedAt == nil || !a.At.After(*it.ClosedAt)) {
			continue
		}
		kind, summary := KindComment, oneLine(a.Body, 160)
		if a.Review != "" {
			kind = KindReview
			summary = a.Review
			if threads := humanThreads(it.Threads); threads > 0 && a.Review == "CHANGES_REQUESTED" {
				summary += ", " + plural(threads, "unresolved inline comment")
			}
			if a.Body != "" {
				summary += ": " + oneLine(a.Body, 140)
			}
		} else if a.Path != "" {
			summary = "Inline on " + filepath.Base(a.Path) + ": " + oneLine(a.Body, 140)
		}
		if summary == "" {
			summary = "Commented"
		}
		if a.Edited() {
			summary = "Edited: " + summary
		}
		e := entry(activityID(a), kind, a.URL, a.Author, a.At, summary)
		e.Body = a.Body
		e.ReviewState = a.Review
		e.Path = a.Path
		e.AuthorAssociation = a.AuthorAssociation
		// Replied and ThreadURL ride together: either both set, or neither. recent() leaves
		// a.Replied nil for issue-comment and review-body activities, so those entries omit the
		// field pair and the drain reader looks at Move instead.
		if a.Replied != nil {
			replied := *a.Replied
			e.Replied = &replied
			e.ThreadURL = a.URL
		}
		out = append(out, e)
	}
	return out
}

func prEntries(it work.Item, login string, seen FirstSeen) []Entry {
	base := "hg-" + slug(it.Repo) + "-" + strconv.Itoa(it.Number) + "-"
	// entry carries the item's whose-move answer onto every pr_* entry it builds — merged, closed,
	// changes-requested, ci-red, conflict and the per-activity rows below. The closure sees it
	// directly so no caller has to remember.
	entry := func(id, kind, url, actor string, at time.Time, summary string) Entry {
		if url == "" {
			url = it.URL
		}
		if at.IsZero() {
			at = seen(base + id)
		}
		return Entry{ID: base + id, Kind: kind, Repo: it.Repo, Number: it.Number, URL: url, Actor: actor, OccurredAt: at.UTC(), Summary: summary, Move: it.Move}
	}
	var out []Entry
	switch it.State {
	case "MERGED":
		at := it.UpdatedAt
		if it.ClosedAt != nil {
			at = *it.ClosedAt
		}
		summary := "Merged"
		if it.MergedBy != "" {
			summary = "Merged by @" + it.MergedBy
		}
		merged := entry("merged", KindState, "", it.MergedBy, at, summary)
		merged.Move = moveOf(it)
		return append(append(out, merged), said(it, entry)...)
	case "CLOSED":
		at := it.UpdatedAt
		if it.ClosedAt != nil {
			at = *it.ClosedAt
		}
		if it.ClosedBy != "" && strings.EqualFold(it.ClosedBy, login) {
			closed := entry("closed", KindState, "", it.ClosedBy, at, "You closed it without merging")
			closed.Move = moveOf(it)
			return append(append(out, closed), said(it, entry)...)
		}
		e := entry("closed", KindState, "", it.ClosedBy, at, closedSummary(it))
		e.Priority, e.Move = "high", moveOf(it)
		return append(append(out, e), said(it, entry)...)
	}
	out = append(out, said(it, entry)...)

	reviewed := false
	for _, a := range it.Recent {
		at := a.At
		if a.Edited() {
			at = a.Written
		}
		if a.Review == "CHANGES_REQUESTED" && it.ChangesAt != nil && at.Equal(*it.ChangesAt) {
			reviewed = true // the review entry already says it
		}
	}
	if it.ReviewDecision == "CHANGES_REQUESTED" && it.ChangesAt != nil && !reviewed {
		out = append(out, entry("changes-requested-"+strconv.FormatInt(it.ChangesAt.Unix(), 10), KindState, "",
			strings.Join(it.ChangesBy, ","), *it.ChangesAt, "Changes requested by "+at(it.ChangesBy)))
	}
	if failing, stopped := failed(it.CheckList); len(failing)+len(stopped) > 0 || (len(it.CheckList) == 0 && (it.Checks == "FAILURE" || it.Checks == "ERROR")) {
		id := "ci-red-" + short(it.HeadOID) + "-" + ciDigest(failing, stopped)
		when := latestTime(it.CheckList)
		if when.IsZero() {
			when = seen(base + id)
		}
		out = append(out, entry(id, KindState, "", "", when, ciSummary(failing, stopped)))
	}
	if it.Conflict || it.MergeState == "DIRTY" {
		id := "conflict-" + short(it.HeadOID)
		out = append(out, entry(id, KindState, "", "", seen(base+id), "Merge conflict with "+branch(it.Base)))
	}
	return out
}

var (
	actionableCount = regexp.MustCompile(`(?i)actionable comments posted:\s*(\d+)`)
	badgeLine       = regexp.MustCompile(`^\s*\*\*[^\n]*\|[^\n]*\n+`) // "**🎯 Correctness** | **🟡 Minor**"
)

// finding is one thing a bot asks to be fixed.
type finding struct {
	bot, id, what string
	at            time.Time
	// thread is true when this finding came from an unresolved review thread, in which case url is
	// that thread's permalink and repliedLast says whether our comment is the newest in it. For
	// non-thread findings (a BotChanges standing review, an "actionable comments posted" tally),
	// thread is false and repliedLast is ignored — see botEntry for how that forces Replied.
	thread      bool
	url         string
	repliedLast bool
}

// botEntry reports what bots still ask to be fixed on an open pull request you opened, as one entry
// for the whole pull request. Only findings count, never chatter:
//   - a bot's review comment on the code that is still unresolved and on current code;
//   - a bot's standing "changes requested" review;
//   - a bot review saying "Actionable comments posted: N" with N above zero, when no commit has
//     come since (after a push the review threads above are the truth: bots resolve their own
//     threads when a commit addresses them).
//
// Summaries, coverage reports, "LGTM" and canned prompts never match any of these. Failing checks,
// including a CLA check, already have their own ci-red entry. The id carries the newest finding, so
// a re-review replaces the entry instead of adding one, and the entry goes when nothing is left.
//
// Replied/ThreadURL ride with the entry only when at least one finding came from a review thread.
// A non-thread finding beside an answered thread — a BotChanges standing review, or an "actionable
// comments posted" tally — forces Replied to false: a finding with no thread is one we have
// demonstrably not answered inline, so the entry can never read as answered.
func botEntry(it work.Item) (Entry, bool) {
	if !it.PR || it.Role != work.RoleAuthor || it.State != "OPEN" {
		return Entry{}, false
	}
	var fs []finding
	threads := map[string]int{}
	for _, t := range it.Threads {
		if !t.Bot || t.Outdated {
			continue
		}
		threads[t.Author]++
		what := oneLine(badgeLine.ReplaceAllString(t.Body, ""), 120)
		if t.Path != "" {
			what = "Inline on " + filepath.Base(t.Path) + ": " + what
		}
		fs = append(fs, finding{bot: t.Author, id: eventID(t.URL), what: what, at: t.At,
			thread: true, url: t.URL, repliedLast: t.RepliedLast})
	}
	for _, b := range it.BotChanges {
		fs = append(fs, finding{bot: b, id: "changes-" + strings.ToLower(b), what: "@" + b + " requested changes"})
	}
	latest := map[string]work.Activity{}
	for _, r := range it.BotReviews {
		latest[r.Author] = r // oldest first, so the last one wins
	}
	for bot, r := range latest {
		m := actionableCount.FindStringSubmatch(r.Body)
		if m == nil || m[1] == "0" || threads[bot] > 0 || (it.LastCommitAt != nil && it.LastCommitAt.After(r.At)) {
			continue
		}
		fs = append(fs, finding{bot: bot, id: eventID(r.URL),
			what: "@" + bot + ": " + m[1] + " actionable comments posted", at: r.At})
	}
	if len(fs) == 0 {
		return Entry{}, false
	}
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].at.After(fs[j].at) })
	newest := fs[0]
	bots := map[string]bool{}
	for _, f := range fs {
		bots[f.bot] = true
	}
	summary := plural(len(fs), "open finding") + " from " + at(sortedKeys(bots)) + ". Newest: " + newest.what
	when := newest.at
	if when.IsZero() {
		when = it.UpdatedAt
	}
	e := Entry{ID: "hg-" + slug(it.Repo) + "-" + strconv.Itoa(it.Number) + "-bot-" + newest.id, Kind: KindBot, Repo: it.Repo,
		Number: it.Number, URL: it.URL, Actor: newest.bot, OccurredAt: when.UTC(), Summary: summary, Move: it.Move}
	// Replied/ThreadURL ride together, or neither. fs is sorted newest first above, so the first
	// thread finding we see is the newest and the first unanswered one is the newest-unanswered.
	var newestThread, newestUnanswered finding
	var hasThread, anyUnanswered, hasNonThread bool
	for _, f := range fs {
		if !f.thread {
			hasNonThread = true
			continue
		}
		if !hasThread {
			newestThread = f
			hasThread = true
		}
		if !f.repliedLast && !anyUnanswered {
			newestUnanswered = f
			anyUnanswered = true
		}
	}
	if hasThread {
		replied := !anyUnanswered && !hasNonThread
		e.Replied = &replied
		if anyUnanswered {
			e.ThreadURL = newestUnanswered.url
		} else {
			e.ThreadURL = newestThread.url
		}
	}
	return e, true
}

func humanThreads(ts []work.Thread) int {
	n := 0
	for _, t := range ts {
		if !t.Bot {
			n++
		}
	}
	return n
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// closedSummary says who closed a pull request of yours without merging it and what they said.
// A close with no comment says so in words: a silent close is a stronger signal, not a weaker one.
func closedSummary(it work.Item) string {
	s := "Closed without merging"
	if it.ClosedBy != "" {
		s += " by @" + it.ClosedBy
	}
	said := it.Last != nil && it.Last.Body != "" && (it.ClosedBy == "" || strings.EqualFold(it.Last.Author, it.ClosedBy))
	switch {
	case said && it.ClosedBy != "":
		s += ": \u201c" + oneLine(it.Last.Body, 120) + "\u201d"
	case said:
		s += ": @" + it.Last.Author + ": " + oneLine(it.Last.Body, 120)
	case it.ClosedBy != "":
		s += ", with no comment"
	}
	var odd []string
	for _, l := range it.Labels {
		if !benign(l) {
			odd = append(odd, "\u201c"+l+"\u201d")
		}
	}
	if len(odd) > 0 {
		s += "; labelled " + strings.Join(odd, ", ")
	}
	return s
}

// benignNames are labels known to say nothing about how a pull request is received. Anything else,
// above all a label never seen before, is reported: a keyword list would have missed
// "suspicious automation".
var nonWord = regexp.MustCompile(`[^a-z0-9]+`)

var benignNames = map[string]bool{"community": true, "documentation": true, "docs": true, "enhancement": true,
	"bug": true, "feature": true, "dependencies": true, "tests": true}

// benign reports whether a label is known to be harmless: a named one, or a size or area tag.
func benign(label string) bool {
	l := strings.ToLower(strings.TrimSpace(label))
	for _, p := range []string{"size/", "size:", "area/", "area:"} {
		if strings.HasPrefix(l, p) {
			return true
		}
	}
	return benignNames[l]
}

// labelEntries reports each label on a pull request of yours that isn't known to be benign, one
// entry per label, for as long as the label stays. A label you added yourself is not reported: it
// is your own action, not news. A label whose author is unknown still
// is, unless the repository is yours.
func labelEntries(it work.Item, login string, seen FirstSeen) []Entry {
	var out []Entry
	base := "hg-" + slug(it.Repo) + "-" + strconv.Itoa(it.Number) + "-label-"
	for _, l := range it.Labels {
		if benign(l) {
			continue
		}
		id := base + strings.Trim(nonWord.ReplaceAllString(strings.ToLower(l), "-"), "-")
		ev, known := it.LabeledBy[l]
		if login != "" && (strings.EqualFold(ev.Actor, login) || ev.Actor == "" && ownRepo(it.Repo, login)) {
			continue // your own label; in your own repository, one with no name on it is taken for yours
		}
		when := ev.At
		if !known || when.IsZero() {
			when = seen(id)
		}
		summary := "Labelled \u201c" + l + "\u201d"
		if ev.Actor != "" {
			summary += " by @" + ev.Actor
		} else {
			summary += " (who added it is not known)"
		}
		if it.State == "CLOSED" {
			summary += " (now closed without merging)"
		}
		out = append(out, Entry{ID: id, Kind: KindLabel, Repo: it.Repo, Number: it.Number, URL: it.URL, Actor: ev.Actor,
			OccurredAt: when.UTC(), Summary: summary, Priority: "high", Move: moveOf(it)})
	}
	return out
}

// NewIssueWindow is how long a new issue stays news.
const NewIssueWindow = 24 * time.Hour

// notTasks are labels that mark an issue as something other than work to pick up.
var notTasks = map[string]bool{"duplicate": true, "invalid": true, "question": true, "wontfix": true, "won't fix": true,
	"spam": true, "discussion": true}

// NewIssues reports new issues that are plausibly yours to take, as ONE entry per repository: in a
// repository where you are planning work (planning holds "owner/name" in lower case), opened in the
// last day, nobody assigned, nobody claiming it in a comment, and not labelled as a non-task. Busy
// projects open dozens a day (golang/go opened 59 in two days), so one entry per issue would bury
// everything else; the activity feed lists each one. The entry names the newest few and how many
// there are. Its id carries the newest issue, so a new arrival replaces the entry rather than adding
// one, and it goes when none are left.
func NewIssues(issues []store.RecentIssue, planning map[string]bool, now time.Time) []Entry {
	byRepo := map[string][]store.RecentIssue{}
	var order []string
	for _, i := range issues {
		if !planning[strings.ToLower(i.Repo)] || len(i.Assignees) > 0 || i.ClaimSignal != "" || now.Sub(i.CreatedAt) > NewIssueWindow {
			continue
		}
		skip := false
		for _, l := range i.Labels {
			if notTasks[strings.ToLower(l)] {
				skip = true
			}
		}
		if skip {
			continue
		}
		if _, ok := byRepo[i.Repo]; !ok {
			order = append(order, i.Repo)
		}
		byRepo[i.Repo] = append(byRepo[i.Repo], i)
	}
	var out []Entry
	for _, repo := range order {
		list := byRepo[repo]
		sort.SliceStable(list, func(a, b int) bool { return list[a].CreatedAt.After(list[b].CreatedAt) })
		newest := list[0]
		var names []string
		for _, i := range list[:min(3, len(list))] {
			names = append(names, "#"+strconv.Itoa(i.Number)+" "+oneLine(i.Title, 70))
		}
		summary := plural(len(list), "new unassigned issue") + " in the last day: " + strings.Join(names, "; ")
		if len(list) > 3 {
			summary += "; and " + strconv.Itoa(len(list)-3) + " more"
		}
		out = append(out, Entry{ID: "hg-" + slug(repo) + "-new-issues-" + strconv.Itoa(newest.Number), Kind: KindNewIssue,
			Repo: repo, Number: newest.Number, URL: "https://github.com/" + repo + "/issues?q=is%3Aissue+is%3Aopen+no%3Aassignee+sort%3Acreated-desc",
			OccurredAt: newest.CreatedAt.UTC(), Summary: summary})
	}
	return out
}

func CrossRefEntries(refs []store.CrossReference) []Entry {
	var out []Entry
	for _, cr := range refs {
		summary := "Referenced by " + cr.RefRepo + "#" + strconv.Itoa(cr.RefNumber)
		if cr.RefAuthor != "" {
			summary += " from @" + cr.RefAuthor
		}
		if cr.RefTitle != "" {
			summary += ": " + oneLine(cr.RefTitle, 120)
		}
		if cr.RefState != "" && cr.RefState != "OPEN" {
			summary += " (" + strings.ToLower(cr.RefState) + ")"
		}
		id := "hg-" + slug(cr.OurRepo) + "-" + strconv.Itoa(cr.OurNumber) + "-xref-" + slug(cr.RefRepo) + "-" + strconv.Itoa(cr.RefNumber)
		url := cr.RefURL
		if url == "" {
			url = "https://github.com/" + cr.OurRepo + "/pull/" + strconv.Itoa(cr.OurNumber)
		}
		out = append(out, Entry{
			ID:         id,
			Kind:       KindCrossRef,
			Repo:       cr.OurRepo,
			Number:     cr.OurNumber,
			URL:        url,
			Actor:      cr.RefAuthor,
			OccurredAt: cr.RefAt.UTC(),
			Summary:    summary,
		})
	}
	return out
}

// CommentReplies converts replies to our issue comments into inbox entries.
func CommentReplies(replies []store.CommentReply) []Entry {
	var out []Entry
	for _, r := range replies {
		summary := oneLine(r.Body, 160)
		if summary == "" {
			summary = "Replied to your comment"
		}
		priority := ""
		if maintainerAssoc[r.AuthorAssociation] {
			priority = "high"
		}
		out = append(out, Entry{
			ID:         "hg-" + slug(r.Repo) + "-" + strconv.Itoa(r.IssueNumber) + "-reply-" + strconv.FormatInt(r.CommentID, 10),
			Kind:       KindCommentReply,
			Repo:       r.Repo,
			Number:     r.IssueNumber,
			URL:        r.URL,
			Actor:      r.Author,
			OccurredAt: r.At.UTC(),
			Summary:    summary,
			Priority:   priority,
		})
	}
	return out
}

var maintainerAssoc = map[string]bool{"OWNER": true, "MEMBER": true, "COLLABORATOR": true}
// Sorted returns entries oldest first, the order the file keeps.
func Sorted(entries []Entry) []Entry {
	sortEntries(entries)
	return entries
}

// Enrich sets staleness fields on every entry: FirstSeenAt is the first time HelloGitty noticed
// the entry (stable across rewrites), and AgeHours is how old it is now.
func Enrich(entries []Entry, seen FirstSeen, now time.Time) {
	for i := range entries {
		fs := seen(entries[i].ID)
		entries[i].FirstSeenAt = &fs
		entries[i].AgeHours = math.Round(now.Sub(fs).Hours()*10) / 10
	}
}

// issueEntry reports the reply that made an issue your move. It goes when you answer, because the
// issue stops being your move.
func issueEntry(it work.Item, login string, seen FirstSeen) (Entry, bool) {
	if it.PR || it.Move != work.MoveYou || it.Last == nil || strings.EqualFold(it.Last.Author, login) {
		return Entry{}, false
	}
	summary := it.Status
	if body := oneLine(it.Last.Body, 140); body != "" {
		summary += ": " + body
	}
	url := it.Last.URL
	if url == "" {
		url = it.URL
	}
	if it.Last.Edited() {
		summary = "Edited: " + summary
	}
	id := "hg-" + slug(it.Repo) + "-" + strconv.Itoa(it.Number) + "-" + activityID(*it.Last)
	at := it.Last.At
	if at.IsZero() {
		at = seen(id)
	}
	e := Entry{ID: id, Kind: KindIssue, Repo: it.Repo, Number: it.Number, URL: url, Actor: it.Last.Author,
		OccurredAt: at.UTC(), Summary: summary, Move: it.Move}
	e.Body = it.Last.Body
	e.AuthorAssociation = it.Last.AuthorAssociation
	return e, true
}

func watchEntry(r store.RepoReport, w store.WatchReport, seen FirstSeen) (Entry, bool) {
	repo := r.Owner + "/" + r.Name
	label := store.WatchLabel(w.Status)
	var summary string
	switch label {
	case "CLAIMED":
		summary = "Claimed"
		if w.ClaimDetail != "" && !strings.HasPrefix(w.ClaimDetail, "https://") {
			summary += " by " + w.ClaimDetail
		}
	case "CLOSED_FIXED":
		summary = "Closed as fixed"
	case "CLOSED_WONT":
		summary = "Closed without a fix"
	default:
		return Entry{}, false
	}
	id := "hg-" + slug(repo) + "-" + strconv.Itoa(w.Number) + "-watch-" + strings.ToLower(label)
	url := "https://github.com/" + repo + "/issues/" + strconv.Itoa(w.Number)
	actor := ""
	if strings.HasPrefix(w.ClaimDetail, "https://") {
		url = w.ClaimDetail
	} else if label == "CLAIMED" {
		actor = w.ClaimDetail
	}
	// The watch list records when HelloGitty noticed the change, which is the best time it has.
	var when time.Time
	if w.StatusChangedAt != nil {
		when = *w.StatusChangedAt
	} else {
		when = seen(id)
	}
	if w.Title != "" {
		summary += ": " + oneLine(w.Title, 100)
	}
	return Entry{ID: id, Kind: KindWatched, Repo: repo, Number: w.Number, URL: url, Actor: actor, OccurredAt: when.UTC(), Summary: summary}, true
}

// activityID is the id of what someone wrote. An edit that came after your last word is an event of
// its own, so it has its own id: a reader that has seen the first text is told again.
func activityID(a work.Activity) string {
	if a.Edited() {
		return eventID(a.URL) + "-edited-" + strconv.FormatInt(a.At.Unix(), 10)
	}
	return eventID(a.URL)
}

// eventID derives the id from GitHub's own comment, review or inline-comment id in the URL, so the
// same event always gets the same id. A URL without one falls back to a hash of the URL.
func eventID(url string) string {
	if m := fragment.FindStringSubmatch(url); m != nil {
		switch m[1] {
		case "issuecomment":
			return "comment-" + m[2]
		case "pullrequestreview":
			return "review-" + m[2]
		default:
			return "inline-" + m[2]
		}
	}
	h := fnv.New64a()
	h.Write([]byte(url))
	return "event-" + strconv.FormatUint(h.Sum64(), 36)
}

func slug(repo string) string {
	return strings.ToLower(strings.NewReplacer("/", "-", ".", "-", "_", "-").Replace(repo))
}

// ciDigest fingerprints the checks a red entry is about, so that its id moves when they do. The id
// used to be the head sha and nothing else, which made two different facts share one name: a head
// whose only red was a cancelled job, and the same head once five real failures had arrived. A
// reader that had dismissed the first had no way to tell the second was not it.
//
// The names are sorted first. GitHub does not promise an order for the rollup contexts, and a
// digest taken over the order it happened to send would move the id on a refresh where nothing had
// changed, which would cost more than the bug. Failures and stops are digested apart because they
// are different facts: "build failed" and "build was cancelled" must not share a name either.
func ciDigest(failing, stopped []string) string {
	f := append([]string(nil), failing...)
	st := append([]string(nil), stopped...)
	sort.Strings(f)
	sort.Strings(st)
	h := fnv.New64a()
	h.Write([]byte(strings.Join(f, "\x00")))
	h.Write([]byte{1})
	h.Write([]byte(strings.Join(st, "\x00")))
	return strconv.FormatUint(h.Sum64(), 36)
}

func short(oid string) string {
	if len(oid) > 7 {
		return oid[:7]
	}
	if oid == "" {
		return "head"
	}
	return oid
}

func branch(b string) string {
	if b == "" {
		return "its base branch"
	}
	return b
}

func at(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "@" + n
	}
	return strings.Join(out, ", ")
}

func plural(n int, s string) string {
	if n == 1 {
		return "1 " + s
	}
	return strconv.Itoa(n) + " " + s + "s"
}

// failed names the checks that block a merge, separating the ones that failed from the ones that
// were only stopped before reaching a verdict.
func failed(checks []work.Check) (failing, stopped []string) {
	for _, c := range checks {
		if c.State != work.CheckFailed {
			continue
		}
		if c.Stopped {
			stopped = append(stopped, c.Name)
		} else {
			failing = append(failing, c.Name)
		}
	}
	return failing, stopped
}

// ciSummary is the line the inbox file carries for a red pull request. An entry whose blocking
// checks were all stopped does not say "failing": a cancelled run is not a verdict, and reporting
// it as one sends the reader to a log that holds no failure.
func ciSummary(failing, stopped []string) string {
	switch {
	case len(failing) == 0 && len(stopped) == 0:
		return "CI failing"
	case len(failing) == 0:
		return "CI stopped before finishing: " + strings.Join(stopped, ", ")
	case len(stopped) == 0:
		return "CI failing: " + strings.Join(failing, ", ")
	}
	return "CI failing: " + strings.Join(failing, ", ") + "; stopped: " + strings.Join(stopped, ", ")
}

func latestTime(checks []work.Check) time.Time {
	var t time.Time
	for _, c := range checks {
		if c.State == work.CheckFailed && c.At != nil && c.At.After(t) {
			t = *c.At
		}
	}
	return t
}

var (
	htmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	htmlTag     = regexp.MustCompile(`(?s)<[^>]*>`)
	quotedLine  = regexp.MustCompile(`(?m)^>.*$`)
	codeFence   = regexp.MustCompile("(?s)```.*?```")
	spaces      = regexp.MustCompile(`\s+`)
)

// oneLine turns a comment into one readable line: no HTML, quoted replies or code blocks.
func oneLine(body string, max int) string {
	s := htmlComment.ReplaceAllString(body, " ")
	s = codeFence.ReplaceAllString(s, " [code] ")
	s = quotedLine.ReplaceAllString(s, " ")
	s = htmlTag.ReplaceAllString(s, " ")
	s = strings.TrimSpace(spaces.ReplaceAllString(strings.NewReplacer("**", "", "`", "").Replace(s), " "))
	if r := []rune(s); len(r) > max {
		s = strings.TrimRight(string(r[:max]), " ,.;:") + "…"
	}
	return s
}

// Write replaces path with f atomically: it writes a temporary file in the same directory and
// renames it over the old one, so a reader sees either the previous file or the new one, never half.
func Write(path string, f File) error {
	f.SchemaVersion = SchemaVersion
	if f.Entries == nil {
		f.Entries = []Entry{}
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("inbox: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("inbox: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("inbox: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("inbox: %w", err)
	}
	if err := os.Chmod(name, 0o644); err != nil {
		return fmt.Errorf("inbox: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("inbox: %w", err)
	}
	return nil
}
