package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/work"
)

// answer is the JSON document one of the handler's API functions writes.
func answer(t *testing.T, serve http.HandlerFunc) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	serve(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("GET = %d, %v: %s", rec.Code, err, rec.Body.String())
	}
	return doc
}

// Your work says when it was last fetched, as an instant in UTC: the time of
// the list that is shown, also when the refresh after it failed. With no list
// yet, or one with no time on it, the field is left out, so the page has
// nothing to guess from.
func TestYourWorkSaysWhenItWasFetched(t *testing.T) {
	at := time.Date(2026, 12, 28, 12, 48, 7, 0, time.FixedZone("MST", -7*60*60))
	for _, c := range []struct {
		name  string
		board *work.Board
		err   string
		want  any
	}{
		{"a list", &work.Board{Login: "me", FetchedAt: at}, "", "2026-12-28T19:48:07Z"},
		{"an older list, kept after a failure", &work.Board{Login: "me", FetchedAt: at}, "GitHub said no", "2026-12-28T19:48:07Z"},
		{"a list with no time", &work.Board{Login: "me"}, "", nil},
		{"no list yet", nil, "", nil},
	} {
		h := handler(fakeSource{board: c.board, workErr: c.err})
		w, _ := answer(t, h.serveDashboardAPI)["work"].(map[string]any)
		if got, there := w["refreshedAt"]; got != c.want || there != (c.want != nil) {
			t.Errorf("%s: refreshedAt is %v (there: %v); want %v", c.name, got, there, c.want)
		}
	}
}

// The settings say whether the running build's codename has graduated, from
// the same place as the page's own label. The codename itself is in the
// version, and nowhere else.
func TestSettingsSayWhetherTheCodenameIsABaby(t *testing.T) {
	for _, baby := range []bool{true, false} {
		h := handler(fakeSource{})
		h.Baby = baby
		doc := answer(t, h.serveSettingsAPI)
		if doc["baby"] != baby || doc["version"] != h.Version {
			t.Errorf("a build with baby %v: the settings say %v, %v", baby, doc["version"], doc["baby"])
		}
		if name, there := doc["codename"]; there {
			t.Errorf("the settings have a codename of their own, %q, which nothing fills", name)
		}
	}
}
