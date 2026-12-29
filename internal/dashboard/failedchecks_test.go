package dashboard

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/FawwazLawal/hellogitty/web"
)

// Each failed check says why in plain words and gives GitHub's own text beside them, once: the
// repositories, the search for your pull requests and the refresh of your work.
func TestFailedChecksSayWhy(t *testing.T) {
	const gone, slow, odd = "github: 404 from https://api.github.com/repos/gone/x: Not Found", "context deadline exceeded", "something nobody has words for"
	const refused = "github: 403 from https://api.github.com/repos/fork/x: Resource not accessible"
	h := handler(fakeSource{pipe: pipeFixture(t), workErr: slow,
		tel: Telemetry{Errors: map[string]string{"gone/x": gone, "fork/x": refused, "odd/y": odd}, PRError: slow}})
	h.AlertCheckFailedTemplate, h.AlertDataStaleTemplate = web.AlertCheckFailed, web.AlertDataStale
	want := []AlertFailedRepo{
		{"fork/x", "https://github.com/fork/x", "GitHub refused access with this token.", refused},
		{"gone/x", "https://github.com/gone/x", "GitHub can't find it (renamed, deleted, or private?).", gone},
		{"odd/y", "https://github.com/odd/y", odd, ""},
		{"PR search", "", "GitHub took too long to answer.", slow},
		{"your work", "", "GitHub took too long to answer.", slow},
	}
	code, body := get(t, h, "/app/api/alerts.json")
	var doc struct {
		Checks struct {
			Failed []AlertFailedRepo `json:"failed"`
		} `json:"checks"`
		Poll struct {
			Failed []AlertFailedRepo `json:"failedRepos"`
		} `json:"poll"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil || code != http.StatusOK {
		t.Fatalf("status %d, %v", code, err)
	}
	// The data lists the failures twice, for two pages.
	for page, got := range map[string][]AlertFailedRepo{"failed checks": doc.Checks.Failed, "old data": doc.Poll.Failed} {
		if !slices.Equal(got, want) {
			t.Errorf("for the page about %s:\ngot  %+v\nwant %+v", page, got, want)
		}
	}
	if n := strings.Count(body, `"errorRaw"`); n != 2*len(want) {
		t.Errorf("errorRaw is there %d times; want it on each of the %d rows, empty or not", n, 2*len(want))
	}

	// The older pages show the same, to their end.
	for path, last := range map[string]string{"/alerts/check-failed": "HelloGitty tries again on the next check", "/alerts/data-stale": "</html>"} {
		_, page := get(t, h, path)
		for _, w := range []string{"GitHub took too long to answer.", "renamed, deleted, or private?", odd, last} {
			if !strings.Contains(page, w) {
				t.Errorf("%s does not say %q", path, w)
			}
		}
	}
	if _, page := get(t, h, "/alerts/check-failed"); !strings.Contains(page, "("+gone+")") || strings.Contains(page, "("+odd+")") {
		t.Error("the page about failed checks: want GitHub's own text once, beside the plain words")
	}
	const note = "The text in brackets may name private repositories. Read it before you share it."
	_, page := get(t, h, "/alerts/check-failed")
	if !strings.Contains(page, `<a href="https://github.com/gone/x"`) || strings.Contains(page, "PR search</a>") || strings.Contains(page, "your work</a>") {
		t.Error("the page about failed checks: want a link for each repository, to its own page, and none for the rest")
	}
	if strings.Count(page, note) != 1 {
		t.Error("GitHub's own text is there without the note about private repositories")
	}
	h.Source = fakeSource{pipe: pipeFixture(t), tel: Telemetry{Errors: map[string]string{"odd/y": odd}}}
	if _, page := get(t, h, "/alerts/check-failed"); strings.Contains(page, note) || !strings.Contains(page, odd) {
		t.Error("nothing is in brackets; want no note about it")
	}
}
