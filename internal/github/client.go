package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	defaultBaseURL = "https://api.github.com"
	maxAttempts    = 4
	// A wait longer than this would stall the whole poll, so the request fails instead and the
	// repo is retried on the next cycle.
	maxRateWait = 15 * time.Minute
	// Search allows 30 requests a minute; spacing them keeps a poll under that and clear of
	// GitHub's burst ("secondary") limits.
	searchSpacing = 2100 * time.Millisecond
)

var ErrRateLimited = errors.New("github: rate limited beyond max wait")

type Client struct {
	BaseURL string
	HTTP    *http.Client
	// RequestTimeout bounds each HTTP attempt. A caller that knows a repository is unusually
	// large widens it for its own requests with WithRequestTimeout.
	RequestTimeout time.Duration
	token          string
	sleep          func(context.Context, time.Duration) error
	now            func() time.Time

	requests atomic.Int64

	mu         sync.Mutex
	lastSearch time.Time
	remaining  int
	limit      int
	reset      time.Time
}

func New(token string) *Client {
	return &Client{
		BaseURL: defaultBaseURL,
		// No http.Client.Timeout: each attempt is bounded by a context deadline instead, so a
		// caller can widen the bound for one repository without widening it for all.
		HTTP:           &http.Client{CheckRedirect: sameServer},
		RequestTimeout: 30 * time.Second,
		token:          token,
		sleep:          sleepCtx,
		now:            time.Now,
		remaining:      -1,
	}
}

type requestTimeoutKey struct{}

// WithRequestTimeout returns a context whose requests through a Client get d instead of the
// Client's RequestTimeout.
func WithRequestTimeout(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, requestTimeoutKey{}, d)
}

// RequestTimeoutFrom reports the per-request timeout WithRequestTimeout put on ctx, if any.
func RequestTimeoutFrom(ctx context.Context) (time.Duration, bool) {
	d, ok := ctx.Value(requestTimeoutKey{}).(time.Duration)
	return d, ok && d > 0
}

// attemptContext bounds one HTTP attempt: the context's own timeout if a caller set one, else
// the Client's. A zero timeout leaves the attempt unbounded.
func (c *Client) attemptContext(ctx context.Context) (context.Context, context.CancelFunc) {
	d := c.RequestTimeout
	if o, ok := RequestTimeoutFrom(ctx); ok {
		d = o
	}
	if d <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}

// Retryable reports whether err is the passing kind of failure, one more attempt later in the
// same cycle has a fair chance of clearing: a request that timed out, or a 502, 503 or 504 from
// GitHub. A 404, a 422, bad credentials, a cancelled context and an exhausted rate limit are not.
func Retryable(err error) bool {
	if err == nil || errors.Is(err, ErrRateLimited) || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var se *StatusError
	if errors.As(err, &se) {
		return se.Code == http.StatusBadGateway || se.Code == http.StatusServiceUnavailable || se.Code == http.StatusGatewayTimeout
	}
	var timedOut interface{ Timeout() bool }
	return errors.As(err, &timedOut) && timedOut.Timeout()
}

// Requests counts every HTTP attempt made, retries included.
func (c *Client) Requests() int64 { return c.requests.Load() }

func (c *Client) RateLimit() (remaining, limit int, reset time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.remaining, c.limit, c.reset
}

type User struct {
	Login string `json:"login"`
	Type  string `json:"type"`
}

func (u User) IsBot() bool {
	return u.Type == "Bot" || strings.HasSuffix(u.Login, "[bot]")
}

type Label struct {
	Name string `json:"name"`
}

type Issue struct {
	Number      int        `json:"number"`
	Title       string     `json:"title"`
	State       string     `json:"state"`
	StateReason string     `json:"state_reason"`
	Body        string     `json:"body"`
	Labels      []Label    `json:"labels"`
	Assignees   []User     `json:"assignees"`
	CreatedAt   *time.Time `json:"created_at"`
	UpdatedAt   *time.Time `json:"updated_at"`
	ClosedAt    *time.Time `json:"closed_at"`
	HTMLURL     string     `json:"html_url"`
	PullRequest *struct{}  `json:"pull_request"`
}

type PullRequest struct {
	Number            int        `json:"number"`
	Title             string     `json:"title"`
	State             string     `json:"state"`
	Body              string     `json:"body"`
	MergedAt          *time.Time `json:"merged_at"`
	ClosedAt          *time.Time `json:"closed_at"`
	AuthorAssociation string     `json:"author_association"`
	User              User       `json:"user"`
	HTMLURL           string     `json:"html_url"`
	CreatedAt         *time.Time `json:"created_at"`
	Draft             bool       `json:"draft"`
}

type Review struct {
	State       string     `json:"state"`
	SubmittedAt *time.Time `json:"submitted_at"`
}

type Comment struct {
	ID                int64      `json:"id"`
	Body              string     `json:"body"`
	HTMLURL           string     `json:"html_url"`
	CreatedAt         *time.Time `json:"created_at"`
	AuthorAssociation string     `json:"author_association"`
	User              User       `json:"user"`
}

type TimelineSource struct {
	Number      int        `json:"number"`
	Title       string     `json:"title"`
	State       string     `json:"state"`
	HTMLURL     string     `json:"html_url"`
	CreatedAt   *time.Time `json:"created_at"`
	User        *User      `json:"user"`
	PullRequest *struct {
		MergedAt *time.Time `json:"merged_at"`
		HTMLURL  string     `json:"html_url"`
	} `json:"pull_request"`
}

type TimelineEvent struct {
	Event    string `json:"event"`
	CommitID string `json:"commit_id"`
	Source   *struct {
		Issue *TimelineSource `json:"issue"`
	} `json:"source"`
}

type commit struct {
	Commit struct {
		Committer struct {
			Date *time.Time `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
}

// OpenIssues returns open issues (pull requests filtered out). complete is false when the
// page cap was hit, so callers must not treat missing issues as closed.
func (c *Client) OpenIssues(ctx context.Context, owner, repo string, maxPages int) (issues []Issue, complete bool, err error) {
	q := url.Values{"state": {"open"}, "per_page": {"100"}}
	next := c.url(fmt.Sprintf("/repos/%s/%s/issues", owner, repo), q)
	for page := 0; next != ""; page++ {
		if page == maxPages {
			return issues, false, nil
		}
		var batch []Issue
		if next, err = c.get(ctx, next, &batch); err != nil {
			return nil, false, err
		}
		for _, i := range batch {
			if i.PullRequest == nil {
				issues = append(issues, i)
			}
		}
	}
	return issues, true, nil
}

func (c *Client) Issue(ctx context.Context, owner, repo string, number int) (*Issue, error) {
	var i Issue
	_, err := c.get(ctx, c.url(fmt.Sprintf("/repos/%s/%s/issues/%d", owner, repo, number), nil), &i)
	return &i, err
}

// RepoInfo is what adding a repository checks: that it exists, its exact name, and whether it is
// archived (nothing there will ever be reviewed).
type RepoInfo struct {
	FullName string `json:"full_name"`
	Archived bool   `json:"archived"`
	Private  bool   `json:"private"`
}

// Repo looks a repository up. A repository that doesn't exist, or that the token can't see, is a
// *StatusError with Code 404.
func (c *Client) Repo(ctx context.Context, owner, repo string) (*RepoInfo, error) {
	var r RepoInfo
	if _, err := c.get(ctx, c.url(fmt.Sprintf("/repos/%s/%s", owner, repo), nil), &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *Client) ClosedPRs(ctx context.Context, owner, repo string) ([]PullRequest, error) {
	q := url.Values{"state": {"closed"}, "per_page": {"100"}, "sort": {"updated"}, "direction": {"desc"}}
	var prs []PullRequest
	_, err := c.get(ctx, c.url(fmt.Sprintf("/repos/%s/%s/pulls", owner, repo), q), &prs)
	return prs, err
}

// OpenPRs lists a repository's newest open pull requests, one call.
func (c *Client) OpenPRs(ctx context.Context, owner, repo string, n int) ([]PullRequest, error) {
	q := url.Values{"state": {"open"}, "per_page": {strconv.Itoa(n)}, "sort": {"created"}, "direction": {"desc"}}
	var prs []PullRequest
	_, err := c.get(ctx, c.url(fmt.Sprintf("/repos/%s/%s/pulls", owner, repo), q), &prs)
	return prs, err
}

func (c *Client) Reviews(ctx context.Context, owner, repo string, number int) ([]Review, error) {
	var r []Review
	_, err := c.get(ctx, c.url(fmt.Sprintf("/repos/%s/%s/pulls/%d/reviews", owner, repo, number), url.Values{"per_page": {"100"}}), &r)
	return r, err
}

func (c *Client) IssueComments(ctx context.Context, owner, repo string, number int, since *time.Time) ([]Comment, error) {
	q := url.Values{"per_page": {"100"}}
	if since != nil {
		q.Set("since", since.UTC().Format(time.RFC3339))
	}
	var out []Comment
	next := c.url(fmt.Sprintf("/repos/%s/%s/issues/%d/comments", owner, repo, number), q)
	for page := 0; next != "" && page < 5; page++ {
		var batch []Comment
		var err error
		if next, err = c.get(ctx, next, &batch); err != nil {
			return nil, err
		}
		out = append(out, batch...)
	}
	return out, nil
}

func (c *Client) Timeline(ctx context.Context, owner, repo string, number int) ([]TimelineEvent, error) {
	var out []TimelineEvent
	next := c.url(fmt.Sprintf("/repos/%s/%s/issues/%d/timeline", owner, repo, number), url.Values{"per_page": {"100"}})
	for page := 0; next != "" && page < 5; page++ {
		var batch []TimelineEvent
		var err error
		if next, err = c.get(ctx, next, &batch); err != nil {
			return nil, err
		}
		out = append(out, batch...)
	}
	return out, nil
}

func (c *Client) LastCommit(ctx context.Context, owner, repo string) (*time.Time, error) {
	var commits []commit
	if _, err := c.get(ctx, c.url(fmt.Sprintf("/repos/%s/%s/commits", owner, repo), url.Values{"per_page": {"1"}}), &commits); err != nil {
		return nil, err
	}
	if len(commits) == 0 {
		return nil, nil
	}
	return commits[0].Commit.Committer.Date, nil
}

type SearchPR struct {
	Number        int        `json:"number"`
	Title         string     `json:"title"`
	State         string     `json:"state"`
	HTMLURL       string     `json:"html_url"`
	RepositoryURL string     `json:"repository_url"`
	CreatedAt     *time.Time `json:"created_at"`
	ClosedAt      *time.Time `json:"closed_at"`
	PullRequest   *struct {
		MergedAt *time.Time `json:"merged_at"`
	} `json:"pull_request"`
}

// Repo returns the owner and name from the item's repository_url.
func (p SearchPR) Repo() (owner, name string) {
	parts := strings.Split(strings.TrimRight(p.RepositoryURL, "/"), "/")
	if len(parts) < 2 {
		return "", ""
	}
	return parts[len(parts)-2], parts[len(parts)-1]
}

// SearchCount returns how many issues or pull requests match a GitHub search query.
func (c *Client) SearchCount(ctx context.Context, query string) (int, error) {
	var res struct {
		TotalCount int `json:"total_count"`
	}
	_, err := c.get(ctx, c.url("/search/issues", url.Values{"q": {query}, "per_page": {"1"}}), &res)
	return res.TotalCount, err
}

func (c *Client) AuthenticatedUser(ctx context.Context) (string, error) {
	var u User
	if _, err := c.get(ctx, c.url("/user", nil), &u); err != nil {
		return "", err
	}
	return u.Login, nil
}

// PRsByAuthor returns pull requests opened by login in any repository, newest first.
func (c *Client) PRsByAuthor(ctx context.Context, login string) ([]SearchPR, error) {
	q := url.Values{"q": {"author:" + login + " type:pr"}, "per_page": {"100"}, "sort": {"created"}, "order": {"desc"}}
	var out []SearchPR
	next := c.url("/search/issues", q)
	for page := 0; next != "" && page < 3; page++ {
		var res struct {
			Items []SearchPR `json:"items"`
		}
		var err error
		if next, err = c.get(ctx, next, &res); err != nil {
			return nil, err
		}
		out = append(out, res.Items...)
	}
	return out, nil
}

func (c *Client) url(path string, q url.Values) string {
	u := strings.TrimRight(c.BaseURL, "/") + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

type StatusError struct {
	Code int
	URL  string
	Body string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("github: %d from %s: %s", e.Code, e.URL, e.Body)
}

func (c *Client) get(ctx context.Context, rawURL string, out any) (next string, err error) {
	return c.do(ctx, http.MethodGet, rawURL, nil, out)
}

func (c *Client) do(ctx context.Context, method, rawURL string, payload []byte, out any) (next string, err error) {
	next, _, _, err = c.send(ctx, method, rawURL, payload, nil, out)
	return next, err
}

// send is do with extra request headers, returning the response headers, and reporting a 304 Not
// Modified as notModified (out is left alone) rather than as an error.
func (c *Client) send(ctx context.Context, method, rawURL string, payload []byte, extra map[string]string, out any) (string, http.Header, bool, error) {
	// The address of a next page comes from the answer before it.
	if !sameHost(rawURL, c.BaseURL) {
		return "", nil, false, errOtherServer
	}
	for attempt := 1; ; attempt++ {
		if err := c.waitIfExhausted(ctx); err != nil {
			return "", nil, false, err
		}
		if strings.Contains(rawURL, "/search/") {
			if err := c.spaceSearch(ctx); err != nil {
				return "", nil, false, err
			}
		}
		var reqBody io.Reader
		if payload != nil {
			reqBody = bytes.NewReader(payload)
		}
		attemptCtx, cancel := c.attemptContext(ctx)
		req, err := http.NewRequestWithContext(attemptCtx, method, rawURL, reqBody)
		if err != nil {
			cancel()
			return "", nil, false, err
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("User-Agent", "hellogitty")
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		for k, v := range extra {
			req.Header.Set(k, v)
		}
		c.requests.Add(1)
		resp, err := c.HTTP.Do(req)
		if err != nil {
			cancel()
			if errors.Is(err, errOtherServer) {
				return "", nil, false, errOtherServer // without the address the transport adds
			}
			if ctx.Err() != nil {
				return "", nil, false, err
			}
			wait, again := retryAfter(err, attempt)
			if !again {
				return "", nil, false, err
			}
			if err := c.sleep(ctx, wait); err != nil {
				return "", nil, false, err
			}
			continue
		}
		c.recordRate(resp.Header)
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		cancel()
		if readErr != nil {
			// A slow answer that times out halfway through is worth another try, like a failed
			// connection; one slow moment shouldn't fail the whole repository's check.
			if attempt < maxAttempts && ctx.Err() == nil {
				if err := c.sleep(ctx, backoff(attempt)); err != nil {
					return "", nil, false, err
				}
				continue
			}
			return "", nil, false, readErr
		}

		switch {
		case resp.StatusCode == http.StatusOK:
			if err := json.Unmarshal(body, out); err != nil {
				// A body cut off in transit is a passing failure, like a 502: the same request a
				// moment later returns the whole answer. A whole body that does not decode is not
				// retried; asking again returns the same thing.
				if truncated(err, body) && attempt < maxAttempts && ctx.Err() == nil {
					if err := c.sleep(ctx, backoff(attempt)); err != nil {
						return "", nil, false, err
					}
					continue
				}
				return "", nil, false, fmt.Errorf("github: decode %s: %w", rawURL, err)
			}
			return nextLink(resp.Header.Get("Link")), resp.Header, false, nil

		case resp.StatusCode == http.StatusNotModified:
			return "", resp.Header, true, nil

		case resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusResetContent:
			return "", resp.Header, false, nil // done, and nothing to decode

		case isRateLimited(resp) || isSecondaryLimit(resp.StatusCode, body):
			wait := c.rateWait(resp.Header)
			if wait > maxRateWait || attempt >= maxAttempts {
				return "", nil, false, fmt.Errorf("%w (wait %s, %s)", ErrRateLimited, wait.Round(time.Second), rawURL)
			}
			log.Printf("github: rate limited, waiting %s", wait.Round(time.Second))
			if err := c.sleep(ctx, wait); err != nil {
				return "", nil, false, err
			}

		case resp.StatusCode >= 500 && attempt < maxAttempts:
			if err := c.sleep(ctx, backoff(attempt)); err != nil {
				return "", nil, false, err
			}

		default:
			msg := string(body)
			if len(msg) > 300 {
				msg = msg[:300]
			}
			return "", nil, false, &StatusError{Code: resp.StatusCode, URL: rawURL, Body: msg}
		}
	}
}

// truncated reports whether err is the decoder running out of body: a syntax error at the very
// end ("unexpected end of JSON input"), which is what a response cut off in transit gives.
func truncated(err error, body []byte) bool {
	var se *json.SyntaxError
	return errors.As(err, &se) && se.Offset >= int64(len(bytes.TrimRight(body, " \t\r\n")))
}

func isRateLimited(resp *http.Response) bool {
	if resp.StatusCode == http.StatusTooManyRequests {
		return true
	}
	if resp.StatusCode != http.StatusForbidden {
		return false
	}
	return resp.Header.Get("Retry-After") != "" || resp.Header.Get("X-RateLimit-Remaining") == "0"
}

// isSecondaryLimit spots GitHub's burst limit, which can arrive as a plain 403 with no rate
// headers; GitHub asks clients to wait at least a minute and retry.
func isSecondaryLimit(code int, body []byte) bool {
	return code == http.StatusForbidden && strings.Contains(strings.ToLower(string(body)), "secondary rate limit")
}

func (c *Client) spaceSearch(ctx context.Context) error {
	c.mu.Lock()
	wait := c.lastSearch.Add(searchSpacing).Sub(c.now())
	if wait < 0 {
		wait = 0
	}
	c.lastSearch = c.now().Add(wait)
	c.mu.Unlock()
	if wait > 0 {
		return c.sleep(ctx, wait)
	}
	return nil
}

func (c *Client) recordRate(h http.Header) {
	// Search has its own 30/min limit; only the core quota is tracked against the hourly budget.
	if res := h.Get("X-RateLimit-Resource"); res != "" && res != "core" {
		return
	}
	rem, err1 := strconv.Atoi(h.Get("X-RateLimit-Remaining"))
	lim, err2 := strconv.Atoi(h.Get("X-RateLimit-Limit"))
	reset, err3 := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return
	}
	c.mu.Lock()
	c.remaining, c.limit, c.reset = rem, lim, time.Unix(reset, 0)
	c.mu.Unlock()
}

func (c *Client) rateWait(h http.Header) time.Duration {
	if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil {
		return time.Duration(s) * time.Second
	}
	if reset, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
		if d := time.Unix(reset, 0).Sub(c.now()) + time.Second; d > 0 {
			return d
		}
	}
	// Secondary limits without headers: GitHub asks clients to wait at least a minute.
	return time.Minute
}

func (c *Client) waitIfExhausted(ctx context.Context) error {
	c.mu.Lock()
	rem, reset := c.remaining, c.reset
	c.mu.Unlock()
	if rem != 0 {
		return nil
	}
	wait := reset.Sub(c.now()) + time.Second
	if wait <= 0 {
		return nil
	}
	if wait > maxRateWait {
		return fmt.Errorf("%w (quota resets in %s)", ErrRateLimited, wait.Round(time.Second))
	}
	log.Printf("github: quota exhausted, waiting %s for reset", wait.Round(time.Second))
	return c.sleep(ctx, wait)
}

var linkNext = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

func nextLink(h string) string {
	if m := linkNext.FindStringSubmatch(h); m != nil {
		return m[1]
	}
	return ""
}

// offlineWait is the one wait before asking again when the network has no way to the server.
const offlineWait = time.Second

// retryAfter says whether a request that got no answer is worth another attempt, and after how
// long. A refused connection is not: nothing listens there, and more seconds don't change that.
// When there is no way to the server at all, it is asked once more, because that is also how the
// first moments after a computer wakes look. Anything else, such as a timeout or a connection that
// was cut, is tried maxAttempts times with a growing wait.
func retryAfter(err error, attempt int) (wait time.Duration, again bool) {
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return 0, false
	case offline(err):
		return offlineWait, attempt == 1
	}
	return backoff(attempt), attempt < maxAttempts
}

// offline reports whether err means that the network has no way to the server: its name is not
// found, or there is no route or no address to go out from.
func offline(err error) bool {
	var dns *net.DNSError
	if errors.As(err, &dns) && dns.IsNotFound {
		return true
	}
	for _, e := range []syscall.Errno{syscall.ENETUNREACH, syscall.EHOSTUNREACH, syscall.ENETDOWN, syscall.EADDRNOTAVAIL} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// errOtherServer refuses an address, given by an answer, that is not on the server that was asked.
var errOtherServer = errors.New("github: the answer points to another server, which was not asked")

// sameServer refuses a redirect that leaves the server that was asked.
func sameServer(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("github: stopped after 10 redirects")
	}
	if !sameHost(req.URL.String(), via[0].URL.String()) {
		return errOtherServer
	}
	return nil
}

// sameHost reports whether two addresses have the same scheme, host and port.
func sameHost(a, b string) bool {
	x, err := url.Parse(a)
	if err != nil {
		return false
	}
	y, err := url.Parse(b)
	return err == nil && x.Host != "" && x.Scheme == y.Scheme && strings.EqualFold(x.Host, y.Host)
}

func backoff(attempt int) time.Duration {
	return time.Duration(1<<attempt) * time.Second
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
