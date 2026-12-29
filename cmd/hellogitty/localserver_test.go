package main

import (
	"net"
	"net/http"
	"testing"
)

// The server the dashboard runs on answers under its local address and no other.
func TestTheServerAnswersLocally(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := localServer(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	for host, want := range map[string]int{"localhost:" + port: http.StatusOK, "example.com:" + port: http.StatusForbidden} {
		r, err := http.NewRequest(http.MethodGet, "http://"+ln.Addr().String()+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Host = host
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("as %s: status %d, want %d", host, resp.StatusCode, want)
		}
	}
	if srv.ReadHeaderTimeout <= 0 {
		t.Error("no limit on reading a request's headers")
	}
}
