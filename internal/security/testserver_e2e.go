//go:build e2e

package security

import "net/http"

// UseTestServer sends the vulnerability lookup to a made-up server. Only the browser tests' build
// has it.
func UseTestServer(base string, client *http.Client) { nvdBase, nvdClient = base, client }
