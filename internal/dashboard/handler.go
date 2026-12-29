package dashboard

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/help"
	"github.com/FawwazLawal/hellogitty/internal/pipeline"
	"github.com/FawwazLawal/hellogitty/internal/security"
	"github.com/FawwazLawal/hellogitty/internal/store"
	"github.com/FawwazLawal/hellogitty/internal/work"
)

const (
	deniedShown = 5
	staleAfter  = 2 * time.Hour
	// Commit age bars saturate here; anything older is simply "old".
	ageScaleDays = 120
)

// Telemetry is the poller's view of its own most recent cycle.
type Telemetry struct {
	LastPoll time.Time
	Errors   map[string]string
	// Retried names the repositories whose check failed once this cycle and passed on the
	// retry. They are not errors: the cycle finished for them.
	Retried       map[string]string
	CycleDuration time.Duration
	CycleRequests int64
	RateRemaining int
	RateLimit     int
	RateReset     time.Time
	OurPRs        []PR
	PRsKnown      bool
	PRError       string
	OpenPRs       map[string][]OpenPR // newest open pull requests per repository, by lowercase owner/name
}

// OpenPR is an open pull request in a tracked repository.
type OpenPR struct {
	Number    int
	Title     string
	URL       string
	Author    string
	Bot       bool
	Draft     bool
	CreatedAt time.Time
}

type PR struct {
	Owner, Name string
	Number      int
	Title       string
	URL         string
	State       string
	Merged      bool
	CreatedAt   *time.Time
}

// Source supplies everything the page shows. Reports are already filtered to tracked repos.
// Pipeline returns nil, nil when no pipeline command is configured. Work returns the last good
// work board (nil before the first fetch) and the error from the latest fetch, if it failed.
// WriteStatus returns one record per CONFIGURED output file — a file with no path configured is
// left out, because absence is the honest answer for something the service was never asked to
// maintain.
type Source interface {
	Reports() ([]store.RepoReport, error)
	Telemetry() Telemetry
	Pipeline() (*pipeline.State, error)
	Work() (*work.Board, string, bool)
	WorkState() work.RefreshState
	Security() security.Feed
	WriteStatus() []WriteStatus
}

// WriteStatus is one output file's most recent write attempt. Outcome is one of the plain-words
// phrases the /health endpoint returns ("written", "skipped: partial work board", "error: <msg>",
// "never written"); current is derived from it (true iff outcome == "written"), not stored.
type WriteStatus struct {
	Name        string
	LastAttempt time.Time
	LastSuccess time.Time
	Outcome     string
	Detail      string
}

type Handler struct {
	Template     string
	SnapshotPath string
	Source       Source
	PollInterval time.Duration
	// WorkRefresh is the cadence of the work-board loop. /health reads it to judge work_refresh
	// staleness against its own interval, not a shared threshold.
	WorkRefresh time.Duration
	// StartedAt is the process start time. /health reads it so a zero LastPoll can be judged
	// against how long the process has been up — a first cycle still in flight is not stale.
	StartedAt time.Time
	Version   string
	// Baby marks a codename that has not graduated yet; the page sets it apart from the label.
	Baby    bool
	Favicon []byte
	// Mascot holds the banner clips and rest still; nil leaves the banner without a mascot.
	Mascot fs.FS
	// App is the built React application, served under /app/. nil leaves the
	// route off entirely, which is what a binary built without a frontend
	// build should do — serve the existing dashboard and nothing else.
	//
	// It also holds the scenic art under `app/art/`, because Vite already
	// copies `frontend/public/art/` into its output. One embed, one source:
	// the old `Art fs.FS` field and its parallel `//go:embed art` have been
	// removed to close the hand-maintained mirror the migration plan called
	// out. If App is nil, the /art/ route 404s rather than serving stale
	// scenery from a second embed that drifted from the real source.
	App fs.FS

	// ReactIsDefault makes "/" open onto the React application instead of the
	// templated dashboard, which stays reachable at /legacy.
	//
	// The migration switch, set from the config's "ui" field. Both dashboards
	// are always built into the binary and always reachable; this only decides
	// which one the front door opens onto, so rolling back is editing one word
	// and restarting rather than deploying a different build.
	//
	// Every route the React app has not replaced — /issues, /repos, /pipeline,
	// /conversations, /feed, the alert pages — keeps serving from the templates
	// either way. That is what makes the conversion incremental rather than a
	// cut-over: you run the new front door and discover what is missing behind
	// it by using it.
	ReactIsDefault bool
	Now            func() time.Time

	// Help page: its template (parsed with Template, whose base styles it shares), the guide in
	// Markdown, the guide's screenshot, and facts about this install set at startup (files in use).
	HelpTemplate          string
	FeedTemplate          string // the feed on its own page, parsed with Template like Help
	ListTemplate          string // what a Pipeline number counts, on a page of its own
	IssuesTemplate        string // all open issues across tracked repos, on a page of its own
	ReposTemplate         string // tracked repos on a page of its own
	PipelineTemplate      string // pipeline on a page of its own
	ConversationsTemplate string // conversations on a page of its own
	YourReposTemplate     string // your repos on a page of its own

	WorkTemplate                   string // your work on a page of its own
	AlertYourMoveTemplate          string
	AlertWatchedClaimedTemplate    string
	AlertWatchedClosedTemplate     string
	AlertCheckFailedTemplate       string
	AlertRepoHealthTemplate        string
	AlertUnresolvedThreadsTemplate string
	AlertDataStaleTemplate         string
	AlertRepoFlaggedTemplate       string
	AlertStageFailedTemplate       string
	AlertAPILowTemplate            string
	SettingsTemplate               string
	Guide                          string
	Screenshot                     []byte
	About                          []AboutItem
	ConfigListen                   string
	ConfigDatabase                 string
	ConfigSnapshot                 string
	ConfigReposFile                string
	ConfigInbox                    string
	ConfigMaintain                 []string
	// LayoutDefault is the JSON-encoded layout config from hellogitty.json, or empty.
	LayoutDefault string
}

// headerInfo carries the fields the shared site-header template expects.
type headerInfo struct {
	Version      string
	Baby         bool
	LastPollUnix int64
	LastPollUTC  string
	APIKnown     bool
	APIUsed      int
	APILimit     int
	APIPct       int
	RepoCount    int
	HasPipeline  bool
	TargetCount  int
	Mascot       *mascot
	IsDashboard  bool
}

func (h *Handler) buildHeaderInfo() headerInfo {
	tel := h.Source.Telemetry()
	reports, _ := h.Source.Reports()
	pst, _ := h.Source.Pipeline()
	hi := headerInfo{
		Version:   h.Version,
		Baby:      h.Baby,
		RepoCount: len(reports),
		Mascot:    h.mascot(),
	}
	if pst != nil {
		hi.HasPipeline = true
		for _, r := range reports {
			if pr, ok := pst.Repo(r.Owner, r.Name); ok && pr.Stage != "" {
				hi.TargetCount++
			}
		}
	}
	lastPoll := tel.LastPoll
	if lastPoll.IsZero() {
		for _, r := range reports {
			if r.LastPoll != nil && r.LastPoll.After(lastPoll) {
				lastPoll = *r.LastPoll
			}
		}
	}
	if !lastPoll.IsZero() {
		hi.LastPollUnix = lastPoll.Unix()
		hi.LastPollUTC = lastPoll.UTC().Format("15:04:05Z")
	}
	if tel.RateLimit > 0 {
		hi.APIKnown = true
		hi.APIUsed = tel.RateLimit - tel.RateRemaining
		hi.APILimit = tel.RateLimit
		hi.APIPct = hi.APIUsed * 100 / tel.RateLimit
	}
	return hi
}

type page struct {
	// RepoTools says repositories can be added and removed here; RemovedRepos are config-file
	// repositories you removed, which can come back with one click.
	RepoTools    bool
	RemovedRepos []string
	CanWatch     bool // the eye can watch and unwatch issues
	IsDashboard  bool // true only on the main dashboard page
	Version      string
	Baby         bool
	Mascot       *mascot
	HasPipeline  bool
	PipelineErr  string
	PipelineErrF FriendlyErr
	Labels       pipeline.Labels
	NowUTC       string
	NowUnix      int64
	LastPollUnix int64
	LastPollUTC  string
	NextPollUTC  string
	PollInterval int
	// WorkInterval is the SEPARATE work-board loop cadence (Handler.WorkRefresh
	// in minutes). The Checks panel calls it "Your work refresh". Zero if the
	// field was not set on the Handler (test fakes mostly).
	WorkInterval int
	CycleText    string
	CycleCalls   string
	// CycleDurationMs and CycleRequests are the raw forms of CycleText and
	// CycleCalls — the same numbers before `duration()` and strconv ran over
	// them. The templated page keeps using the formatted strings; the JSON API
	// serves these so clients format consistently with the rest of the page.
	// Both are zero before the first repo-poll cycle has completed.
	CycleDurationMs int64
	CycleRequests   int64
	APIKnown     bool
	APIUsed      int
	APILimit     int
	APIPct       int
	APIResetUTC  string
	RepoCount    int
	TargetCount  int
	// Stat rail (issue 232): the four figures above the panel grid. These are a promotion
	// of counts the page already computes, not new telemetry. RailKnown mirrors Work.Known
	// so the rail stays honest before the first work fetch arrives.
	RailKnown    bool
	RailNeedsYou int
	RailOpenPRs  int
	// APIRemaining is APILimit - APIUsed — the headroom the rail shows, kept separate so
	// the footer can continue to render used-of-limit without another subtraction in the
	// template. Only meaningful when APIKnown is true.
	APIRemaining int
	Stages       []stageHead
	Rows         []row
	Watch        []watchRow
	Pipeline     pipelineView
	Work         workView
	Glossary     map[string]Term
	GlossaryJSON template.JS
	Feed         feedView
	Token        string // sent back with acknowledgements; see Handler.token
	// Security panel: CVEs and tips.
	SecurityFeed security.Feed
	SecurityErrF FriendlyErr

	// Settings page: server config (read-only on the page).
	ConfigListen    string
	ConfigDatabase  string
	ConfigSnapshot  string
	ConfigReposFile string
	ConfigInbox     string
	ConfigMaintain  []string

	// LayoutDefault is the JSON layout config from hellogitty.json, injected into the page JS.
	LayoutDefault template.JS

	// Issues panel: the most recent open issues across tracked repos.
	Issues     []globalIssue
	IssueTotal int

	// Issues full-page (/issues).
	IssuePages    int
	IssuePg       int
	IssuePrevPage int
	IssueNextPage int
	IssueHasPrev  bool
	IssueHasNext  bool
	IssueWindow   int
	IssueQuery    string

	// List page (/list).
	ListTitle string
	ListSub   string
	ListPRs   []prRow
	ListRepos []row
	ListEmpty string
	ListLinks []listLink
	// "New" counts beside each section's heading.
	WorkNew, ConvNew, ReposNew, TrackedNew, TrackedNewRepos int

	// Work items dismissed from the dashboard but shown on the /work page.
	DismissedWork []workRow

	// Alert detail pages.
	ClaimedWatch    []watchRow
	ClaimedCount    int
	ClosedWatch     []watchRow
	ClosedCount     int
	FailedRepos     []failedRepo
	HealthRepos     []row
	UnresolvedPRs   []unresolvedPR
	FlaggedPipeline []row
	FailedPipeline  []row
	AlertTitle      string
	AlertDesc       string
}

// unresolvedPR gathers one open pull request and the review threads on it that nobody has
// marked resolved — the detail an operator needs to answer each one.
type unresolvedPR struct {
	Repo    string
	Number  int
	Title   string
	URL     string
	Threads []work.Thread
}

// HasTerm reports whether the hover help explains id, so the page only marks what it can explain.
func (p *page) HasTerm(id string) bool {
	_, ok := p.Glossary[id]
	return ok
}

// mascot lists the banner clips by kind; the page picks one on load.
type mascot struct {
	Routine, News []string
	Rest          string
}

type failedRepo struct {
	Name     string // owner/name, or what else failed
	URL      string // the repository's page; empty for what is not a repository
	Error    string // what went wrong, in plain words
	ErrorRaw string // GitHub's own words, when they say more
}

// newFailedRepo puts raw in plain words, and keeps it beside them when they differ.
func newFailedRepo(name, url, raw string) failedRepo {
	f := failedRepo{Name: name, URL: url, Error: checkError(raw)}
	if f.Error != raw {
		f.ErrorRaw = raw
	}
	return f
}

type stageHead struct{ Abbr, Name string }

type phaseCell struct{ Abbr, Name, State string }

type row struct {
	Key, Owner, Name, URL string
	Health                string
	Phases                []phaseCell
	InPipeline            bool
	Stage                 string
	StageAbbr             string
	Label                 string
	Level                 string
	NotesURL              string
	Open, GFI, Unassigned int
	AgeKnown              bool
	AgeDays               int
	AgePct                int
	AgeWarn               bool
	Watch                 []watchRow
	DeniedTotal           int
	Denied                []store.DeniedPR
	Error                 string
	ErrorRaw              string // GitHub's own words, for a bug report
	PRs                   []prRow
	Search                string // lowercase text the page's search box matches against
	Peek                  peek
	// The repository's tabs, and how much in the live feed about it is unacknowledged.
	NewCount  int
	NewIDs    string // the unacknowledged feed rows, space-separated, so the page can count down as they are acknowledged
	NewIssues int
	Issues    []repoIssue
	OpenPRs   []repoPR
	ClosedPRs []repoPR
	Activity  []feedRow
	Tab       string // the tab it opens on
}

type watchRow struct {
	Repo        string
	Number      int
	Title       string
	Status      string
	ClaimDetail string
	ChangedAt   *time.Time
	URL         string
	Outside     bool // in a repository you don't track, watched with the eye
	// Item is how the alert cells name it ("Name#123"); Seen says you marked its claim or closing
	// as seen, which also clears it from the alert.
	Item string
	Seen bool
}

// CellKey is the alert cell this row's state lights, or "" when it lights none.
func (w watchRow) CellKey() string {
	switch w.Status {
	case "CLAIMED":
		return "watch-claimed"
	case "CLOSED_FIXED", "CLOSED_WONT":
		return "watch-closed"
	}
	return ""
}

// K is the issue as "owner/name#123", the eye's key.
func (w watchRow) K() string { return rowKey(w.Repo, w.Number) }

type stageCount struct {
	Abbr, Name string
	Count      int
}

type prRow struct {
	Repo, Title, URL, State string
	Number                  int
	Opened                  string
	NotesURL                string

	// What the work board knows about an open pull request; empty when it is closed or the board
	// does not have it.
	ReviewDecision    string // APPROVED, CHANGES_REQUESTED, REVIEW_REQUIRED or ""
	Checks            string // SUCCESS, FAILURE, ERROR, PENDING, EXPECTED or ""
	Conflict, Draft   bool
	UnresolvedThreads int  // unresolved review threads you have not answered yet
	Requested         bool // a reviewer is still asked to review

	// LastActivity is the newest of any comment, review, review-thread reply, bot finding, or our
	// own commit on this pull request. Not GitHub's updated_at on its own — that includes label
	// edits and other noise. Nil when the board has nothing to go on.
	LastActivity *time.Time
}

// ChecksFailing reports a failed or errored check run.
func (r prRow) ChecksFailing() bool { return r.Checks == "FAILURE" || r.Checks == "ERROR" }

// Pending reports a pull request waiting on you: review threads to answer, changes to make or
// checks to fix. A requested review waits on the reviewer, so it does not count.
func (r prRow) Pending() bool {
	return r.UnresolvedThreads > 0 || r.ReviewDecision == "CHANGES_REQUESTED" || r.ChecksFailing()
}

// withActions fills in what the board knows about an open pull request.
func (r *prRow) withActions(it work.Item) {
	r.ReviewDecision, r.Checks, r.Conflict, r.Draft = it.ReviewDecision, it.Checks, it.Conflict, it.Draft
	r.Requested = len(it.Requested) > 0
	for _, t := range it.Threads {
		if !t.RepliedLast {
			r.UnresolvedThreads++
		}
	}
	// LastActivity: newest across comments/reviews (bot and human), review threads, and our own
	// commits. The board separates Last (non-bot activity) from BotReviews (bots) and Threads
	// (inline review conversations, both kinds); unify them here.
	bump := func(t time.Time) {
		if t.IsZero() {
			return
		}
		if r.LastActivity == nil || t.After(*r.LastActivity) {
			c := t.UTC()
			r.LastActivity = &c
		}
	}
	if it.Last != nil {
		bump(it.Last.At)
	}
	for _, a := range it.BotReviews {
		bump(a.At)
	}
	for _, t := range it.Threads {
		bump(t.At)
	}
	if it.LastCommitAt != nil {
		bump(*it.LastCommitAt)
	}
}

type pipelineView struct {
	Counts                       []stageCount
	Opened, Open, Merged, Closed int
	Rate                         string
	Known                        bool
	Err                          string
	ErrF                         FriendlyErr
	PRs                          []prRow
	All                          []prRow // every one, for the list page; PRs is the panel's first ten

	// Open pull requests in each state that asks for action.
	ReviewRequested, ChangesRequested, ChecksFailing, Approved, Conflicts, Drafts, Pending int

	Repos []string // the repositories in All, sorted, for the page's filter
}

// countActions adds an open pull request to the action counts.
func (pl *pipelineView) countActions(r prRow) {
	if r.Requested {
		pl.ReviewRequested++
	}
	switch r.ReviewDecision {
	case "CHANGES_REQUESTED":
		pl.ChangesRequested++
	case "APPROVED":
		pl.Approved++
	}
	if r.ChecksFailing() {
		pl.ChecksFailing++
	}
	if r.Conflict {
		pl.Conflicts++
	}
	if r.Draft {
		pl.Drafts++
	}
	if r.Pending() {
		pl.Pending++
	}
}

// boardPRs indexes your pull requests on the work board by "owner/name#123", lowercased.
func boardPRs(b *work.Board) map[string]work.Item {
	out := map[string]work.Item{}
	if b == nil {
		return out
	}
	for _, it := range b.Sent {
		if it.PR && it.Role == work.RoleAuthor {
			out[strings.ToLower(it.Repo)+"#"+strconv.Itoa(it.Number)] = it
		}
	}
	return out
}

// eye draws the watch toggle for an issue keyed "owner/name#123": an outlined eye, filled in when
// you watch it.
func eye(key string, on bool) template.HTML {
	k := template.HTMLEscapeString(key)
	state, label, title := "", "Watch "+k, "Watch: hear if someone claims it or it closes"
	if on {
		state, label, title = " on", "Stop watching "+k, "Watching: you'll hear if someone claims it or it closes. Click to stop."
	}
	return template.HTML(`<button type="button" class="eye` + state + `" data-watch="` + k + `" aria-pressed="` +
		strconv.FormatBool(on) + `" aria-label="` + label + `" title="` + title + `"><svg viewBox="0 0 16 16" aria-hidden="true">` +
		`<path d="M1.5 8s2.4-4.5 6.5-4.5S14.5 8 14.5 8 12.1 12.5 8 12.5 1.5 8 1.5 8z"/><circle cx="8" cy="8" r="2"/></svg></button>`)
}

var funcs = template.FuncMap{
	"eye":   eye,
	"lower": func(v any) string { return strings.ToLower(fmt.Sprint(v)) },
	"upper": strings.ToUpper,
	"isURL": func(s string) bool { return strings.HasPrefix(s, "https://") },
	"utc": func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.UTC().Format("2006-01-02 15:04Z")
	},
	"excerpt": func(s string, n int) string { return help.Excerpt(s, n) },
	"isoDate": func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format("2006-01-02 15:04Z")
	},
	"threadCount": func(prs []unresolvedPR) int {
		n := 0
		for _, p := range prs {
			n += len(p.Threads)
		}
		return n
	},
	"sub": func(a, b int) int { return a - b },
	"watchText": func(status string) string {
		switch status {
		case "CLAIMED":
			return "Claimed"
		case "CLOSED_FIXED":
			return "Fixed"
		case "CLOSED_WONT":
			return "Closed"
		}
		return "Open"
	},
	"verdict": func(v string) string {
		switch v {
		case "CHANGES_REQUESTED":
			return "Changes requested"
		case "APPROVED":
			return "Approved"
		case "COMMENTED":
			return "Reviewed"
		}
		return v
	},
	"assoc": func(a string) string {
		switch a {
		case "NONE", "FIRST_TIME_CONTRIBUTOR", "FIRST_TIMER":
			return "First-time contributor"
		case "CONTRIBUTOR":
			return "Past contributor"
		case "MANNEQUIN":
			return "Imported account"
		}
		return a
	},
	"days": func(t *time.Time) string {
		if t == nil {
			return "—"
		}
		d := int(time.Since(*t).Hours() / 24)
		return strconv.Itoa(d) + " D"
	},
}

// serveHealth answers GET /health with the result of every check, and an HTTP status code that
// tells pass from fail (200 ok, 503 degraded) without needing to parse the body. See issue #208.
//
// Each loop is judged against its OWN cadence (2.5x its interval), never a shared threshold: a
// single global timeout would call a dead 5-minute loop healthy for an hour. Intervals come from
// h.PollInterval and h.WorkRefresh, which the binary sets from the same constants that drive the
// loops themselves, so there is one source for each number. A file is current when its last write
// attempt actually put content on disk — skips, errors, and never-attempted all read as
// current:false, each with the plain-words reason in `outcome`. A file with no path configured is
// omitted from the array entirely, since a check that cannot fail is not a check. tel.Errors is
// surfaced per loop but does not gate `status`: a single repository failing to poll should not
// take the whole service down, and a number that is surfaced and never acted on is how a check
// quietly stops being a check — what we act on is the loop still turning.
//
// A partial work board is judged the same way. One search that timed out is normally whole again
// at the next refresh, so it is named in the answer (`missing`, `last_complete`) without failing
// the check. When no refresh has come back whole for 2.5x the interval, part of the board has
// been old for as long as a stopped loop would be, and that does fail it. See issue #359.
//
// A list the board means to show in full and reads only the start of is named too (`cut`). That
// never fails the check: it is a limit of the board, and no restart or wait makes it better.
func (h *Handler) serveHealth(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	tel := h.Source.Telemetry()
	board, _, partial := h.Source.Work()

	type loopOut struct {
		Name     string `json:"name"`
		Interval int    `json:"interval_minutes"`
		Last     string `json:"last_success,omitempty"`
		Age      int    `json:"age_minutes"`
		Stale    bool   `json:"stale"`
		Errors   int    `json:"errors"`
		// Retried counts repositories that failed once and passed on the retry: finished
		// checks, kept apart from Errors so that number can reach zero on a recovered cycle.
		Retried        *int  `json:"retried,omitempty"`
		Partial        *bool `json:"partial,omitempty"`
		// Missing names the searches the latest refresh could not read; LastComplete is when
		// one last read them all. Overdue says a partial board has been so for too long.
		Missing      []string `json:"missing,omitempty"`
		// Cut names the lists meant to be whole that GitHub had more of than the refresh reads.
		// It is a limit of the board, so it never makes the check fail.
		Cut          []work.Cut `json:"cut,omitempty"`
		LastComplete string   `json:"last_complete,omitempty"`
		Overdue      bool     `json:"partial_overdue,omitempty"`
		LastError    string   `json:"last_error,omitempty"`
		LastErrorAt  string   `json:"last_error_at,omitempty"`
		NeverPolled    bool  `json:"never_polled,omitempty"`
		NeverRefreshed bool  `json:"never_refreshed,omitempty"`
	}
	type fileOut struct {
		Name        string `json:"name"`
		LastAttempt string `json:"last_attempt,omitempty"`
		LastSuccess string `json:"last_success,omitempty"`
		Outcome     string `json:"outcome"`
		Detail      string `json:"detail"`
		Current     bool   `json:"current"`
	}

	// A zero-value Handler.PollInterval or WorkRefresh means the field was not set by the
	// caller — a test, or a binary that forgot to wire it. Falling back to the real defaults
	// (60m and 5m) is defensible: those are the production values, and the alternative is
	// "stale past zero" which would red every green run. A misconfigured binary would show
	// age_minutes rising past 2h30m / 12m30s on screen just the same.
	repoInterval := h.PollInterval
	if repoInterval <= 0 {
		repoInterval = 60 * time.Minute
	}
	workInterval := h.WorkRefresh
	if workInterval <= 0 {
		workInterval = 5 * time.Minute
	}

	// A zero LastPoll / FetchedAt means no cycle has finished yet, which is not the same claim
	// as "the loop has stopped". While uptime is under 2.5x the loop's interval, a never-completed
	// first cycle is still in flight and must not read as stale — anything acting on a 503 would
	// restart the process and start the first cycle over, and the check would become the outage.
	// Past 2.5x uptime with still no completed cycle, it IS stale: a first cycle that cannot
	// finish in two and a half intervals is a real fault and must not be hidden.
	// A first cycle still in flight is not stale, so a zero LastPoll is judged against how long
	// the process has been up rather than against a timestamp that does not exist yet.
	//
	// An unwired StartedAt needs no special case: time.Since(zero) is centuries, which is past
	// every grace period, so the loop reads stale. That is the direction to fail in — an unwired
	// field gives a loud false red that gets noticed, where granting the grace would report a
	// dead loop as healthy for ever, which is the failure this endpoint exists to catch. Do not
	// "fix" it by clamping the zero case to no uptime: that is what it did, and it meant any
	// caller who forgot the field disabled this check silently.
	uptime := now.Sub(h.StartedAt)
	withinGrace := func(interval time.Duration) bool { return uptime <= 5*interval/2 }

	retried := len(tel.Retried)
	repoLoop := loopOut{Name: "repo_poll", Interval: int(repoInterval / time.Minute), Errors: len(tel.Errors), Retried: &retried}
	if !tel.LastPoll.IsZero() {
		repoLoop.Last = tel.LastPoll.UTC().Format(time.RFC3339)
		repoLoop.Age = int(now.Sub(tel.LastPoll) / time.Minute)
		repoLoop.Stale = now.Sub(tel.LastPoll) > 5*repoInterval/2
	} else {
		repoLoop.NeverPolled = true
		repoLoop.Stale = !withinGrace(repoInterval)
	}

	state := h.Source.WorkState()
	workLoop := loopOut{Name: "work_refresh", Interval: int(workInterval / time.Minute), Errors: state.Failures}
	workLoop.Partial = &partial
	workLoop.Missing, workLoop.Cut = state.Missing, state.Cut
	if !state.LastComplete.IsZero() {
		workLoop.LastComplete = state.LastComplete.UTC().Format(time.RFC3339)
	}
	if state.LastError != "" {
		// The short reason, never the raw text: that one can carry addresses.
		workLoop.LastError = healthReason(state.LastError)
		workLoop.LastErrorAt = state.LastErrorAt.UTC().Format(time.RFC3339)
	}
	if partial {
		if state.LastComplete.IsZero() {
			workLoop.Overdue = !withinGrace(workInterval)
		} else {
			workLoop.Overdue = now.Sub(state.LastComplete) > 5*workInterval/2
		}
	}
	if board != nil && !board.FetchedAt.IsZero() {
		workLoop.Last = board.FetchedAt.UTC().Format(time.RFC3339)
		workLoop.Age = int(now.Sub(board.FetchedAt) / time.Minute)
		workLoop.Stale = now.Sub(board.FetchedAt) > 5*workInterval/2
	} else {
		workLoop.NeverRefreshed = true
		workLoop.Stale = !withinGrace(workInterval)
	}

	loops := []loopOut{repoLoop, workLoop}

	files := []fileOut{}
	for _, rec := range h.Source.WriteStatus() {
		f := fileOut{Name: rec.Name, Outcome: rec.Outcome, Detail: rec.Detail, Current: rec.Outcome == "written"}
		if !rec.LastAttempt.IsZero() {
			f.LastAttempt = rec.LastAttempt.UTC().Format(time.RFC3339)
		}
		if !rec.LastSuccess.IsZero() {
			f.LastSuccess = rec.LastSuccess.UTC().Format(time.RFC3339)
		}
		files = append(files, f)
	}

	ok := !repoLoop.Stale && !workLoop.Stale && !workLoop.Overdue
	for _, f := range files {
		if !f.Current {
			ok = false
		}
	}
	status := "ok"
	code := http.StatusOK
	if !ok {
		status = "degraded"
		code = http.StatusServiceUnavailable
	}

	body := struct {
		Status    string    `json:"status"`
		CheckedAt string    `json:"checked_at"`
		Loops     []loopOut `json:"loops"`
		Files     []fileOut `json:"files"`
	}{Status: status, CheckedAt: now.Format(time.RFC3339), Loops: loops, Files: files}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// healthReason is checkError for /health: an error it has no words for is left to the log.
func healthReason(raw string) string {
	if why := checkError(raw); why != raw {
		return why
	}
	return "the refresh failed; the log has the full error."
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

// wantsJSON reports whether the caller asked for JSON rather than a document.
//
// Deliberately the same test serveIssues already applies to decide which arm
// to take, so the route and the handler cannot disagree about what a request
// is: if this said yes where serveIssues said no, /issues would answer the
// React shell to a fetch expecting data.
func wantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'")

	switch {
	case r.URL.Path == "/work" && h.ReactIsDefault && h.App != nil:
		h.serveAppIndex(w, r)
	case r.URL.Path == "/legacy/work":
		h.serveWorkPage(w, r)
	case r.URL.Path == "/pipeline" && h.ReactIsDefault && h.App != nil:
		// Converted. /legacy/pipeline keeps the templated page, which still
		// carries the per-stage board the React port does not.
		h.serveAppIndex(w, r)
	case r.URL.Path == "/legacy/pipeline":
		h.servePipelinePage(w, r)
	case r.URL.Path == "/settings" && h.ReactIsDefault && h.App != nil:
		// Converted. The templated settings page is still compiled in and still
		// reachable at /legacy/settings — §7 Phase 4 removes legacy "only after
		// replacement passes regression tests and approval", and the React page
		// deliberately does not yet carry the clock controls.
		h.serveAppIndex(w, r)
	case r.URL.Path == "/legacy/settings":
		h.serveSettingsPage(w, r)
	case r.URL.Path == "/your-repos" && h.ReactIsDefault && h.App != nil:
		// Converted. The templated page remains reachable at /legacy/your-repos
		// until Phase 4 approval, so the comparison tab survives.
		h.serveAppIndex(w, r)
	case r.URL.Path == "/legacy/your-repos":
		h.serveYourReposPage(w, r)
	case r.URL.Path == "/conversations" && h.ReactIsDefault && h.App != nil:
		// Converted. The templated conversations page stays compiled in and
		// reachable at /legacy/conversations — same reasoning as the pages
		// above: deep links survive the flag being flipped, and the two pages
		// can be compared one tab each while the React version is bedded in.
		h.serveAppIndex(w, r)
	case r.URL.Path == "/legacy/conversations":
		h.serveConversationsPage(w, r)
	case r.URL.Path == "/list" && h.ReactIsDefault && h.App != nil:
		// Converted. The templated page remains reachable at /legacy/list.
		// /list takes ?prs=... or ?stage=... query parameters; the React
		// shell receives them in location.search and routes on them client-
		// side, so deep links survive.
		//
		// REFUSE INVALID QUERIES THE WAY THE TEMPLATED PAGE DOES. Without
		// this, the SPA fallback would answer 200 for bare /list, for the
		// pr=open typo, and for any other junk, and the chunked ListPage
		// would render its "Pick a count" placeholder forever behind a
		// Suspense "Loading…" during the first lazy fetch. The templated
		// serveList 404s all of those, and so does `listQueryIsValid` here —
		// one check both routes share, so they cannot drift.
		if !listQueryIsValid(r.URL.Query()) {
			http.NotFound(w, r)
			return
		}
		h.serveAppIndex(w, r)
	case r.URL.Path == "/legacy/list":
		h.serveList(w, r)
	case r.URL.Path == "/" && h.ReactIsDefault && h.App != nil:
		// The React shell, served at the front door. Its assets still live
		// under /app/ — the bundle is built with that base — so this needs no
		// separate build and the two front doors share one set of files.
		h.serveAppIndex(w, r)
	case r.URL.Path == "/legacy":
		// Always present, not only when React is the default. A stable URL for
		// the old dashboard means a bookmark survives the flag being flipped
		// either way, and comparing the two is one tab each.
		h.serveDashboard(w, r)
	case r.URL.Path == "/":
		h.serveDashboard(w, r)
	case r.URL.Path == "/health":
		h.serveHealth(w, r)
	case r.URL.Path == "/favicon.svg" && len(h.Favicon) > 0:
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Write(h.Favicon)
	case strings.HasPrefix(r.URL.Path, "/mascot/") && h.Mascot != nil:
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.StripPrefix("/mascot/", http.FileServer(http.FS(h.Mascot))).ServeHTTP(w, r)
	case strings.HasPrefix(r.URL.Path, "/art/") && h.App != nil:
		// Served from the React bundle's own `art/` folder, which Vite
		// copies on build from `frontend/public/art/` — the single source.
		//
		// CACHE-CONTROL IS EXPLICIT HERE AND STAYS A DAY. These filenames
		// are NOT fingerprinted ("header-vermilion.webp" is the whole name,
		// not "header-vermilion.ab12cd34.webp"), so the right policy is
		// public + max-age + revalidate, same as the old /art/ route. The
		// serveApp code path, which runs for /app/*, correctly stamps
		// `immutable` on hashed bundle assets; letting an unhashed art
		// file inherit that would freeze old scenery in viewers' caches
		// the moment a replacement landed. The two routes use the same
		// FS and emit different headers on purpose.
		w.Header().Set("Cache-Control", "public, max-age=86400")
		sub, err := fs.Sub(h.App, "art")
		if err != nil {
			// Fail safe — a missing or malformed art subtree returns 404
			// rather than panicking, same guarantee the old h.Art != nil
			// guard offered. A build without the public/art/ directory
			// (pre-`pnpm build` checkout, say) serves the rest of the app
			// unchanged.
			http.NotFound(w, r)
			return
		}
		http.StripPrefix("/art/", http.FileServer(http.FS(sub))).ServeHTTP(w, r)
	case r.URL.Path == "/app/api/dashboard.json":
		h.serveDashboardAPI(w, r)
	case r.URL.Path == "/app/api/session.json":
		h.serveSessionAPI(w, r)
	case r.URL.Path == "/app/api/settings.json":
		h.serveSettingsAPI(w, r)
	case r.URL.Path == "/app/api/pipeline.json":
		h.servePipelineAPI(w, r)
	case r.URL.Path == "/app/api/work.json":
		h.serveWorkAPI(w, r)
	case r.URL.Path == "/app/api/help.json":
		h.serveHelpAPI(w, r)
	case r.URL.Path == "/app/api/your-repos.json":
		h.serveYourReposAPI(w, r)
	case r.URL.Path == "/app/api/alerts.json":
		h.serveAlertsAPI(w, r)
	case r.URL.Path == "/app/api/security.json":
		h.serveSecurityAPI(w, r)
	case strings.HasPrefix(r.URL.Path, "/app") && h.App != nil:
		h.serveApp(w, r)
	case r.URL.Path == "/feed" && h.ReactIsDefault && h.App != nil:
		h.serveAppIndex(w, r)
	case r.URL.Path == "/legacy/feed":
		h.serveFeedPage(w, r)
	case r.URL.Path == "/feed":
		h.serveFeedPage(w, r)
	case r.URL.Path == "/feed.json":
		h.serveFeedJSON(w, r)
	case r.URL.Path == "/feed/ack":
		h.serveFeedAck(w, r)
	case r.URL.Path == "/notifications/clear":
		h.serveNoticeClear(w, r)
	case r.URL.Path == "/watch":
		h.serveWatch(w, r)
	case r.URL.Path == "/issues" && h.ReactIsDefault && h.App != nil && !wantsJSON(r):
		// Converted — but the SAME PATH still answers JSON, which is what the
		// React page fetches from. serveIssues has carried a JSON arm all along,
		// pagination and search included, so the migration needed no new
		// endpoint (§4: "minimal typed endpoints if the migration actually
		// requires them"). Splitting on Accept keeps one handler computing one
		// page of results; two would drift the first time either was touched.
		//
		// A document request gets the shell. Anything asking for JSON — the page
		// itself, curl, a script someone wrote against this — falls through
		// unchanged, so the conversion breaks nothing that was already reading it.
		h.serveAppIndex(w, r)
	case r.URL.Path == "/legacy/issues":
		// The templated issues page, kept reachable like every other converted
		// view's mirror. This was missed when /issues was converted, which
		// made it the one converted page with no way back to the original —
		// and §7 Phase 4 is explicit that legacy comes out only after the
		// replacement passes approval, which it cannot do if nobody can open
		// the thing being replaced to compare against.
		h.serveIssues(w, r)
	case r.URL.Path == "/issues":
		h.serveIssues(w, r)
	case r.URL.Path == "/repos" && h.ReactIsDefault && h.App != nil && !wantsJSON(r):
		// Converted. /legacy/repos keeps the templated page.
		//
		// GET only: /repos is also the path the write endpoints hang off
		// (/repos/add, /repos/remove), which are matched separately and are not
		// affected — this case is the exact path, not a prefix.
		h.serveAppIndex(w, r)
	case r.URL.Path == "/legacy/repos":
		h.serveReposPage(w, r)
	case r.URL.Path == "/repos":
		h.serveReposPage(w, r)
	case r.URL.Path == "/pipeline":
		h.servePipelinePage(w, r)
	case r.URL.Path == "/conversations":
		h.serveConversationsPage(w, r)
	case r.URL.Path == "/your-repos":
		h.serveYourReposPage(w, r)
	// Alerts: converted. When ReactIsDefault is on, every /alerts/* path the
	// React shell owns serves the shell; /legacy/alerts/* reach the same
	// templated pages they always did through one dispatcher. The last case
	// is the templated fallback when ReactIsDefault is off.
	case isAlertsReactPath(r.URL.Path) && h.ReactIsDefault && h.App != nil:
		h.serveAppIndex(w, r)
	case legacyAlertName(r.URL.Path) != "":
		h.dispatchLegacyAlert(w, r, legacyAlertName(r.URL.Path))
	case isAlertsReactPath(r.URL.Path):
		h.dispatchLegacyAlert(w, r, strings.TrimPrefix(r.URL.Path, "/alerts/"))
	case r.URL.Path == "/list":
		h.serveList(w, r)
	case r.URL.Path == "/repos/add":
		h.serveRepos(w, r, true)
	case r.URL.Path == "/repos/remove":
		h.serveRepos(w, r, false)
	case r.URL.Path == "/repos/ready":
		h.serveRepoReady(w, r)
	case r.URL.Path == "/cells/clear":
		h.serveCells(w, r, false)
	case r.URL.Path == "/cells/restore":
		h.serveCells(w, r, true)
	case r.URL.Path == "/work":
		h.serveWorkPage(w, r)
	case r.URL.Path == "/work/dismiss":
		h.serveWorkDismiss(w, r, false)
	case r.URL.Path == "/work/restore":
		h.serveWorkDismiss(w, r, true)
	case r.URL.Path == "/settings":
		h.serveSettingsPage(w, r)
	case r.URL.Path == "/help" && h.ReactIsDefault && h.App != nil:
		h.serveAppIndex(w, r)
	case r.URL.Path == "/legacy/help":
		h.serveHelp(w, r)
	case r.URL.Path == "/help":
		h.serveHelp(w, r)
	case r.URL.Path == "/help/screenshot.png" && len(h.Screenshot) > 0:
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Write(h.Screenshot)
	case r.URL.Path == "/attention.json":
		h.serveAttention(w, r)
	case r.URL.Path == "/snapshot.json":
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, h.SnapshotPath)
	case strings.HasPrefix(r.URL.Path, "/notes/"):
		h.serveNotes(w, r, strings.TrimPrefix(r.URL.Path, "/notes/"))
	default:
		http.NotFound(w, r)
	}
}

// serveNotes serves a repo's notes file. Only paths the pipeline command named are readable,
// so a request cannot reach any other file.
func (h *Handler) serveNotes(w http.ResponseWriter, r *http.Request, ownerName string) {
	owner, name, ok := strings.Cut(ownerName, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		http.NotFound(w, r)
		return
	}
	st, _ := h.Source.Pipeline()
	pr, found := st.Repo(owner, name)
	if !found || pr.Notes == "" {
		http.NotFound(w, r)
		return
	}
	b, err := os.ReadFile(pr.Notes)
	if err != nil {
		http.Error(w, "No notes file for "+owner+"/"+name+" yet.", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b)
}

func (h *Handler) serveDashboard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tmpl, err := template.New("index").Funcs(funcs).Parse(h.Template)
	if err != nil {
		log.Printf("dashboard: parse template: %v", err)
		http.Error(w, "dashboard template error", http.StatusInternalServerError)
		return
	}
	p, err := h.build()
	if err != nil {
		log.Printf("dashboard: %v", err)
		http.Error(w, "could not read dashboard data", http.StatusInternalServerError)
		return
	}
	p.IsDashboard = true
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, p); err != nil {
		log.Printf("dashboard: render: %v", err)
		http.Error(w, "dashboard render error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(buf.Bytes())
}

func (h *Handler) build() (*page, error) {
	reports, err := h.Source.Reports()
	if err != nil {
		return nil, err
	}
	tel := h.Source.Telemetry()
	pst, pErr := h.Source.Pipeline()
	now := h.now()

	p := &page{
		Version:      h.Version,
		Baby:         h.Baby,
		Mascot:       h.mascot(),
		HasPipeline:  pst != nil,
		NowUTC:       now.Format("2006-01-02 15:04:05Z"),
		NowUnix:      now.Unix(),
		PollInterval: int(h.PollInterval / time.Minute),
		WorkInterval: int(h.WorkRefresh / time.Minute),
		RepoCount:    len(reports),
		CycleText:    "—",
		CycleCalls:   "—",
	}
	if pErr != nil {
		p.PipelineErr = pErr.Error()
		p.PipelineErrF = pipelineError(p.PipelineErr)
	}
	if pst != nil {
		p.Labels = pst.Labels
		for _, s := range pst.Stages {
			p.Stages = append(p.Stages, stageHead{Abbr: s.Abbr, Name: s.Name})
		}
	}

	lastPoll := tel.LastPoll
	// After a restart the in-memory poll time is empty until the first cycle ends.
	if lastPoll.IsZero() {
		for _, r := range reports {
			if r.LastPoll != nil && r.LastPoll.After(lastPoll) {
				lastPoll = *r.LastPoll
			}
		}
	}
	if !lastPoll.IsZero() {
		p.LastPollUnix = lastPoll.Unix()
		p.LastPollUTC = lastPoll.UTC().Format("15:04:05Z")
		p.NextPollUTC = lastPoll.Add(h.PollInterval).UTC().Format("15:04Z")
	}
	if tel.CycleDuration > 0 {
		p.CycleText = duration(tel.CycleDuration)
		p.CycleCalls = strconv.FormatInt(tel.CycleRequests, 10)
		p.CycleDurationMs = tel.CycleDuration.Milliseconds()
		p.CycleRequests = tel.CycleRequests
	}
	if tel.RateLimit > 0 {
		p.APIKnown = true
		p.APILimit = tel.RateLimit
		p.APIUsed = tel.RateLimit - tel.RateRemaining
		p.APIPct = p.APIUsed * 100 / tel.RateLimit
		p.APIResetUTC = tel.RateReset.UTC().Format("15:04Z")
		p.APIRemaining = p.APILimit - p.APIUsed
	}

	p.Glossary = terms(pst)
	p.GlossaryJSON = glossaryJSON(p.Glossary)
	var overlaps []store.Overlap
	if src, ok := h.Source.(OverlapSource); ok {
		overlaps = src.OverlapReports()
	}

	p.Token = h.token()
	if rs, ok := h.Source.(RepoSource); ok {
		p.RepoTools, p.RemovedRepos = true, rs.Removed()
	}
	var news map[string]*repoNews
	if fs, ok := h.Source.(FeedSource); ok {
		rows := fs.Feed()
		p.Feed = buildFeed(rows, now)
		news = newsByRepo(rows)
	}

	board, workErr, workPartial := h.Source.Work()
	p.Work = buildWork(board, workErr, workPartial, now)
	addOverlapPeeks(&p.Work, overlapsByIssue(overlaps))
	if ns, ok := h.Source.(NotificationSource); ok {
		nv := ns.Notifications()
		applyAttention(&p.Work, nv, matchNotifications(board, nv.Items, now))
	}
	if cn, ok := h.Source.(NoticeSource); ok {
		cleared := cn.ClearedNotifications()
		p.Work.Other, p.Work.RepoOther = dropCleared(p.Work.Other, cleared), dropCleared(p.Work.RepoOther, cleared)
	}
	if ds, ok := h.Source.(WorkDismissSource); ok {
		dismissed := ds.DismissedWork()
		var d []workRow
		p.Work.You, d = filterDismissed(p.Work.You, dismissed)
		p.DismissedWork = append(p.DismissedWork, d...)
		p.Work.Them, d = filterDismissed(p.Work.Them, dismissed)
		p.DismissedWork = append(p.DismissedWork, d...)
		p.Work.Done, d = filterDismissed(p.Work.Done, dismissed)
		p.DismissedWork = append(p.DismissedWork, d...)
		p.Work.ConvYou, d = filterDismissed(p.Work.ConvYou, dismissed)
		p.DismissedWork = append(p.DismissedWork, d...)
		p.Work.ConvThem, d = filterDismissed(p.Work.ConvThem, dismissed)
		p.DismissedWork = append(p.DismissedWork, d...)
		p.Work.InYou, d = filterDismissed(p.Work.InYou, dismissed)
		p.DismissedWork = append(p.DismissedWork, d...)
		p.Work.InThem, d = filterDismissed(p.Work.InThem, dismissed)
		p.DismissedWork = append(p.DismissedWork, d...)
	}
	// Stat rail counts: reflect the user's reality AFTER dismissals (Needs you tracks what
	// still waits on them, not what they already told HelloGitty to hide), but Open PRs
	// reads the raw board — a dismissal from the dashboard doesn't close a PR on GitHub.
	// Drafts are excluded from Open PRs so the number matches what a reviewer waits on;
	// this is said in the PR body.
	p.RailKnown = p.Work.Known
	if p.RailKnown {
		p.RailNeedsYou = p.Work.YourMove()
		for _, it := range board.Sent {
			if it.PR && it.State == "OPEN" && !it.Draft {
				p.RailOpenPRs++
			}
		}
	}
	for _, list := range [][]workRow{p.Work.You, p.Work.Them, p.Work.Done} {
		for _, r := range list {
			if r.Attn == "new" {
				p.WorkNew++
			}
		}
	}
	for _, o := range p.Work.Other {
		if o.New > 0 {
			p.WorkNew++
		}
	}
	for _, list := range [][]workRow{p.Work.InYou, p.Work.InThem} {
		for _, r := range list {
			if r.Attn == "new" {
				p.ReposNew++
			}
		}
	}
	for _, o := range p.Work.RepoOther {
		if o.New > 0 {
			p.ReposNew++
		}
	}
	for _, list := range [][]workRow{p.Work.ConvYou, p.Work.ConvThem} {
		for _, r := range list {
			if r.Attn == "new" {
				p.ConvNew++
			}
		}
	}

	notesURL := func(owner, name string) string {
		if r, ok := pst.Repo(owner, name); ok && r.Notes != "" {
			return "/notes/" + owner + "/" + name
		}
		return ""
	}

	prsByRepo := map[string][]prRow{}
	pl := pipelineView{Known: tel.PRsKnown, Err: tel.PRError, ErrF: friendlyError(tel.PRError)}
	onBoard, seenRepo := boardPRs(board), map[string]bool{}
	for _, pr := range withBoardPRs(tel.OurPRs, board, reports) {
		row := prRow{
			Repo: pr.Owner + "/" + pr.Name, Title: pr.Title, URL: pr.URL, Number: pr.Number,
			State: prState(pr), NotesURL: notesURL(pr.Owner, pr.Name),
		}
		if pr.CreatedAt != nil {
			row.Opened = pr.CreatedAt.UTC().Format("2006-01-02")
		}
		key := strings.ToLower(row.Repo)
		if it, ok := onBoard[key+"#"+strconv.Itoa(row.Number)]; ok && row.State == "Open" {
			row.withActions(it)
			pl.countActions(row)
		}
		if !seenRepo[key] {
			seenRepo[key] = true
			pl.Repos = append(pl.Repos, row.Repo)
		}
		prsByRepo[key] = append(prsByRepo[key], row)
		pl.PRs = append(pl.PRs, row)
		pl.Opened++
		switch row.State {
		case "Merged":
			pl.Merged++
		case "Closed":
			pl.Closed++
		default:
			pl.Open++
		}
	}
	if decided := pl.Merged + pl.Closed; decided > 0 {
		pl.Rate = fmt.Sprintf("%d%%", pl.Merged*100/decided)
	}
	sort.Slice(pl.Repos, func(i, j int) bool { return strings.ToLower(pl.Repos[i]) < strings.ToLower(pl.Repos[j]) })
	pl.All = pl.PRs
	if len(pl.PRs) > 10 {
		pl.PRs = pl.PRs[:10]
	}

	var counts []int
	if pst != nil {
		counts = make([]int, len(pst.Stages))
	}
	stageIdx := func(stage string) int { return pst.StageIndex(stage) }

	// claimed/closed counts and their repo-id lists feed the Seen button on the Watched issues
	// panel: a watch row with its CellKey marked Seen hides from the "need you" alerts, and the
	// forget sweep below drops cleared ids that no longer light any live watch.
	var claimed, closed int
	var claimedRepos, closedRepos []string
	for _, r := range reports {
		full := r.Owner + "/" + r.Name
		rw := row{
			Key: strings.ToLower(full), Owner: r.Owner, Name: r.Name, URL: "https://github.com/" + full,
			Health: store.HealthLabel(r.Repo),
			Open:   r.OpenIssuesTotal, GFI: r.OpenIssuesGFI, Unassigned: r.OpenIssuesUnassigned,
			DeniedTotal: r.DeniedPRsTotal, Error: checkError(tel.Errors[strings.ToLower(full)]),
			ErrorRaw: tel.Errors[strings.ToLower(full)],
			PRs:      prsByRepo[strings.ToLower(full)], NotesURL: notesURL(r.Owner, r.Name),
		}
		if len(r.DeniedPRs) > deniedShown {
			rw.Denied = r.DeniedPRs[:deniedShown]
		} else {
			rw.Denied = r.DeniedPRs
		}
		if r.LastCommit != nil {
			rw.AgeKnown = true
			rw.AgeDays = int(now.Sub(*r.LastCommit).Hours() / 24)
			rw.AgePct = min(rw.AgeDays, ageScaleDays) * 100 / ageScaleDays
			rw.AgeWarn = rw.AgeDays > 30
		}
		rw.Search = strings.ToLower(full + " " + rw.Health)
		if pr, ok := pst.Repo(r.Owner, r.Name); ok && pr.Stage != "" {
			rw.InPipeline, rw.Stage, rw.Label, rw.Level = true, pr.Stage, pr.Label, pr.Level
			rw.StageAbbr = pst.Stages[stageIdx(pr.Stage)].Abbr
			rowFailed := false
			for i, ph := range pst.Phases(pr) {
				rw.Phases = append(rw.Phases, phaseCell{Abbr: pst.Stages[i].Abbr, Name: pst.Stages[i].Name, State: string(ph)})
				if ph == pipeline.Failed {
					rowFailed = true
				}
			}
			counts[stageIdx(pr.Stage)]++
			p.TargetCount++
			if pr.Level == "caution" {
				p.FlaggedPipeline = append(p.FlaggedPipeline, rw)
			}
			if rowFailed {
				p.FailedPipeline = append(p.FailedPipeline, rw)
			}
		}
		for _, wr := range r.Watch {
			w := watchRow{
				Repo: full, Number: wr.Number, Title: wr.Title, Status: store.WatchLabel(wr.Status),
				ClaimDetail: wr.ClaimDetail, ChangedAt: wr.StatusChangedAt,
				URL: rw.URL + "/issues/" + strconv.Itoa(wr.Number),
			}
			switch w.Status {
			case "CLAIMED":
				claimed++
				claimedRepos = append(claimedRepos, fmt.Sprintf("%s#%d", r.Name, wr.Number))
			case "CLOSED_FIXED", "CLOSED_WONT":
				closed++
				closedRepos = append(closedRepos, fmt.Sprintf("%s#%d", r.Name, wr.Number))
			}
			w.Item = fmt.Sprintf("%s#%d", r.Name, wr.Number)
			rw.Watch = append(rw.Watch, w)
			p.Watch = append(p.Watch, w)
		}
		if rw.InPipeline {
			rw.Search += " " + strings.ToLower(rw.Stage+" "+rw.Label)
		}
		fillRepoDetail(&rw, r, news[strings.ToLower(full)], tel.OpenPRs[strings.ToLower(full)], now)
		if rw.NewCount > 0 {
			p.TrackedNew += rw.NewCount
			p.TrackedNewRepos++
		}
		rw.Peek = repoPeek(rw, now, overlaps)
		p.Rows = append(p.Rows, rw)
	}
	if pst != nil {
		for i, s := range pst.Stages {
			pl.Counts = append(pl.Counts, stageCount{Abbr: s.Abbr, Name: s.Name, Count: counts[i]})
		}
	}
	p.Pipeline = pl

	sort.SliceStable(p.Rows, func(i, j int) bool {
		a, b := p.Rows[i], p.Rows[j]
		if a.InPipeline != b.InPipeline {
			return a.InPipeline
		}
		if a.InPipeline && a.Stage != b.Stage {
			return stageIdx(a.Stage) > stageIdx(b.Stage)
		}
		return strings.ToLower(a.Owner+"/"+a.Name) < strings.ToLower(b.Owner+"/"+b.Name)
	})
	// The eye: which issues on the page you watch, and watches in repositories you don't track.
	if ws, ok := h.Source.(WatchSource); ok {
		p.CanWatch = true
		for _, r := range ws.OtherWatched() {
			full := r.Owner + "/" + r.Name
			for _, wr := range r.Watch {
				w := watchRow{Repo: full, Number: wr.Number, Title: wr.Title, Status: store.WatchLabel(wr.Status),
					ClaimDetail: wr.ClaimDetail, ChangedAt: wr.StatusChangedAt,
					URL: "https://github.com/" + full + "/issues/" + strconv.Itoa(wr.Number), Outside: true}
				switch w.Status {
				case "CLAIMED":
					claimed++
					claimedRepos = append(claimedRepos, fmt.Sprintf("%s#%d", r.Name, wr.Number))
				case "CLOSED_FIXED", "CLOSED_WONT":
					closed++
					closedRepos = append(closedRepos, fmt.Sprintf("%s#%d", r.Name, wr.Number))
				}
				w.Item = fmt.Sprintf("%s#%d", r.Name, wr.Number)
				p.Watch = append(p.Watch, w)
			}
		}
		markWatched(p, ws.WatchedKeys())
	}
	sort.SliceStable(p.Watch, func(i, j int) bool { return risk(p.Watch[i].Status) < risk(p.Watch[j].Status) })

	// Issues panel: most recent open issues.
	var watchedKeys map[string]bool
	if ws, ok := h.Source.(WatchSource); ok {
		watchedKeys = ws.WatchedKeys()
	}
	p.Issues, p.IssueTotal = h.buildPanelIssues(watchedKeys)

	pollFail := len(tel.Errors)
	fullName := map[string]string{}
	for _, r := range reports {
		fullName[strings.ToLower(r.Owner+"/"+r.Name)] = r.Owner + "/" + r.Name
	}
	type failure struct{ full, short, why string }
	var failures []failure
	for k, e := range tel.Errors {
		full := cmp.Or(fullName[k], k)
		_, short, _ := strings.Cut(full, "/")
		failures = append(failures, failure{full, short, e})
	}
	slices.SortFunc(failures, func(a, b failure) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.short), strings.ToLower(b.short)), strings.Compare(a.full, b.full))
	})
	var failWhy []string
	for _, f := range failures {
		failWhy = append(failWhy, failedLine(f.short, f.why))
		p.FailedRepos = append(p.FailedRepos, newFailedRepo(f.full, "https://github.com/"+f.full, f.why))
	}
	if tel.PRError != "" {
		pollFail++
		p.FailedRepos = append(p.FailedRepos, newFailedRepo("PR search", "", tel.PRError))
		failWhy = append(failWhy, failedLine("Searching for your pull requests", tel.PRError))
	}
	if p.Work.Err != "" {
		pollFail++
		p.FailedRepos = append(p.FailedRepos, newFailedRepo("your work", "", p.Work.Err))
		failWhy = append(failWhy, failedLine("Refreshing Your work", p.Work.Err))
	}
	// Unresolved pull-request threads — one row per sent PR with any review thread the user
	// has not replied to. Feeds /alerts/unresolved-threads.
	if board != nil {
		for _, it := range board.Sent {
			if !it.PR || it.State != "OPEN" {
				continue
			}
			var open []work.Thread
			for _, t := range it.Threads {
				if !t.RepliedLast {
					open = append(open, t)
				}
			}
			if len(open) > 0 {
				p.UnresolvedPRs = append(p.UnresolvedPRs, unresolvedPR{
					Repo: it.Repo, Number: it.Number, Title: it.Title, URL: it.URL, Threads: open,
				})
			}
		}
	}

	// The Watched issues panel still carries a Seen button that posts to /cells/clear with the
	// watch's cell key and item id. Mark previously cleared watches as Seen for the alert pages
	// and the panel; the forget sweep drops cleared ids no longer lit by any live watch, which
	// are now the only cleared ids anything can produce.
	if cs, ok := h.Source.(CellSource); ok {
		cleared := cs.Cleared()
		for i := range p.Watch {
			if k := p.Watch[i].CellKey(); k != "" {
				p.Watch[i].Seen = cleared[ClearedID(k, p.Watch[i].Item)]
			}
		}
		if settled := !lastPoll.IsZero() && len(reports) > 0; settled {
			present := []clearedState{
				{Key: "watch-claimed", Items: claimedRepos},
				{Key: "watch-closed", Items: closedRepos},
			}
			if forget := applyCleared(present, cleared, true); len(forget) > 0 {
				if err := cs.ForgetCleared(forget); err != nil {
					log.Printf("dashboard: forget cleared indicators: %v", err)
				}
			}
		}
	}

	// Alert detail page data.
	for _, w := range p.Watch {
		switch w.Status {
		case "CLAIMED":
			if !w.Seen {
				p.ClaimedWatch = append(p.ClaimedWatch, w)
			}
		case "CLOSED_FIXED", "CLOSED_WONT":
			if !w.Seen {
				p.ClosedWatch = append(p.ClosedWatch, w)
			}
		}
	}
	p.ClaimedCount = len(p.ClaimedWatch)
	p.ClosedCount = len(p.ClosedWatch)

	p.SecurityFeed = h.Source.Security()
	p.SecurityErrF = securityError(p.SecurityFeed.Error)

	p.ConfigListen = h.ConfigListen
	p.ConfigDatabase = h.ConfigDatabase
	p.ConfigSnapshot = h.ConfigSnapshot
	p.ConfigReposFile = h.ConfigReposFile
	p.ConfigInbox = h.ConfigInbox
	p.ConfigMaintain = h.ConfigMaintain
	p.LayoutDefault = template.JS(h.LayoutDefault)

	return p, nil
}

func (h *Handler) mascot() *mascot {
	if h.Mascot == nil {
		return nil
	}
	entries, err := fs.ReadDir(h.Mascot, ".")
	if err != nil {
		return nil
	}
	m := &mascot{}
	for _, e := range entries {
		name := e.Name()
		switch {
		case strings.HasPrefix(name, "kitten-routine-") && path.Ext(name) == ".mp4":
			m.Routine = append(m.Routine, "/mascot/"+name)
		case strings.HasPrefix(name, "kitten-news-") && path.Ext(name) == ".mp4":
			m.News = append(m.News, "/mascot/"+name)
		case name == "rest.png":
			m.Rest = "/mascot/rest.png"
		}
	}
	if len(m.Routine) == 0 || m.Rest == "" {
		return nil
	}
	return m
}

// duration reads like "1 min 26 s" rather than "86 S".
func duration(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	if s < 60 {
		return strconv.Itoa(s) + " s"
	}
	if s%60 == 0 {
		return strconv.Itoa(s/60) + " min"
	}
	return strconv.Itoa(s/60) + " min " + strconv.Itoa(s%60) + " s"
}

// withBoardPRs adds your pull requests in tracked repositories that the work board has and the
// pull request search missed. GitHub's search leaves some out (impeccable#1084, merged, was one),
// and the merge rate and each repository's "Your pull requests here" would miss them.
func withBoardPRs(prs []PR, b *work.Board, reports []store.RepoReport) []PR {
	if b == nil {
		return prs
	}
	tracked, have := map[string]bool{}, map[string]bool{}
	for _, r := range reports {
		tracked[strings.ToLower(r.Owner+"/"+r.Name)] = true
	}
	for _, pr := range prs {
		have[strings.ToLower(pr.Owner+"/"+pr.Name)+"#"+strconv.Itoa(pr.Number)] = true
	}
	out := append([]PR(nil), prs...)
	for _, it := range b.Sent {
		k := strings.ToLower(it.Repo) + "#" + strconv.Itoa(it.Number)
		if !it.PR || it.Role != work.RoleAuthor || have[k] || !tracked[strings.ToLower(it.Repo)] {
			continue
		}
		owner, name, _ := strings.Cut(it.Repo, "/")
		created := it.CreatedAt
		pr := PR{Owner: owner, Name: name, Number: it.Number, Title: it.Title, URL: it.URL, State: "open", CreatedAt: &created}
		switch it.State {
		case "MERGED":
			pr.State, pr.Merged = "closed", true
		case "CLOSED":
			pr.State = "closed"
		}
		have[k] = true
		out = append(out, pr)
	}
	return out
}

func prState(pr PR) string {
	switch {
	case pr.Merged:
		return "Merged"
	case pr.State == "closed":
		return "Closed"
	default:
		return "Open"
	}
}

func risk(status string) int {
	switch status {
	case "CLAIMED":
		return 0
	case "CLOSED_FIXED", "CLOSED_WONT":
		return 1
	default:
		return 2
	}
}

// serveApp serves the built React application under /app/.
//
// Three things here are decisions rather than defaults, and each fails quietly
// in a way that looks like something else.
//
// SPA FALLBACK. A path under /app/ naming no file serves index.html rather than
// 404, because a client-routed application owns its own URL space: /app/repos
// is a route the app resolves, not a file on disk. Without it, every deep link
// and every refresh away from the root 404s, which reads as a broken deploy.
//
// The fallback is deliberately NOT applied to asset requests. A missing .js or
// .css must 404 honestly; serving index.html in its place hands the browser an
// HTML document where it expected a script, and the failure surfaces as an
// opaque MIME-type complaint rather than a 404 naming the file.
//
// CACHING SPLITS BY NAME. Vite fingerprints asset filenames with a content
// hash, so those are immutable and cache for a year. index.html is not
// fingerprinted — it is the document pointing at the current hashes — so it
// must never be cached, or a user keeps loading a page referencing assets this
// binary no longer contains.
func (h *Handler) serveApp(w http.ResponseWriter, r *http.Request) {
	const prefix = "/app"

	rel := strings.TrimPrefix(r.URL.Path, prefix)
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		rel = "index.html"
	}

	// http.FileServer would do this containment for us, but this handler
	// resolves names itself in order to implement the fallback, so it has to.
	rel = path.Clean(rel)
	if rel == "." || strings.HasPrefix(rel, "..") {
		rel = "index.html"
	}

	data, err := fs.ReadFile(h.App, rel)
	if err != nil {
		if ext := path.Ext(rel); ext != "" && ext != ".html" {
			http.NotFound(w, r)
			return
		}
		data, err = fs.ReadFile(h.App, "index.html")
		if err != nil {
			http.Error(w, "app not built into this binary", http.StatusNotFound)
			return
		}
		rel = "index.html"
	}

	if rel == "index.html" {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	if ctype := mime.TypeByExtension(path.Ext(rel)); ctype != "" {
		w.Header().Set("Content-Type", ctype)
	}
	w.Write(data)
}

// serveAppIndex serves the React document at a path outside /app/.
//
// It exists because serveApp resolves a file from the request path, and at "/"
// there is no path to resolve. Sharing the caching rule matters: index.html is
// not fingerprinted, so it must never be cached whichever door it came
// through, or a viewer keeps loading a page pointing at assets this binary no
// longer holds.
func (h *Handler) serveAppIndex(w http.ResponseWriter, r *http.Request) {
	data, err := fs.ReadFile(h.App, "index.html")
	if err != nil {
		// The flag says React, the bundle is not there. Fall back to the
		// dashboard that exists rather than serving an error — a
		// misconfiguration should not take the product away.
		h.serveDashboard(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(data)
}
