package github

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// noSleep makes c wait for nothing and returns the waits it asked for.
func noSleep(c *Client) *[]time.Duration {
	var slept []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	return &slept
}

// answers gives one result per request, then keeps giving the last.
type answers struct {
	errs  []error
	asked int
}

func (a *answers) RoundTrip(r *http.Request) (*http.Response, error) {
	err := a.errs[min(a.asked, len(a.errs)-1)]
	a.asked++
	if err != nil {
		return nil, err
	}
	w := httptest.NewRecorder()
	w.WriteString(`{"login":"me"}`)
	return w.Result(), nil
}

// A port nobody listens on fails at once, not after the waits of every attempt.
func TestARefusedConnectionFailsAtOnce(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := New("t")
	c.BaseURL = "http://" + ln.Addr().String()
	ln.Close()
	began := time.Now()
	_, err = c.AuthenticatedUser(context.Background())
	if took := time.Since(began); !errors.Is(err, syscall.ECONNREFUSED) || took > 500*time.Millisecond || c.Requests() != 1 {
		t.Errorf("%v after %v and %d requests; want refused at once", err, took, c.Requests())
	}
}

// With no way to the server one more attempt is made, after a second: a computer that has just
// woken gets there then. What may pass by itself is tried as often as before.
func TestWhichFailuresAreTriedAgain(t *testing.T) {
	op := func(e error) error { return &net.OpError{Op: "dial", Net: "tcp", Err: e} }
	notFound := op(&net.DNSError{Err: "no such host", IsNotFound: true})
	all := []time.Duration{backoff(1), backoff(2), backoff(3)}
	for _, tc := range []struct {
		name  string
		errs  []error
		slept []time.Duration
		ok    bool
	}{
		{"the name is not found", []error{notFound}, []time.Duration{time.Second}, false},
		{"found at the second attempt", []error{notFound, nil}, []time.Duration{time.Second}, true},
		{"no route to the network", []error{op(syscall.ENETUNREACH)}, []time.Duration{time.Second}, false},
		{"no route to the host", []error{op(syscall.EHOSTUNREACH)}, []time.Duration{time.Second}, false},
		{"the network is down", []error{op(syscall.ENETDOWN)}, []time.Duration{time.Second}, false},
		{"no address to go out from", []error{op(syscall.EADDRNOTAVAIL)}, []time.Duration{time.Second}, false},
		{"refused", []error{op(syscall.ECONNREFUSED)}, nil, false},
		{"the name server did not answer", []error{op(&net.DNSError{Err: "server misbehaving", IsTemporary: true})}, all, false},
		{"cut off", []error{op(syscall.ECONNRESET)}, all, false},
		{"cut off once", []error{op(syscall.ECONNRESET), nil}, all[:1], true},
		{"timed out", []error{timeoutErr{}}, all, false},
	} {
		c := New("t")
		slept, tr := noSleep(c), &answers{errs: tc.errs}
		c.HTTP.Transport = tr
		_, err := c.AuthenticatedUser(context.Background())
		if (err == nil) != tc.ok || !slices.Equal(*slept, tc.slept) || tr.asked != len(tc.slept)+1 {
			t.Errorf("%s: %v, waited %v, %d requests; want ok %v, waits %v", tc.name, err, *slept, tr.asked, tc.ok, tc.slept)
		}
	}
}

// An answer cannot send the client to another server: not with the address of a next page, and not
// with a redirect. On its own server both are followed.
func TestAnotherServerIsNotAsked(t *testing.T) {
	asked := 0
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { asked++; fmt.Fprint(w, `[]`) }))
	defer other.Close()
	for _, way := range []string{"next page", "redirect"} {
		for _, leaves := range []bool{true, false} {
			second := 0
			var srv *httptest.Server
			srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				to := srv.URL + "/second"
				if leaves {
					to = other.URL + "/second"
				}
				switch {
				case r.URL.Path == "/second":
					second++
				case way == "redirect":
					http.Redirect(w, r, to, http.StatusMovedPermanently)
					return
				default:
					w.Header().Set("Link", "<"+to+`>; rel="next"`)
				}
				fmt.Fprint(w, `[]`)
			}))
			c := New("t")
			slept := noSleep(c)
			c.BaseURL = srv.URL
			_, err := c.IssueComments(context.Background(), "o", "r", 1, nil)
			srv.Close()
			if leaves && (!errors.Is(err, errOtherServer) || strings.Contains(err.Error(), other.URL) || len(*slept) != 0) {
				t.Errorf("%s to another server: %v, waited %v; want it refused at once, without the address", way, err, *slept)
			}
			if !leaves && (err != nil || second != 1) {
				t.Errorf("%s on the same server: %v, asked %d times; want it followed", way, err, second)
			}
		}
	}
	if asked != 0 {
		t.Errorf("the other server got %d requests; want none", asked)
	}
}

func TestSameHost(t *testing.T) {
	const api = "https://api.github.com"
	for u, want := range map[string]bool{
		"https://api.github.com/x?page=2": true, "https://API.github.com/x": true,
		"http://api.github.com/x": false, "https://api.github.com:444/x": false, "https://api.github.com.example.com/x": false,
		"https://example.com/api.github.com": false, "//api.github.com/x": false, "/x": false, "": false, "https://%zz": false,
	} {
		if got := sameHost(u, api); got != want {
			t.Errorf("%q: %v, want %v", u, got, want)
		}
	}
}
