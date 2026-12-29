//go:build e2e

// Command fakegithub is the made-up GitHub the browser tests run against. Its data holds, on
// purpose, every state the tests would otherwise skip: more than one page of issues, a repository
// that can't be checked, one with no commits, one with nothing open, and repositories of different
// health. Dates are counted back from the start, so the data never ages.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type obj = map[string]any

const me = "sample-user"

type repo struct {
	issues    int // open issues
	commitAge int // days since the last commit; -1: no commits
	missing   bool
}

var repos = map[string]repo{
	"sample-org/busy":    {issues: 130, commitAge: 0},
	"sample-org/quiet":   {issues: 0, commitAge: 45},
	"sample-org/old":     {issues: 7, commitAge: 200},
	"sample-org/empty":   {issues: 3, commitAge: -1},
	"sample-org/missing": {missing: true},
}

var start = time.Now().UTC().Truncate(time.Second)

func ago(d time.Duration) string { return start.Add(-d).Format(time.RFC3339) }

const day = 24 * time.Hour

func page(r *http.Request) (n, per int) {
	n, _ = strconv.Atoi(r.URL.Query().Get("page"))
	per, _ = strconv.Atoi(r.URL.Query().Get("per_page"))
	return max(n, 1), max(per, 1)
}

func reply(w http.ResponseWriter, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("X-RateLimit-Limit", "5000")
	h.Set("X-RateLimit-Remaining", "4321")
	h.Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Print(err)
	}
}

func issue(name string, n int) obj {
	i := obj{
		"number": n, "title": fmt.Sprintf("Sample issue %d: a test for the list", n), "state": "open", "body": "Made up for the tests.",
		"labels": []obj{{"name": "bug"}}, "assignees": []obj{},
		"created_at": ago(time.Duration(n) * time.Hour), "updated_at": ago(time.Duration(n) * 30 * time.Minute),
		"html_url": fmt.Sprintf("https://github.com/%s/issues/%d", name, n),
	}
	if n%4 == 0 {
		i["labels"] = []obj{{"name": "good first issue"}}
	}
	if n%5 == 0 {
		i["assignees"] = []obj{{"login": "sample-helper", "type": "User"}}
	}
	return i
}

func repoRoute(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/repos/"), "/")
	if len(parts) < 2 {
		http.NotFound(w, r)
		return
	}
	name := parts[0] + "/" + parts[1]
	rp, ok := repos[name]
	if !ok || rp.missing {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"message":"Not Found"}`)
		return
	}
	n, per := page(r)
	switch rest := strings.Join(parts[2:], "/"); {
	case rest == "":
		reply(w, obj{"full_name": name, "archived": false, "private": false})
	case rest == "issues":
		out := []obj{}
		for k := (n-1)*per + 1; k <= min(n*per, rp.issues); k++ {
			out = append(out, issue(name, k))
		}
		if n*per < rp.issues {
			q := r.URL.Query()
			q.Set("page", strconv.Itoa(n+1))
			w.Header().Set("Link", fmt.Sprintf(`<http://%s%s?%s>; rel="next"`, r.Host, r.URL.Path, q.Encode()))
		}
		reply(w, out)
	case rest == "commits":
		if rp.commitAge < 0 {
			reply(w, []obj{})
			return
		}
		reply(w, []obj{{"commit": obj{"committer": obj{"date": ago(time.Duration(rp.commitAge) * day)}}}})
	case rest == "pulls":
		reply(w, pulls(name, r.URL.Query().Get("state")))
	case strings.HasPrefix(rest, "issues/") && len(parts) == 4:
		k, _ := strconv.Atoi(parts[3])
		if k < 1 || k > rp.issues {
			http.NotFound(w, r)
			return
		}
		reply(w, issue(name, k))
	default: // comments, timelines, reviews: nothing has happened
		reply(w, []obj{})
	}
}

type pull struct {
	n                   int
	state, title        string
	opened, closed, mrg time.Duration // before the start; 0: not
}

var mine = []pull{
	{901, "open", "Sample change: waiting for review", 2 * day, 0, 0},
	{902, "open", "Sample change: a second open one", 5 * day, 0, 0},
	{903, "closed", "Sample change: merged yesterday", 6 * day, day, day},
	{904, "closed", "Sample change: merged last week", 12 * day, 7 * day, 7 * day},
	{905, "closed", "Sample change: closed without merging", 9 * day, 3 * day, 0},
}

func when(d time.Duration) any {
	if d == 0 {
		return nil
	}
	return ago(d)
}

func pulls(name, state string) []obj {
	out := []obj{}
	if name != "sample-org/busy" {
		return out
	}
	for _, p := range mine {
		if state == "" || p.state == state {
			out = append(out, obj{
				"number": p.n, "title": p.title, "state": p.state, "body": "", "merged_at": when(p.mrg), "closed_at": when(p.closed),
				"author_association": "CONTRIBUTOR", "user": obj{"login": me, "type": "User"}, "draft": false,
				"html_url": fmt.Sprintf("https://github.com/%s/pull/%d", name, p.n), "created_at": ago(p.opened),
			})
		}
	}
	return out
}

// search answers the REST search: the user's pull requests, or a count of a repository's issues.
func search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if strings.HasPrefix(q, "author:"+me) {
		items := []obj{}
		for _, p := range pulls("sample-org/busy", "") {
			p["repository_url"] = "https://api.github.com/repos/sample-org/busy"
			p["pull_request"] = obj{"merged_at": p["merged_at"]}
			items = append(items, p)
		}
		reply(w, obj{"total_count": len(items), "items": items})
		return
	}
	count := 0
	for name, rp := range repos {
		if strings.Contains(q, "repo:"+name+" ") {
			for k := 1; k <= rp.issues; k++ {
				if (!strings.Contains(q, "label:") || k%4 == 0) && (!strings.Contains(q, "no:assignee") || k%5 != 0) {
					count++
				}
			}
		}
	}
	reply(w, obj{"total_count": count, "items": []obj{}})
}

// graphql answers the board's searches with the user's pull requests, and everything else empty.
func graphql(w http.ResponseWriter, r *http.Request) {
	var req struct{ Query string }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	data := obj{"rateLimit": obj{"cost": 1, "remaining": 4900}}
	who := obj{"login": me, "__typename": "User"}
	nodes := func(state string) []obj {
		out := []obj{}
		for _, p := range mine {
			if p.state != state {
				continue
			}
			s := strings.ToUpper(state)
			if p.mrg != 0 {
				s = "MERGED"
			}
			out = append(out, obj{
				"__typename": "PullRequest", "number": p.n, "title": p.title, "state": s, "isDraft": false,
				"url":       fmt.Sprintf("https://github.com/sample-org/busy/pull/%d", p.n),
				"createdAt": ago(p.opened), "updatedAt": ago(p.opened / 2), "closedAt": when(p.closed),
				"repository": obj{"nameWithOwner": "sample-org/busy"}, "author": who,
				"mergeable": "MERGEABLE", "mergeStateStatus": "CLEAN", "baseRefName": "main", "headRefName": "sample",
			})
		}
		return out
	}
	switch {
	case strings.HasPrefix(req.Query, "query { viewer"):
		data["viewer"] = obj{"login": me}
	case strings.Contains(req.Query, "$prsOpen:"):
		data["prsOpen"] = obj{"nodes": nodes("open"), "pageInfo": obj{"hasNextPage": false, "endCursor": ""}}
	case strings.Contains(req.Query, "$prsDone:"):
		data["prsDone"] = obj{"nodes": nodes("closed")}
	}
	reply(w, obj{"data": data})
}

func main() {
	addr := flag.String("listen", "127.0.0.1:18931", "address, on this machine only")
	flag.Parse()
	if !strings.HasPrefix(*addr, "127.0.0.1:") {
		log.Fatal("listens on 127.0.0.1 only")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/", repoRoute)
	mux.HandleFunc("/search/issues", search)
	mux.HandleFunc("/graphql", graphql)
	mux.HandleFunc("/user", func(w http.ResponseWriter, _ *http.Request) { reply(w, obj{"login": me, "type": "User"}) })
	mux.HandleFunc("/nvd", func(w http.ResponseWriter, _ *http.Request) { reply(w, obj{"vulnerabilities": []obj{}}) })
	mux.HandleFunc("/notifications", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, []obj{{
			"id": "1001", "unread": true, "reason": "comment", "updated_at": ago(20 * time.Minute), "last_read_at": nil,
			"subject":    obj{"title": "Sample change: waiting for review", "url": "https://api.github.com/repos/sample-org/busy/pulls/901", "type": "PullRequest"},
			"repository": obj{"full_name": "sample-org/busy", "html_url": "https://github.com/sample-org/busy"},
		}})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		log.Printf("UNKNOWN %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	})
	log.Printf("made-up GitHub on http://%s", *addr)
	log.Fatal(http.ListenAndServe(*addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The app must send its fixed fake token and nothing else.
		if a := r.Header.Get("Authorization"); a != "" && a != "Bearer not-a-token" {
			log.Fatal("LEAK: a request carried another token than the fake one")
		}
		mux.ServeHTTP(w, r)
	})))
}
