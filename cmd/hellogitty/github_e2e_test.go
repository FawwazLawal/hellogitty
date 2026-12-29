//go:build e2e

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FawwazLawal/hellogitty/internal/config"
	"github.com/FawwazLawal/hellogitty/internal/security"
)

func TestTestAPIAcceptsOnlyThisMachine(t *testing.T) {
	for _, ok := range []string{"http://127.0.0.1:18931", "http://[::1]:80"} {
		if _, err := testAPI(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"", "127.0.0.1:80", "https://127.0.0.1:80", "http://127.0.0.1", "http://127.0.0.1:0", "http://localhost:80",
		"http://0.0.0.0:80", "http://127.0.0.1.example.com:80", "http://user@127.0.0.1:80", "http://127.0.0.1@example.com:80",
		"http://127.0.0.1:80/", "http://127.0.0.1:80/x", "http://127.0.0.1:80?x=1", "http://127.0.0.1:80?", "http://127.0.0.1:80#x",
		"https://api.github.com", "http://127.1:80", "http://[::ffff:127.0.0.1]:80",
	} {
		if u, err := testAPI(bad); err == nil {
			t.Errorf("%q accepted as %v", bad, u)
		}
	}
}

func e2eConfig(t *testing.T, marker bool) *config.Config {
	t.Helper()
	dir := t.TempDir()
	if marker {
		if err := os.WriteFile(filepath.Join(dir, markerFile), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &config.Config{Dir: dir}
}

func TestTestBuildNeverSendsTheRealToken(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "looks-like-a-real-token")
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("Authorization"))
		w.Write([]byte(`{"full_name":"a/b"}`))
	}))
	defer srv.Close()
	t.Setenv(apiEnv, srv.URL)
	gh, err := githubClient(e2eConfig(t, true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gh.Repo(context.Background(), "a", "b"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "Bearer "+fakeToken {
		t.Fatalf("Authorization sent: %q", got)
	}
}

func TestTestBuildNeedsAMarkedFolder(t *testing.T) {
	t.Setenv(apiEnv, "http://127.0.0.1:1")
	if _, err := githubClient(e2eConfig(t, false)); err == nil || !strings.Contains(err.Error(), markerFile) {
		t.Fatalf("a folder without the marker: err %v", err)
	}
}

// A next-page address and a redirect may name any host; neither may be reached.
func TestTestBuildRefusesOtherHosts(t *testing.T) {
	reached := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { reached = true; w.Write([]byte(`[]`)) }))
	defer other.Close()
	for _, how := range []string{"link", "redirect"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if how == "redirect" {
				http.Redirect(w, r, other.URL+"/x", http.StatusFound)
				return
			}
			w.Header().Set("Link", "<"+other.URL+`/x>; rel="next"`)
			w.Write([]byte(`[]`))
		}))
		t.Setenv(apiEnv, srv.URL)
		gh, err := githubClient(e2eConfig(t, true))
		if err != nil {
			t.Fatal(err)
		}
		// The client tries a failed connection again after a pause; the first refusal is enough.
		ctx, cancel := context.WithTimeout(context.Background(), 500_000_000)
		_, _, err = gh.OpenIssues(ctx, "a", "b", 3)
		cancel()
		srv.Close()
		if err == nil || reached {
			t.Errorf("%s: err %v, other host reached %v", how, err, reached)
		}
	}
}

// The vulnerability lookup has a client of its own, which follows redirects.
func TestTestBuildKeepsTheVulnerabilityLookupHere(t *testing.T) {
	reached, asked := false, false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.Write([]byte(`{"vulnerabilities":[]}`))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path == "/nvd"
		http.Redirect(w, r, other.URL+"/x", http.StatusFound)
	}))
	defer srv.Close()
	t.Setenv(apiEnv, srv.URL)
	if _, err := githubClient(e2eConfig(t, true)); err != nil {
		t.Fatal(err)
	}
	c := security.NewCache(0)
	c.Refresh()
	if !asked || reached || c.Get().Error == "" {
		t.Fatalf("the made-up server asked %v, the other host reached %v, error %q", asked, reached, c.Get().Error)
	}
}

// The client also checks addresses itself, so its connections are tried here directly.
func TestTestBuildConnectsToOneAddress(t *testing.T) {
	here := httptest.NewServer(http.NotFoundHandler())
	defer here.Close()
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	t.Setenv(apiEnv, here.URL)
	gh, err := githubClient(e2eConfig(t, true))
	if err != nil {
		t.Fatal(err)
	}
	dial := gh.HTTP.Transport.(*http.Transport).DialContext
	c, err := dial(context.Background(), "tcp", here.Listener.Addr().String())
	if err != nil {
		t.Fatalf("its own address: %v", err)
	}
	c.Close()
	if c, err := dial(context.Background(), "tcp", other.Listener.Addr().String()); err == nil {
		c.Close()
		t.Fatal("another address was connected to")
	}
}
