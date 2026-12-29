package store

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Each read a page makes on every load finds its rows by an index, in order: it neither goes through
// a table nor sorts one.
func TestThePagesReadsUseTheirIndex(t *testing.T) {
	s := openTemp(t)
	for sql, want := range map[string]string{
		openCountsSQL: "COVERING INDEX issues_by_repo", newestIssuesSQL: "INDEX issues_by_repo", deniedPRsSQL: "COVERING INDEX pulls_denied",
		latestClosedSQL: "INDEX pulls_by_end", recentIssuesSQL: "INDEX issues_by_created", topIssuesSQL: "INDEX issues_by_updated",
		countIssuesSQL: "INDEX issues_by_updated", pageIssuesSQL: "INDEX issues_by_updated",
	} {
		args := make([]any, strings.Count(sql, "?"))
		for i := range args {
			args[i] = 1
		}
		rows, err := s.db.Query("EXPLAIN QUERY PLAN "+sql, args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, x int
			var step string
			if err := rows.Scan(&id, &parent, &x, &step); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, step)
		}
		rows.Close()
		steps := strings.Join(plan, " ; ") + " "
		if !strings.Contains(steps, want+" ") || strings.Contains(steps, "TEMP B-TREE") {
			t.Errorf("%.70s\nplan: %s\nwant %s and no sorting", sql, steps, want)
		}
	}
}

var pageIndexes = []string{"issues_by_repo", "issues_by_created", "issues_by_updated", "pulls_denied", "pulls_by_end"}

// Rows with the same time come with the higher number first, however they were stored, and the first
// ones are the ones a limit keeps.
func TestTheSameTimeGoesByNumber(t *testing.T) {
	s := openTemp(t)
	id, err := s.UpsertRepo("o", "r", "https://github.com/o/r")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)
	if err := s.SetRepoPoll(id, at, &at, "active"); err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{3, 11, 7, 5, 9, 2, 8, 10, 4, 6} {
		if err := s.UpsertIssue(Issue{RepoID: id, Number: n, Title: "i", State: "open", Labels: `[]`, Assignees: `[]`, CreatedAt: &at, UpdatedAt: &at}); err != nil {
			t.Fatal(err)
		}
		if err := s.UpsertPR(PullRequest{RepoID: id, Number: 100 + n, Title: "p", State: "closed", ClosedAt: &at, AuthorAssociation: "NONE"}); err != nil {
			t.Fatal(err)
		}
	}
	numbers := func(is []RecentIssue) (out []int) {
		for _, i := range is {
			out = append(out, i.Number)
		}
		return out
	}
	all := []int{11, 10, 9, 8, 7, 6, 5, 4, 3, 2}
	// An index hands out equal times in its own order, which hides a query that forgets to ask for
	// one. So the same again without them.
	for _, when := range []string{"with the indexes", "without them"} {
		if when == "without them" {
			for _, name := range pageIndexes {
				if _, err := s.db.Exec(`DROP INDEX ` + name); err != nil {
					t.Fatal(err)
				}
			}
		}
		rep, err := s.Report(4)
		if err != nil {
			t.Fatal(err)
		}
		var denied, closed []int
		for _, d := range rep[0].DeniedPRs {
			denied = append(denied, d.Number)
		}
		for _, c := range rep[0].LatestClosed {
			closed = append(closed, c.Number)
		}
		recent, _ := s.RecentIssues(at)
		top, _ := s.TopOpenIssues(3)
		page, total, _ := s.PageOpenIssues(at, 2, 3)
		found, _, _ := s.SearchOpenIssues(at, "i", 0, 3)
		for _, c := range []struct {
			name      string
			got, want []int
		}{
			{"newest issues", numbers(rep[0].NewestIssues), all[:8]}, {"denied", denied, []int{111, 110, 109, 108}},
			{"latest closed", closed, []int{111, 110, 109, 108, 107, 106}}, {"recent", numbers(recent), all}, {"top", numbers(top), all[:3]},
			{"second page", numbers(page), all[2:5]}, {"search", numbers(found), all[:3]},
		} {
			if !slices.Equal(c.got, c.want) {
				t.Errorf("%s, %s: %v, want %v", when, c.name, c.got, c.want)
			}
		}
		if total != 10 || rep[0].OpenIssuesTotal != 10 || rep[0].DeniedPRsTotal != 10 {
			t.Errorf("%s: totals %d, %d, %d; want 10", when, total, rep[0].OpenIssuesTotal, rep[0].DeniedPRsTotal)
		}
	}
}

// A database of the version before gets the indexes when it is opened.
func TestAnOlderDatabaseGainsTheIndexes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v7.db")
	count := func(s *Store) (n int) {
		t.Helper()
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND sql IS NOT NULL`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	want := count(s)
	for _, name := range pageIndexes {
		if _, err := s.db.Exec(`DROP INDEX ` + name); err != nil {
			t.Fatal(err)
		}
	}
	s.db.Exec(`PRAGMA user_version = 7`)
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := count(s); got != want || want < 5 {
		t.Errorf("%d indexes after opening it, want %d", got, want)
	}
}
