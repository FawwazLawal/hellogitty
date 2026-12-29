package dashboard

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/work"
)

// The answer names each list the board read only the start of, and how much of it. That is a limit of
// the board, not a fault, so the check stays green; with nothing left out nothing is said.
func TestHealthNamesTheListsReadInPart(t *testing.T) {
	now := time.Date(2026, 11, 4, 1, 0, 0, 0, time.UTC)
	st := work.RefreshState{LastComplete: now, Cut: []work.Cut{{Search: "prsOpen", Read: 200, Of: 230}, {Search: "incoming", Read: 30, Of: 31}}}
	code, w, body := workHealthOf(t, now, time.Hour, false, st)
	plain := strings.NewReplacer(" ", "", "\n", "").Replace(body)
	if !strings.Contains(plain, `"status":"ok"`) || w.Partial || w.Overdue || w.Stale || w.Errors != 0 || w.Missing != nil {
		t.Errorf("a list read in part changes the rest of the answer: %s", body)
	}
	if code != http.StatusOK || !strings.Contains(plain, `"cut":[{"search":"prsOpen","read":200,"of":230},{"search":"incoming","read":30,"of":31}]`) {
		t.Errorf("%d, %s; want 200, with both lists, what was read and what there is", code, body)
	}
	st.Cut = nil
	if _, _, body := workHealthOf(t, now, time.Hour, false, st); strings.Contains(body, `"cut"`) {
		t.Errorf("nothing was left out, and the answer says %s", body)
	}
}
