package dashboard

import (
	"net"
	"net/http"
	"strings"
)

// OnlyLocal serves next only to requests made to the dashboard's own address: 127.0.0.1, localhost
// or [::1], with the port of listening, or the very address it listens on. The dashboard has no
// other name, so a request that uses one was not meant for it.
func OnlyLocal(listening net.Addr, next http.Handler) http.Handler {
	_, port, err := net.SplitHostPort(listening.String())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err != nil || r.Host != listening.String() && !localHost(r.Host, port) {
			http.Error(w, "HelloGitty answers only at its local address, such as http://localhost:"+port, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// localHost reports whether host, as a request names it, is this machine's with port.
func localHost(host, port string) bool {
	if port == "80" && !strings.Contains(strings.TrimPrefix(host, "[::1]"), ":") {
		host += ":80" // a browser leaves out the usual port
	}
	switch strings.ToLower(host) {
	case "127.0.0.1:" + port, "localhost:" + port, "[::1]:" + port:
		return true
	}
	return false
}
