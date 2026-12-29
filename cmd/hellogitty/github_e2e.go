//go:build e2e

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"

	"github.com/FawwazLawal/hellogitty/internal/config"
	"github.com/FawwazLawal/hellogitty/internal/github"
	"github.com/FawwazLawal/hellogitty/internal/security"
)

// This file is only in the build the browser tests drive (go build -tags e2e). That build talks to
// a made-up GitHub on this machine, never to the real one, and never reads GITHUB_TOKEN. No release
// is built with the tag.

const (
	buildNote = " [browser test build: made-up data]"

	apiEnv    = "HELLOGITTY_GITHUB_API"
	fakeToken = "not-a-token"
	// The data folder must hold this file, so made-up data can't land in a real store.
	markerFile = ".hellogitty-e2e"
)

func githubClient(cfg *config.Config) (*github.Client, error) {
	base, err := testAPI(os.Getenv(apiEnv))
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(cfg.Path(markerFile)); err != nil {
		return nil, fmt.Errorf("%s has no %s file; this build runs only in a folder made for the tests", cfg.Dir, markerFile)
	}
	gh := github.New(fakeToken)
	gh.BaseURL = base.String()
	gh.HTTP.Transport = onlyTo(base.Host) // the client's own checks stay
	security.UseTestServer(base.String()+"/nvd", &http.Client{Transport: onlyTo(base.Host)})
	log.Printf("browser test build: made-up GitHub at %s, GITHUB_TOKEN is not read", base)
	return gh, nil
}

// testAPI accepts http://127.0.0.1:port and http://[::1]:port, and nothing else.
func testAPI(raw string) (*url.URL, error) {
	bad := func(why string) (*url.URL, error) {
		return nil, fmt.Errorf("%s must be http://127.0.0.1:<port> or http://[::1]:<port>: %s", apiEnv, why)
	}
	if raw == "" {
		return bad("it is not set")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return bad("it is not an address")
	}
	if u.Scheme != "http" || u.Opaque != "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return bad("it has another scheme, a user, a path or a query")
	}
	if h := u.Hostname(); h != "127.0.0.1" && h != "::1" {
		return bad("the host is not this machine")
	}
	if p, err := strconv.Atoi(u.Port()); err != nil || p < 1 || p > 65535 {
		return bad("it has no port")
	}
	return u, nil
}

// onlyTo is a transport that connects to one address and refuses every other, redirects and
// next-page addresses included. It ignores proxy settings.
func onlyTo(addr string) *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, network, to string) (net.Conn, error) {
		if to != addr {
			log.Printf("browser test build: REFUSED a connection to %s", to)
			return nil, errors.New("refused: not the made-up GitHub")
		}
		return (&net.Dialer{}).DialContext(ctx, network, to)
	}}
}
