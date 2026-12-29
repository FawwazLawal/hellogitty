package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS repos (
    id          INTEGER PRIMARY KEY,
    owner       TEXT NOT NULL,
    name        TEXT NOT NULL,
    upstream    TEXT NOT NULL,
    status      TEXT DEFAULT 'active',
    last_poll   DATETIME,
    last_commit DATETIME,
    UNIQUE(owner, name)
);

CREATE TABLE IF NOT EXISTS issues (
    id              INTEGER PRIMARY KEY,
    repo_id         INTEGER REFERENCES repos(id),
    number          INTEGER NOT NULL,
    title           TEXT,
    state           TEXT,
    labels          TEXT,
    assignees       TEXT,
    body            TEXT,
    created_at      DATETIME,
    updated_at      DATETIME,
    closed_at       DATETIME,
    claim_signal    TEXT,
    claim_detail    TEXT,
    UNIQUE(repo_id, number)
);

CREATE TABLE IF NOT EXISTS pull_requests (
    id                  INTEGER PRIMARY KEY,
    repo_id             INTEGER REFERENCES repos(id),
    number              INTEGER NOT NULL,
    title               TEXT,
    state               TEXT,
    merged              INTEGER,
    merged_at           DATETIME,
    closed_at           DATETIME,
    author_association  TEXT,
    body                TEXT,
    closing_comment     TEXT,
    review_verdict      TEXT,
    UNIQUE(repo_id, number)
);

CREATE TABLE IF NOT EXISTS watch_list (
    id                  INTEGER PRIMARY KEY,
    repo_id             INTEGER REFERENCES repos(id),
    issue_number        INTEGER NOT NULL,
    added_at            DATETIME DEFAULT CURRENT_TIMESTAMP,
    status              TEXT DEFAULT 'open',
    status_changed_at   DATETIME,
    UNIQUE(repo_id, issue_number)
);

CREATE TABLE IF NOT EXISTS first_seen (
    event_id    TEXT PRIMARY KEY,
    seen_at     DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS overlap (
    repo        TEXT NOT NULL COLLATE NOCASE,
    number      INTEGER NOT NULL,
    signal      TEXT NOT NULL,
    hard        INTEGER NOT NULL,
    actor       TEXT,
    url         TEXT,
    summary     TEXT,
    occurred_at DATETIME,
    reported_at DATETIME NOT NULL,
    PRIMARY KEY (repo, number, signal)
);

CREATE TABLE IF NOT EXISTS ack (
    id          TEXT PRIMARY KEY,
    acked_at    DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS repo_choice (
    repo        TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    action      TEXT NOT NULL,
    chosen_at   DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS cross_references (
    our_repo    TEXT NOT NULL COLLATE NOCASE,
    our_number  INTEGER NOT NULL,
    ref_repo    TEXT NOT NULL COLLATE NOCASE,
    ref_number  INTEGER NOT NULL,
    ref_title   TEXT,
    ref_author  TEXT,
    ref_url     TEXT,
    ref_state   TEXT,
    ref_at      DATETIME NOT NULL,
    seen_at     DATETIME NOT NULL,
    PRIMARY KEY (our_repo, our_number, ref_repo, ref_number)
);

CREATE TABLE IF NOT EXISTS our_comments (
    repo_id      INTEGER REFERENCES repos(id),
    issue_number INTEGER NOT NULL,
    comment_id   INTEGER NOT NULL,
    commented_at DATETIME NOT NULL,
    UNIQUE(repo_id, issue_number)
);

CREATE TABLE IF NOT EXISTS kept (
    name        TEXT PRIMARY KEY,
    value       TEXT NOT NULL,
    kept_at     DATETIME NOT NULL
);

-- One index for each read a page makes on every load. Without them each of those reads goes through
-- the whole table, texts included. They hold the order, so the first rows are found at once.
CREATE INDEX IF NOT EXISTS issues_by_repo ON issues(repo_id, created_at DESC, number DESC, labels, assignees) WHERE state = 'open';
CREATE INDEX IF NOT EXISTS issues_by_created ON issues(created_at DESC, number DESC) WHERE state = 'open';
CREATE INDEX IF NOT EXISTS issues_by_updated ON issues(updated_at DESC, number DESC) WHERE state = 'open';
CREATE INDEX IF NOT EXISTS pulls_denied ON pull_requests(repo_id, closed_at DESC, number DESC, author_association, title, closing_comment, review_verdict)
    WHERE merged = 0 AND state = 'closed';
CREATE INDEX IF NOT EXISTS pulls_by_end ON pull_requests(repo_id, COALESCE(merged_at, closed_at) DESC, number DESC) WHERE state = 'closed';
`

// The reads a page makes on every load, each served by an index of the schema. Where two rows have
// the same time the higher number comes first.
const (
	openCountsSQL = `SELECT
				COUNT(*),
				COALESCE(SUM(CASE WHEN lower(labels) LIKE '%good first issue%' OR lower(labels) LIKE '%good-first-issue%'
					OR lower(labels) LIKE '%good_first_issue%' THEN 1 ELSE 0 END), 0),
				COALESCE(SUM(CASE WHEN assignees IS NULL OR assignees = '[]' THEN 1 ELSE 0 END), 0)
			FROM issues WHERE repo_id = ? AND state = 'open'`
	newestIssuesSQL = `SELECT number, title, COALESCE(labels, '[]'), COALESCE(assignees, '[]'), COALESCE(claim_signal, ''), created_at
		FROM issues WHERE repo_id = ? AND state = 'open' ORDER BY created_at DESC, number DESC LIMIT ?`
	deniedPRsSQL = `SELECT number, COALESCE(title, ''), COALESCE(author_association, ''),
			COALESCE(closing_comment, ''), COALESCE(review_verdict, ''), closed_at
		FROM pull_requests WHERE repo_id = ? AND merged = 0 AND state = 'closed'
			AND author_association IN ` + outsideAssociations + `
		ORDER BY closed_at DESC, number DESC`
	latestClosedSQL = `SELECT number, title, COALESCE(merged, 0), COALESCE(merged_at, closed_at), COALESCE(author_association, '')
		FROM pull_requests WHERE repo_id = ? AND state = 'closed' AND COALESCE(merged_at, closed_at) IS NOT NULL
		ORDER BY COALESCE(merged_at, closed_at) DESC, number DESC LIMIT ?`
	recentIssuesSQL = `SELECT r.owner || '/' || r.name, i.number, i.title, COALESCE(i.labels, '[]'), COALESCE(i.assignees, '[]'),
		COALESCE(i.claim_signal, ''), i.created_at FROM issues i JOIN repos r ON r.id = i.repo_id
		WHERE i.state = 'open' AND i.created_at >= ? ORDER BY i.created_at DESC, i.number DESC`
	topIssuesSQL = `SELECT r.owner || '/' || r.name, i.number, i.title, COALESCE(i.labels, '[]'), COALESCE(i.assignees, '[]'),
		COALESCE(i.claim_signal, ''), i.created_at FROM issues i JOIN repos r ON r.id = i.repo_id
		WHERE i.state = 'open' AND r.status = 'active' ORDER BY i.updated_at DESC, i.number DESC LIMIT ?`
	countIssuesSQL = `SELECT COUNT(*) FROM issues i JOIN repos r ON r.id = i.repo_id
		WHERE i.state = 'open' AND r.status = 'active' AND i.updated_at >= ?`
	pageIssuesSQL = `SELECT r.owner || '/' || r.name, i.number, i.title, COALESCE(i.labels, '[]'), COALESCE(i.assignees, '[]'),
		COALESCE(i.claim_signal, ''), i.created_at FROM issues i JOIN repos r ON r.id = i.repo_id
		WHERE i.state = 'open' AND r.status = 'active' AND i.updated_at >= ?
		ORDER BY i.updated_at DESC, i.number DESC LIMIT ? OFFSET ?`
)

// schemaVersion goes up whenever schema gains a table or an index, so an existing database runs the schema
// again; every statement in it is CREATE ... IF NOT EXISTS. 2 added first_seen and overlap; 3 added
// ack; 4 added repo_choice; 5 added cross_references; 6 added our_comments; 7 added kept;
// 8 added the indexes.
const schemaVersion = 8

type Store struct {
	db *sql.DB
}

type Repo struct {
	ID         int64
	Owner      string
	Name       string
	Upstream   string
	Status     string
	LastPoll   *time.Time
	LastCommit *time.Time
}

type Issue struct {
	RepoID      int64
	Number      int
	Title       string
	State       string
	Labels      string
	Assignees   string
	Body        string
	CreatedAt   *time.Time
	UpdatedAt   *time.Time
	ClosedAt    *time.Time
	ClaimSignal string
	ClaimDetail string
}

type PullRequest struct {
	RepoID            int64
	Number            int
	Title             string
	State             string
	Merged            bool
	MergedAt          *time.Time
	ClosedAt          *time.Time
	AuthorAssociation string
	Body              string
}

type WatchItem struct {
	ID              int64
	RepoID          int64
	IssueNumber     int
	Status          string
	StatusChangedAt *time.Time
}

func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := s.mergeCaseDuplicates(); err != nil {
		db.Close()
		return nil, fmt.Errorf("merge duplicate repositories: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v >= schemaVersion {
		return nil
	}
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	_, err := s.db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion))
	return err
}

func (s *Store) UpsertRepo(owner, name, upstream string) (int64, error) {
	// GitHub names are case-insensitive: "owner/Name" and "owner/name" are one repository, so an
	// existing row in any case is the one to use.
	var id int64
	err := s.db.QueryRow(`SELECT id FROM repos WHERE owner = ? COLLATE NOCASE AND name = ? COLLATE NOCASE ORDER BY id LIMIT 1`, owner, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	_, err = s.db.Exec(`INSERT INTO repos (owner, name, upstream) VALUES (?, ?, ?)
		ON CONFLICT(owner, name) DO UPDATE SET upstream = excluded.upstream`, owner, name, upstream)
	if err != nil {
		return 0, err
	}
	err = s.db.QueryRow(`SELECT id FROM repos WHERE owner = ? AND name = ?`, owner, name).Scan(&id)
	return id, err
}

// mergeCaseDuplicates folds repository rows that differ only in letter case into one, keeping the
// row the poller checks (or the oldest). Watches move to it; the duplicate's copies of issues and
// pull requests are dropped, since the kept row has its own.
func (s *Store) mergeCaseDuplicates() error {
	rows, err := s.db.Query(`SELECT d.id, k.id FROM repos d JOIN repos k
		ON lower(d.owner) = lower(k.owner) AND lower(d.name) = lower(k.name) AND d.id != k.id
		WHERE k.id = (SELECT id FROM repos r WHERE lower(r.owner) = lower(d.owner) AND lower(r.name) = lower(d.name)
			ORDER BY r.last_poll IS NULL, r.id LIMIT 1)`)
	if err != nil {
		return err
	}
	var pairs [][2]int64
	for rows.Next() {
		var dup, keep int64
		if err := rows.Scan(&dup, &keep); err != nil {
			rows.Close()
			return err
		}
		pairs = append(pairs, [2]int64{dup, keep})
	}
	rows.Close()
	for _, p := range pairs {
		for _, q := range []string{
			`UPDATE OR IGNORE watch_list SET repo_id = ? WHERE repo_id = ?`,
		} {
			if _, err := s.db.Exec(q, p[1], p[0]); err != nil {
				return err
			}
		}
		for _, q := range []string{
			`DELETE FROM watch_list WHERE repo_id = ?`, `DELETE FROM issues WHERE repo_id = ?`,
			`DELETE FROM pull_requests WHERE repo_id = ?`, `DELETE FROM repos WHERE id = ?`,
		} {
			if _, err := s.db.Exec(q, p[0]); err != nil {
				return err
			}
		}
	}
	return nil
}

// RemoveWatchByName drops an issue from the watch list by repository name, in any letter case.
func (s *Store) RemoveWatchByName(owner, name string, issueNumber int) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM watch_list WHERE issue_number = ? AND repo_id IN
		(SELECT id FROM repos WHERE owner = ? COLLATE NOCASE AND name = ? COLLATE NOCASE)`, issueNumber, owner, name)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *Store) RepoByName(owner, name string) (*Repo, error) {
	r := &Repo{}
	var lp, lc nullTime
	err := s.db.QueryRow(`SELECT id, owner, name, upstream, COALESCE(status, 'active'), last_poll, last_commit
		FROM repos WHERE owner = ? COLLATE NOCASE AND name = ? COLLATE NOCASE`, owner, name).
		Scan(&r.ID, &r.Owner, &r.Name, &r.Upstream, &r.Status, &lp, &lc)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.LastPoll, r.LastCommit = lp.ptr(), lc.ptr()
	return r, nil
}

func (s *Store) Repos() ([]Repo, error) {
	rows, err := s.db.Query(`SELECT id, owner, name, upstream, COALESCE(status, 'active'), last_poll, last_commit
		FROM repos ORDER BY owner, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Repo
	for rows.Next() {
		var r Repo
		var lp, lc nullTime
		if err := rows.Scan(&r.ID, &r.Owner, &r.Name, &r.Upstream, &r.Status, &lp, &lc); err != nil {
			return nil, err
		}
		r.LastPoll, r.LastCommit = lp.ptr(), lc.ptr()
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) SetRepoPoll(repoID int64, polledAt time.Time, lastCommit *time.Time, status string) error {
	_, err := s.db.Exec(`UPDATE repos SET last_poll = ?, last_commit = COALESCE(?, last_commit), status = ? WHERE id = ?`,
		ts(&polledAt), ts(lastCommit), status, repoID)
	return err
}

func (s *Store) UpsertIssue(i Issue) error {
	_, err := s.db.Exec(`INSERT INTO issues
		(repo_id, number, title, state, labels, assignees, body, created_at, updated_at, closed_at, claim_signal, claim_detail)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(repo_id, number) DO UPDATE SET
			title = excluded.title, state = excluded.state, labels = excluded.labels,
			assignees = excluded.assignees, body = excluded.body, created_at = excluded.created_at,
			updated_at = excluded.updated_at, closed_at = excluded.closed_at,
			claim_signal = excluded.claim_signal, claim_detail = excluded.claim_detail`,
		i.RepoID, i.Number, i.Title, i.State, i.Labels, i.Assignees, i.Body,
		ts(i.CreatedAt), ts(i.UpdatedAt), ts(i.ClosedAt), nullStr(i.ClaimSignal), nullStr(i.ClaimDetail))
	return err
}

// MarkMissingIssuesClosed closes stored open issues absent from a complete open-issue fetch.
func (s *Store) MarkMissingIssuesClosed(repoID int64, openNumbers []int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`CREATE TEMP TABLE IF NOT EXISTS seen (n INTEGER PRIMARY KEY)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM seen`); err != nil {
		return err
	}
	for _, n := range openNumbers {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO seen (n) VALUES (?)`, n); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE issues SET state = 'closed'
		WHERE repo_id = ? AND state = 'open' AND number NOT IN (SELECT n FROM seen)`, repoID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) UpsertPR(p PullRequest) error {
	_, err := s.db.Exec(`INSERT INTO pull_requests
		(repo_id, number, title, state, merged, merged_at, closed_at, author_association, body)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(repo_id, number) DO UPDATE SET
			title = excluded.title, state = excluded.state, merged = excluded.merged,
			merged_at = excluded.merged_at, closed_at = excluded.closed_at,
			author_association = excluded.author_association, body = excluded.body`,
		p.RepoID, p.Number, p.Title, p.State, boolInt(p.Merged), ts(p.MergedAt), ts(p.ClosedAt),
		p.AuthorAssociation, p.Body)
	return err
}

// PRDetailFetched reports whether the closing comment for a PR has been looked up. An empty
// string means it was looked up and nothing was found; NULL means it was never looked up.
func (s *Store) PRDetailFetched(repoID int64, number int) (bool, error) {
	var c sql.NullString
	err := s.db.QueryRow(`SELECT closing_comment FROM pull_requests WHERE repo_id = ? AND number = ?`,
		repoID, number).Scan(&c)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return c.Valid, err
}

func (s *Store) SetPRDetail(repoID int64, number int, closingComment, reviewVerdict string) error {
	_, err := s.db.Exec(`UPDATE pull_requests SET closing_comment = ?, review_verdict = ? WHERE repo_id = ? AND number = ?`,
		closingComment, nullStr(reviewVerdict), repoID, number)
	return err
}

func (s *Store) AddWatch(repoID int64, issueNumber int) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO watch_list (repo_id, issue_number) VALUES (?, ?)`, repoID, issueNumber)
	return err
}

// FirstSeen returns when an event was first recorded, recording now if it is new. It gives a
// stable time to events GitHub does not timestamp, such as a merge conflict appearing.
func (s *Store) FirstSeen(eventID string, now time.Time) (time.Time, error) {
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO first_seen (event_id, seen_at) VALUES (?, ?)`, eventID, ts(&now)); err != nil {
		return time.Time{}, err
	}
	var at nullTime
	if err := s.db.QueryRow(`SELECT seen_at FROM first_seen WHERE event_id = ?`, eventID).Scan(&at); err != nil {
		return time.Time{}, err
	}
	return at.t, nil
}

// Overlap is a sign that someone else is working on an issue you plan to take, recorded the one
// time it was reported. Rows are never updated, so a report keeps its id, time and wording.
type Overlap struct {
	Repo       string
	Number     int
	Signal     string // "pr-8521", "assigned-octocat", "claim-123", "closed", "similar-pr-8521"
	Hard       bool   // false for a shared-title-words match, which is only worth a look
	Actor      string
	URL        string
	Summary    string
	OccurredAt time.Time
	ReportedAt time.Time
}

// AddOverlap records a report. Recording the same issue and signal again changes nothing.
func (s *Store) AddOverlap(o Overlap) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO overlap (repo, number, signal, hard, actor, url, summary, occurred_at, reported_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, o.Repo, o.Number, o.Signal, o.Hard, nullStr(o.Actor), nullStr(o.URL),
		nullStr(o.Summary), ts(&o.OccurredAt), ts(&o.ReportedAt))
	return err
}

// Overlaps returns every recorded report, oldest first.
func (s *Store) Overlaps() ([]Overlap, error) {
	rows, err := s.db.Query(`SELECT repo, number, signal, hard, COALESCE(actor, ''), COALESCE(url, ''), COALESCE(summary, ''),
		occurred_at, reported_at FROM overlap ORDER BY reported_at, repo, number, signal`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Overlap
	for rows.Next() {
		var o Overlap
		var occurred, reported nullTime
		if err := rows.Scan(&o.Repo, &o.Number, &o.Signal, &o.Hard, &o.Actor, &o.URL, &o.Summary, &occurred, &reported); err != nil {
			return nil, err
		}
		o.OccurredAt, o.ReportedAt = occurred.t, reported.t
		out = append(out, o)
	}
	return out, rows.Err()
}

// RecentIssue is an open issue in a tracked repository, opened recently.
type RecentIssue struct {
	Repo        string // owner/name
	Number      int
	Title       string
	Labels      []string
	Assignees   []string
	ClaimSignal string
	CreatedAt   time.Time
}

// RecentIssues lists open issues in tracked repositories opened since the given time, newest first.
func (s *Store) RecentIssues(since time.Time) ([]RecentIssue, error) {
	rows, err := s.db.Query(recentIssuesSQL, ts(&since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecentIssue
	for rows.Next() {
		var ri RecentIssue
		var labels, assignees string
		var created nullTime
		if err := rows.Scan(&ri.Repo, &ri.Number, &ri.Title, &labels, &assignees, &ri.ClaimSignal, &created); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(labels), &ri.Labels)
		json.Unmarshal([]byte(assignees), &ri.Assignees)
		ri.CreatedAt = created.t
		out = append(out, ri)
	}
	return out, rows.Err()
}

// TopOpenIssues lists the n most recently updated open issues across tracked repositories.
func (s *Store) TopOpenIssues(n int) ([]RecentIssue, error) {
	rows, err := s.db.Query(topIssuesSQL, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecentIssue
	for rows.Next() {
		var ri RecentIssue
		var labels, assignees string
		var created nullTime
		if err := rows.Scan(&ri.Repo, &ri.Number, &ri.Title, &labels, &assignees, &ri.ClaimSignal, &created); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(labels), &ri.Labels)
		json.Unmarshal([]byte(assignees), &ri.Assignees)
		ri.CreatedAt = created.t
		out = append(out, ri)
	}
	return out, rows.Err()
}

// PageOpenIssues lists open issues updated since the given time, paginated. It returns the matching
// issues for the requested page and the total count of issues in the window.
func (s *Store) PageOpenIssues(since time.Time, offset, limit int) ([]RecentIssue, int, error) {
	var total int
	err := s.db.QueryRow(countIssuesSQL, ts(&since)).Scan(&total)
	if err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(pageIssuesSQL, ts(&since), limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []RecentIssue
	for rows.Next() {
		var ri RecentIssue
		var labels, assignees string
		var created nullTime
		if err := rows.Scan(&ri.Repo, &ri.Number, &ri.Title, &labels, &assignees, &ri.ClaimSignal, &created); err != nil {
			return nil, 0, err
		}
		json.Unmarshal([]byte(labels), &ri.Labels)
		json.Unmarshal([]byte(assignees), &ri.Assignees)
		ri.CreatedAt = created.t
		out = append(out, ri)
	}
	return out, total, rows.Err()
}

// SearchOpenIssues searches open issues by title, number or repo name across all pages within the
// time window. It returns matching issues (paginated) and the total count of matches.
func (s *Store) SearchOpenIssues(since time.Time, q string, offset, limit int) ([]RecentIssue, int, error) {
	like := "%" + q + "%"
	var total int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM issues i JOIN repos r ON r.id = i.repo_id
		WHERE i.state = 'open' AND r.status = 'active' AND i.updated_at >= ?
		AND (LOWER(i.title) LIKE LOWER(?) OR CAST(i.number AS TEXT) LIKE ? OR LOWER(r.owner || '/' || r.name) LIKE LOWER(?))`,
		ts(&since), like, like, like).Scan(&total)
	if err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(`SELECT r.owner || '/' || r.name, i.number, i.title, COALESCE(i.labels, '[]'), COALESCE(i.assignees, '[]'),
		COALESCE(i.claim_signal, ''), i.created_at FROM issues i JOIN repos r ON r.id = i.repo_id
		WHERE i.state = 'open' AND r.status = 'active' AND i.updated_at >= ?
		AND (LOWER(i.title) LIKE LOWER(?) OR CAST(i.number AS TEXT) LIKE ? OR LOWER(r.owner || '/' || r.name) LIKE LOWER(?))
		ORDER BY i.updated_at DESC, i.number DESC LIMIT ? OFFSET ?`, ts(&since), like, like, like, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []RecentIssue
	for rows.Next() {
		var ri RecentIssue
		var labels, assignees string
		var created nullTime
		if err := rows.Scan(&ri.Repo, &ri.Number, &ri.Title, &labels, &assignees, &ri.ClaimSignal, &created); err != nil {
			return nil, 0, err
		}
		json.Unmarshal([]byte(labels), &ri.Labels)
		json.Unmarshal([]byte(assignees), &ri.Assignees)
		ri.CreatedAt = created.t
		out = append(out, ri)
	}
	return out, total, rows.Err()
}

// newestIssues lists a repository's newest open issues.
func (s *Store) newestIssues(r Repo, n int) ([]RecentIssue, error) {
	rows, err := s.db.Query(newestIssuesSQL, r.ID, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecentIssue
	for rows.Next() {
		ri := RecentIssue{Repo: r.Owner + "/" + r.Name}
		var labels, assignees string
		var created nullTime
		if err := rows.Scan(&ri.Number, &ri.Title, &labels, &assignees, &ri.ClaimSignal, &created); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(labels), &ri.Labels)
		json.Unmarshal([]byte(assignees), &ri.Assignees)
		ri.CreatedAt = created.t
		out = append(out, ri)
	}
	return out, rows.Err()
}

// latestClosed lists a repository's most recently merged or closed pull requests.
func (s *Store) latestClosed(repoID int64, n int) ([]ClosedPR, error) {
	rows, err := s.db.Query(latestClosedSQL, repoID, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ClosedPR
	for rows.Next() {
		var c ClosedPR
		var at nullTime
		if err := rows.Scan(&c.Number, &c.Title, &c.Merged, &at, &c.AuthorAssociation); err != nil {
			return nil, err
		}
		c.At = at.t
		out = append(out, c)
	}
	return out, rows.Err()
}

// Keep stores value as JSON under name, in place of what was there, so that it outlives a restart.
func (s *Store) Keep(name string, value any, at time.Time) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO kept (name, value, kept_at) VALUES (?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET value = excluded.value, kept_at = excluded.kept_at`, name, string(b), ts(&at))
	return err
}

// Kept reads what Keep stored under name into value; false when there is nothing.
func (s *Store) Kept(name string, value any) (bool, error) {
	var b string
	err := s.db.QueryRow(`SELECT value FROM kept WHERE name = ?`, name).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(b), value)
}

// Ack records that an item was acknowledged. Acknowledging it again keeps the first time.
func (s *Store) Ack(id string, at time.Time) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO ack (id, acked_at) VALUES (?, ?)`, id, ts(&at))
	return err
}

// Repositories you added or removed on the dashboard, on top of the config file. The config file is
// never rewritten: it may be shared, generated, or someone else's (a repos_file another tool owns).
const (
	RepoAdded   = "add"
	RepoRemoved = "remove"
)

// SetRepoChoice records that you added or removed a repository ("owner/name").
func (s *Store) SetRepoChoice(full, action string, at time.Time) error {
	_, err := s.db.Exec(`INSERT INTO repo_choice (repo, name, action, chosen_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(repo) DO UPDATE SET name = excluded.name, action = excluded.action, chosen_at = excluded.chosen_at`,
		strings.ToLower(full), full, action, ts(&at))
	return err
}

// ForgetRepoChoice drops a choice, so the config file alone decides again.
func (s *Store) ForgetRepoChoice(full string) error {
	_, err := s.db.Exec(`DELETE FROM repo_choice WHERE repo = ?`, strings.ToLower(full))
	return err
}

// RepoChoices returns the repositories you added and removed, oldest first, as "owner/name".
func (s *Store) RepoChoices() (added, removed []string, err error) {
	rows, err := s.db.Query(`SELECT name, action FROM repo_choice ORDER BY chosen_at, repo`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, action string
		if err := rows.Scan(&name, &action); err != nil {
			return nil, nil, err
		}
		if action == RepoAdded {
			added = append(added, name)
		} else {
			removed = append(removed, name)
		}
	}
	return added, removed, rows.Err()
}

// Unack forgets acknowledged ids.
func (s *Store) Unack(ids ...string) error {
	for _, id := range ids {
		if _, err := s.db.Exec(`DELETE FROM ack WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}

// UnackPrefix forgets every acknowledged id that starts with prefix.
func (s *Store) UnackPrefix(prefix string) error {
	_, err := s.db.Exec(`DELETE FROM ack WHERE substr(id, 1, ?) = ?`, len(prefix), prefix)
	return err
}

// Acked returns every acknowledged id and when.
func (s *Store) Acked() (map[string]time.Time, error) {
	rows, err := s.db.Query(`SELECT id, acked_at FROM ack`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var id string
		var at nullTime
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at.t
	}
	return out, rows.Err()
}

// RemoveWatch drops an issue from the watch list and reports whether it was being watched.
func (s *Store) RemoveWatch(repoID int64, issueNumber int) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM watch_list WHERE repo_id = ? AND issue_number = ?`, repoID, issueNumber)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *Store) WatchList(repoID int64) ([]WatchItem, error) {
	rows, err := s.db.Query(`SELECT id, repo_id, issue_number, COALESCE(status, 'open'), status_changed_at
		FROM watch_list WHERE repo_id = ? ORDER BY issue_number`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WatchItem
	for rows.Next() {
		var w WatchItem
		var sc nullTime
		if err := rows.Scan(&w.ID, &w.RepoID, &w.IssueNumber, &w.Status, &sc); err != nil {
			return nil, err
		}
		w.StatusChangedAt = sc.ptr()
		out = append(out, w)
	}
	return out, rows.Err()
}

// WatchedIssue is a watch-list entry with its repository's name.
type WatchedIssue struct {
	WatchItem
	Owner, Name string
}

// AllWatches returns every watched issue, in any repository.
func (s *Store) AllWatches() ([]WatchedIssue, error) {
	rows, err := s.db.Query(`SELECT w.id, w.repo_id, w.issue_number, COALESCE(w.status, 'open'), w.status_changed_at, r.owner, r.name
		FROM watch_list w JOIN repos r ON r.id = w.repo_id ORDER BY r.owner, r.name, w.issue_number`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WatchedIssue
	for rows.Next() {
		var w WatchedIssue
		var sc nullTime
		if err := rows.Scan(&w.ID, &w.RepoID, &w.IssueNumber, &w.Status, &sc, &w.Owner, &w.Name); err != nil {
			return nil, err
		}
		w.StatusChangedAt = sc.ptr()
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) SetWatchStatus(id int64, status string, at time.Time) error {
	_, err := s.db.Exec(`UPDATE watch_list SET status = ?, status_changed_at = ? WHERE id = ?`, status, ts(&at), id)
	return err
}

// OurComment is an issue where the authenticated user posted a comment.
type OurComment struct {
	RepoID      int64
	IssueNumber int
	CommentID   int64
	CommentedAt time.Time
}

func (s *Store) UpsertOurComment(c OurComment) error {
	_, err := s.db.Exec(`INSERT INTO our_comments (repo_id, issue_number, comment_id, commented_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(repo_id, issue_number) DO UPDATE SET
			comment_id = excluded.comment_id, commented_at = excluded.commented_at
		WHERE excluded.comment_id > our_comments.comment_id`,
		c.RepoID, c.IssueNumber, c.CommentID, ts(&c.CommentedAt))
	return err
}

func (s *Store) OurComments(repoID int64) ([]OurComment, error) {
	rows, err := s.db.Query(`SELECT repo_id, issue_number, comment_id, commented_at
		FROM our_comments WHERE repo_id = ?`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OurComment
	for rows.Next() {
		var c OurComment
		var at nullTime
		if err := rows.Scan(&c.RepoID, &c.IssueNumber, &c.CommentID, &at); err != nil {
			return nil, err
		}
		c.CommentedAt = at.t
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) RemoveOurComment(repoID int64, issueNumber int) error {
	_, err := s.db.Exec(`DELETE FROM our_comments WHERE repo_id = ? AND issue_number = ?`, repoID, issueNumber)
	return err
}

// CommentReply is someone replying to our comment on an issue.
type CommentReply struct {
	Repo              string
	IssueNumber       int
	CommentID         int64
	Author            string
	AuthorAssociation string
	Body              string
	URL               string
	At                time.Time
}

// Report types are the read model shared by the snapshot writer and the dashboard.

type RepoReport struct {
	Repo
	OpenIssuesTotal      int
	OpenIssuesGFI        int
	OpenIssuesUnassigned int
	Watch                []WatchReport
	DeniedPRs            []DeniedPR
	DeniedPRsTotal       int
	// For the repository's tabs on the dashboard: its newest open issues and its latest closed
	// pull requests, merged or not. Not part of snapshot.json.
	NewestIssues []RecentIssue
	LatestClosed []ClosedPR
}

// ClosedPR is a pull request that was recently merged or closed.
type ClosedPR struct {
	Number            int
	Title             string
	Merged            bool
	At                time.Time // when it was merged or closed
	AuthorAssociation string
}

type WatchReport struct {
	Number          int
	Title           string
	Status          string
	ClaimDetail     string
	StatusChangedAt *time.Time
}

type DeniedPR struct {
	Number            int
	Title             string
	AuthorAssociation string
	ClosingComment    string
	ReviewVerdict     string
	ClosedAt          *time.Time
}

// outsideAssociations excludes the maintainers' own PRs, which say nothing about how
// outside contributions are received.
const outsideAssociations = `('CONTRIBUTOR','FIRST_TIME_CONTRIBUTOR','FIRST_TIMER','NONE','MANNEQUIN')`

func (s *Store) Report(deniedLimit int) ([]RepoReport, error) {
	repos, err := s.Repos()
	if err != nil {
		return nil, err
	}
	out := make([]RepoReport, 0, len(repos))
	for _, r := range repos {
		rr := RepoReport{Repo: r}
		err := s.db.QueryRow(openCountsSQL, r.ID).
			Scan(&rr.OpenIssuesTotal, &rr.OpenIssuesGFI, &rr.OpenIssuesUnassigned)
		if err != nil {
			return nil, err
		}
		if rr.Watch, err = s.watchReport(r.ID); err != nil {
			return nil, err
		}
		if rr.DeniedPRs, rr.DeniedPRsTotal, err = s.deniedPRs(r.ID, deniedLimit); err != nil {
			return nil, err
		}
		if rr.NewestIssues, err = s.newestIssues(r, 8); err != nil {
			return nil, err
		}
		if rr.LatestClosed, err = s.latestClosed(r.ID, 6); err != nil {
			return nil, err
		}
		out = append(out, rr)
	}
	return out, nil
}

func (s *Store) watchReport(repoID int64) ([]WatchReport, error) {
	rows, err := s.db.Query(`SELECT w.issue_number, COALESCE(i.title, ''), COALESCE(w.status, 'open'),
			COALESCE(i.claim_detail, ''), w.status_changed_at
		FROM watch_list w LEFT JOIN issues i ON i.repo_id = w.repo_id AND i.number = w.issue_number
		WHERE w.repo_id = ? ORDER BY w.issue_number`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WatchReport
	for rows.Next() {
		var w WatchReport
		var sc nullTime
		if err := rows.Scan(&w.Number, &w.Title, &w.Status, &w.ClaimDetail, &sc); err != nil {
			return nil, err
		}
		w.StatusChangedAt = sc.ptr()
		out = append(out, w)
	}
	return out, rows.Err()
}

// mergedByHand matches a maintainer saying the PR's change landed outside GitHub's merge
// button, which leaves the PR closed and unmerged. Deliberately narrow: a real rejection must
// never be hidden, so only explicit wording counts.
var mergedByHand = regexp.MustCompile(`(?i)\b(merged|landed|applied)\s+(it\s+|this\s+)?(manually|by hand|locally)\b|\b(merged|landed|applied|cherry[- ]?picked)\s+(it\s+|this\s+)?(as|in|via)\s+(commit\s+)?[0-9a-f]{7,40}\b`)

// automatedMerge matches a merge bot announcing that it is landing the change itself. A project
// whose bot rebases and pushes leaves the pull request closed and unmerged, exactly as a rejection
// does, so without this every one of those reads as a denial.
//
// Anchored to the start of a line, with an optional heading marker, because that is how a bot
// announces and not how anyone writes prose: neither "Once the merge started failing we reverted"
// nor "we are not starting merge work on this yet" may match. The same bot's "## Merge failed" — a
// merge that did not happen, on a pull request that really is closed unmerged — stays in the denied
// list where it belongs, because neither alternative here matches it.
//
// Two wordings, one project: a heading for an ordinary merge, and a plain line for a change landing
// as one commit of a stack. The first shipped alone and the next morning's sweep found the second,
// 31 rows of it. That is the argument for not settling here: a filter built by reading prose is only
// ever as complete as the last sentence someone's bot was taught to write. The durable fix is to
// check whether the change landed.
var automatedMerge = regexp.MustCompile(`(?im)^[ \t]*#{0,6}[ \t]*(merge started|starting merge)\b`)

// MergedElsewhere reports whether a closing comment says the change landed outside GitHub's merge
// button, which leaves the pull request closed and unmerged and makes it look like a rejection.
func MergedElsewhere(closingComment string) bool {
	return mergedByHand.MatchString(closingComment) || automatedMerge.MatchString(closingComment)
}

// deniedPRs returns the most recent denied outside PRs (up to limit) and the total count,
// leaving out PRs whose closing comment says they were merged by hand.
func (s *Store) deniedPRs(repoID int64, limit int) ([]DeniedPR, int, error) {
	rows, err := s.db.Query(deniedPRsSQL, repoID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []DeniedPR
	total := 0
	for rows.Next() {
		var d DeniedPR
		var ca nullTime
		if err := rows.Scan(&d.Number, &d.Title, &d.AuthorAssociation, &d.ClosingComment, &d.ReviewVerdict, &ca); err != nil {
			return nil, 0, err
		}
		if MergedElsewhere(d.ClosingComment) {
			continue
		}
		total++
		if len(out) < limit {
			d.ClosedAt = ca.ptr()
			out = append(out, d)
		}
	}
	return out, total, rows.Err()
}

// HealthLabel is the uppercase health in the snapshot and dashboard. A repo never polled successfully is
// UNKNOWN rather than defaulting to ACTIVE.
func HealthLabel(r Repo) string {
	if r.LastPoll == nil {
		return "UNKNOWN"
	}
	return strings.ToUpper(r.Status)
}

type CrossReference struct {
	OurRepo   string
	OurNumber int
	RefRepo   string
	RefNumber int
	RefTitle  string
	RefAuthor string
	RefURL    string
	RefState  string
	RefAt     time.Time
	SeenAt    time.Time
}

func (s *Store) UpsertCrossReference(cr CrossReference) error {
	_, err := s.db.Exec(`INSERT INTO cross_references
		(our_repo, our_number, ref_repo, ref_number, ref_title, ref_author, ref_url, ref_state, ref_at, seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(our_repo, our_number, ref_repo, ref_number) DO UPDATE SET
			ref_title = excluded.ref_title,
			ref_author = excluded.ref_author,
			ref_url = excluded.ref_url,
			ref_state = excluded.ref_state`,
		strings.ToLower(cr.OurRepo), cr.OurNumber,
		strings.ToLower(cr.RefRepo), cr.RefNumber,
		nullStr(cr.RefTitle), nullStr(cr.RefAuthor), nullStr(cr.RefURL), nullStr(cr.RefState),
		ts(&cr.RefAt), ts(&cr.SeenAt))
	return err
}

func (s *Store) CrossReferences() ([]CrossReference, error) {
	rows, err := s.db.Query(`SELECT our_repo, our_number, ref_repo, ref_number,
		COALESCE(ref_title,''), COALESCE(ref_author,''), COALESCE(ref_url,''), COALESCE(ref_state,''),
		ref_at, seen_at FROM cross_references ORDER BY ref_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CrossReference
	for rows.Next() {
		var cr CrossReference
		var refAt, seenAt nullTime
		if err := rows.Scan(&cr.OurRepo, &cr.OurNumber, &cr.RefRepo, &cr.RefNumber,
			&cr.RefTitle, &cr.RefAuthor, &cr.RefURL, &cr.RefState, &refAt, &seenAt); err != nil {
			return nil, err
		}
		cr.RefAt, cr.SeenAt = refAt.t, seenAt.t
		out = append(out, cr)
	}
	return out, rows.Err()
}

func (s *Store) CrossReferencesForPR(repo string, number int) ([]CrossReference, error) {
	rows, err := s.db.Query(`SELECT our_repo, our_number, ref_repo, ref_number,
		COALESCE(ref_title,''), COALESCE(ref_author,''), COALESCE(ref_url,''), COALESCE(ref_state,''),
		ref_at, seen_at FROM cross_references
		WHERE our_repo = ? AND our_number = ? ORDER BY ref_at DESC`,
		strings.ToLower(repo), number)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CrossReference
	for rows.Next() {
		var cr CrossReference
		var refAt, seenAt nullTime
		if err := rows.Scan(&cr.OurRepo, &cr.OurNumber, &cr.RefRepo, &cr.RefNumber,
			&cr.RefTitle, &cr.RefAuthor, &cr.RefURL, &cr.RefState, &refAt, &seenAt); err != nil {
			return nil, err
		}
		cr.RefAt, cr.SeenAt = refAt.t, seenAt.t
		out = append(out, cr)
	}
	return out, rows.Err()
}

func WatchLabel(status string) string {
	switch status {
	case "claimed":
		return "CLAIMED"
	case "closed_fixed":
		return "CLOSED_FIXED"
	case "closed_wont":
		return "CLOSED_WONT"
	default:
		return "STILL_OPEN"
	}
}

const timeFormat = time.RFC3339

func ts(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return t.UTC().Format(timeFormat)
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// nullTime accepts both the time.Time the driver produces for DATETIME columns and raw text.
type nullTime struct {
	t     time.Time
	valid bool
}

func (n *nullTime) Scan(v any) error {
	switch x := v.(type) {
	case nil:
		n.valid = false
	case time.Time:
		n.t, n.valid = x.UTC(), true
	case string:
		return n.parse(x)
	case []byte:
		return n.parse(string(x))
	default:
		return fmt.Errorf("nullTime: unsupported type %T", v)
	}
	return nil
}

func (n *nullTime) parse(s string) error {
	s = strings.TrimSpace(s)
	if s == "" {
		n.valid = false
		return nil
	}
	for _, f := range []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
		if t, err := time.Parse(f, s); err == nil {
			n.t, n.valid = t.UTC(), true
			return nil
		}
	}
	return fmt.Errorf("nullTime: cannot parse %q", s)
}

func (n nullTime) ptr() *time.Time {
	if !n.valid {
		return nil
	}
	t := n.t
	return &t
}
