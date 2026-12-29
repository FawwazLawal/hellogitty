package dashboard

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/work"
)

type workHealth struct {
	Stale        bool     `json:"stale"`
	Errors       int      `json:"errors"`
	Partial      bool     `json:"partial"`
	Missing      []string `json:"missing"`
	LastComplete string   `json:"last_complete"`
	Overdue      bool     `json:"partial_overdue"`
	LastError    string   `json:"last_error"`
	LastErrorAt  string   `json:"last_error_at"`
}

// workHealthOf asks /health with a fresh repo poll and current files, so only the work board can
// change the answer.
func workHealthOf(t *testing.T, now time.Time, up time.Duration, partial bool, st work.RefreshState) (int, workHealth, string) {
	t.Helper()
	h := handler(fakeSource{
		tel:         Telemetry{LastPoll: now.Add(-5 * time.Minute)},
		board:       &work.Board{FetchedAt: now.Add(-time.Minute)},
		workPartial: partial,
		workState:   st,
		writes:      []WriteStatus{{Name: "inbox.json", LastAttempt: now, LastSuccess: now, Outcome: "written"}},
	})
	h.Now = func() time.Time { return now }
	h.PollInterval, h.WorkRefresh = time.Hour, 5*time.Minute
	h.StartedAt = now.Add(-up)
	code, body := get(t, h, "/health")
	var resp struct {
		Loops []json.RawMessage `json:"loops"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil || len(resp.Loops) != 2 {
		t.Fatalf("loops: %v; body=%s", err, body)
	}
	var w workHealth
	if err := json.Unmarshal(resp.Loops[1], &w); err != nil {
		t.Fatal(err)
	}
	return code, w, body
}

// A partial board fails the check only when no refresh has been complete for 2.5 intervals
// (12m30s here), or, before the first complete one, when the process has been up that long.
func TestHealthPartialBoard(t *testing.T) {
	now := time.Date(2026, 11, 4, 1, 0, 0, 0, time.UTC)
	const day = 24 * time.Hour
	cases := []struct {
		name     string
		up       time.Duration
		partial  bool
		complete time.Duration // how long ago; 0 is never
		code     int
		overdue  bool
	}{
		{"one search failed just now", day, true, 6 * time.Minute, 200, false},
		{"at the limit", day, true, 12*time.Minute + 30*time.Second, 200, false},
		{"past the limit", day, true, 12*time.Minute + 31*time.Second, 503, true},
		{"never complete, just started", time.Minute, true, 0, 200, false},
		{"never complete, up too long", 13 * time.Minute, true, 0, 503, true},
		{"complete", day, false, time.Minute, 200, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var st work.RefreshState
			if tc.complete > 0 {
				st.LastComplete = now.Add(-tc.complete)
			}
			code, w, body := workHealthOf(t, now, tc.up, tc.partial, st)
			if code != tc.code || w.Overdue != tc.overdue || w.Partial != tc.partial || w.Stale {
				t.Errorf("got %d %+v; want %d, overdue %v; body=%s", code, w, tc.code, tc.overdue, body)
			}
		})
	}
}

// The answer names what is missing, since when, and why, without the raw error's addresses.
func TestHealthSaysWhatIsMissing(t *testing.T) {
	now := time.Date(2026, 11, 4, 1, 0, 0, 0, time.UTC)
	st := work.RefreshState{
		LastComplete: now.Add(-6 * time.Minute), Failures: 2, Missing: []string{"prsOpen"},
		LastError: `github graphql: prsOpen: Post "https://api.example/graphql": context deadline exceeded`, LastErrorAt: now.Add(-time.Minute),
	}
	_, w, body := workHealthOf(t, now, time.Hour, true, st)
	if len(w.Missing) != 1 || w.Missing[0] != "prsOpen" || w.Errors != 2 ||
		w.LastComplete != "2026-11-04T00:54:00Z" || w.LastErrorAt != "2026-11-04T00:59:00Z" || w.LastError != "GitHub took too long to answer." {
		t.Errorf("got %+v", w)
	}
	st.LastError = `read tcp 192.0.2.7:52157->198.51.100.4:443: something new`
	_, w, unknown := workHealthOf(t, now, time.Hour, true, st)
	if !strings.Contains(w.LastError, "the log has the full error") {
		t.Errorf("an error without words for it reads %q", w.LastError)
	}
	for _, raw := range []string{"api.example", "192.0.2.7", "198.51.100.4"} {
		if strings.Contains(body+unknown, raw) {
			t.Errorf("/health repeats %q from the raw error", raw)
		}
	}
	if _, _, body = workHealthOf(t, now, time.Hour, false, work.RefreshState{LastComplete: now}); strings.Contains(body, "missing") || strings.Contains(body, "last_error") || strings.Contains(body, "overdue") {
		t.Errorf("a complete board still names a problem: %s", body)
	}
}
