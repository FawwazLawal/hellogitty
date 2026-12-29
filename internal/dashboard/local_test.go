package dashboard

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakeAddr string

func (fakeAddr) Network() string  { return "tcp" }
func (a fakeAddr) String() string { return string(a) }

func TestLocalHosts(t *testing.T) {
	for _, c := range []struct {
		host, listening string
		ok              bool
	}{
		{"127.0.0.1:7340", "127.0.0.1:7340", true},
		{"localhost:7340", "127.0.0.1:7340", true},
		{"LOCALHOST:7340", "[::1]:7340", true},
		{"[::1]:7340", "[::1]:7340", true},
		{"127.0.0.2:7340", "127.0.0.2:7340", true},
		{"127.0.0.2:7340", "127.0.0.1:7340", false},
		{"example.com:7340", "127.0.0.1:7340", false},
		{"localhost.example.com:7340", "127.0.0.1:7340", false},
		{"127.0.0.1.example.com:7340", "127.0.0.1:7340", false},
		{"localhost.:7340", "127.0.0.1:7340", false},
		{"me@localhost:7340", "127.0.0.1:7340", false},
		{"0.0.0.0:7340", "127.0.0.1:7340", false},
		{"localhost:7341", "127.0.0.1:7340", false},
		{"localhost", "127.0.0.1:7340", false},
		{"", "127.0.0.1:7340", false},
		{"localhost", "127.0.0.1:80", true},
		{"[::1]", "127.0.0.1:80", true},
		{"example.com", "127.0.0.1:80", false},
	} {
		served := false
		h := OnlyLocal(fakeAddr(c.listening), http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served = true }))
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodOptions} {
			served = false
			r := httptest.NewRequest(method, "/health", nil)
			r.Host = c.host
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if served != c.ok || (w.Code == http.StatusForbidden) == c.ok {
				t.Errorf("%s as %q on %s: served %v, status %d; want served %v", method, c.host, c.listening, served, w.Code, c.ok)
			}
		}
	}
}

// Over a real connection: this machine's three names are served, and any other gets one line, on
// every route.
func TestAnotherNameGetsNothing(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: OnlyLocal(ln.Addr(), handler(fakeSource{pipe: pipeFixture(t)}))}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	ask := func(method, path, host string) (int, string) {
		t.Helper()
		r, err := http.NewRequest(method, "http://"+ln.Addr().String()+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Host = host
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	for _, host := range []string{"127.0.0.1:" + port, "localhost:" + port, "[::1]:" + port} {
		if code, body := ask(http.MethodGet, "/health", host); code == http.StatusForbidden || !json.Valid([]byte(body)) {
			t.Errorf("as %s: status %d, %.80q; want the answer", host, code, body)
		}
	}
	for _, path := range []string{"/", "/health", "/snapshot.json", "/feed.json", "/app/", "/app/api/dashboard.json", "/no/such/page"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			if code, body := ask(method, path, "example.com:"+port); code != http.StatusForbidden || len(body) > 200 {
				t.Errorf("%s %s under another name: status %d, %d bytes; want 403 and one line", method, path, code, len(body))
			}
		}
	}
}
