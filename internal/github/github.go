// Package github reads pull requests and test results. It only ever sends GET, and its errors name a reason,
// never an answer or a token.
package github

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

const API = "https://api.github.com"

const (
	answerMax = 8 << 20
	cacheMax  = 500
	// requests left below this: wait for the window to reset
	reserve = 20
)

var (
	ErrToken   = errors.New("token")
	ErrAccess  = errors.New("access")
	ErrMissing = errors.New("missing")
	ErrNet     = errors.New("net")
)

type LimitError struct{ Until time.Time }

func (LimitError) Error() string { return "limit" }

type Pull struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	Merged string `json:"merged_at"`
	Update string `json:"updated_at"`
	Head   struct {
		Ref  string `json:"ref"`
		SHA  string `json:"sha"`
		Repo *struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
}

// Tests is "", "passed", "failed" or "running".
type Tests string

const (
	Passed  Tests = "passed"
	Failed  Tests = "failed"
	Running Tests = "running"
)

// worst of two
func join(a, b Tests) Tests {
	for _, v := range []Tests{Failed, Running, Passed} {
		if a == v || b == v {
			return v
		}
	}
	return ""
}

type Client struct {
	base string
	hc   *http.Client
	now  func() time.Time

	mu    sync.Mutex
	cache map[[32]byte]cached
}

type cached struct {
	etag string
	body []byte
}

func New(base string) *Client {
	return &Client{base: base, now: time.Now, cache: map[[32]byte]cached{}, hc: &http.Client{Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Pulls returns the 50 pull requests of "owner/name" changed last.
func (c *Client) Pulls(ctx context.Context, token, repo string) ([]Pull, error) {
	var out []Pull
	err := c.get(ctx, token, "/repos/"+repo+"/pulls?state=all&sort=updated&direction=desc&per_page=50", &out)
	return out, err
}

// Tests reads the Actions runs and the commit statuses of a commit; a token may be allowed only one of the two.
func (c *Client) Tests(ctx context.Context, token, repo, sha string) (Tests, error) {
	var runs struct {
		Runs []struct {
			Workflow   int64  `json:"workflow_id"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
		} `json:"workflow_runs"`
	}
	var status struct {
		State string `json:"state"`
		Total int    `json:"total_count"`
	}
	sha = url.PathEscape(sha)
	errRuns := c.get(ctx, token, "/repos/"+repo+"/actions/runs?per_page=50&head_sha="+sha, &runs)
	if errRuns != nil && !errors.Is(errRuns, ErrAccess) && !errors.Is(errRuns, ErrMissing) {
		return "", errRuns
	}
	errStatus := c.get(ctx, token, "/repos/"+repo+"/commits/"+sha+"/status", &status)
	if errStatus != nil && (errRuns != nil || !errors.Is(errStatus, ErrAccess) && !errors.Is(errStatus, ErrMissing)) {
		return "", errStatus
	}
	var out Tests
	seen := map[int64]bool{} // newest first: an old run of the same workflow says nothing
	for _, r := range runs.Runs {
		if seen[r.Workflow] {
			continue
		}
		seen[r.Workflow] = true
		switch {
		case r.Status != "completed":
			out = join(out, Running)
		case r.Conclusion == "success" || r.Conclusion == "neutral" || r.Conclusion == "skipped":
			out = join(out, Passed)
		default:
			out = join(out, Failed)
		}
	}
	if status.Total > 0 {
		switch status.State {
		case "success":
			out = join(out, Passed)
		case "pending":
			out = join(out, Running)
		default:
			out = join(out, Failed)
		}
	}
	return out, nil
}

// get asks with If-None-Match: an unchanged answer costs nothing against the limit.
func (c *Client) get(ctx context.Context, token, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return ErrNet
	}
	key := sha256.Sum256([]byte(token + "\x00" + path))
	c.mu.Lock()
	old, known := c.cache[key]
	c.mu.Unlock()
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "doska")
	if known {
		req.Header.Set("If-None-Match", old.etag)
	}
	res, err := c.hc.Do(req)
	if err != nil {
		return ErrNet
	}
	defer res.Body.Close()
	left, errLeft := strconv.Atoi(res.Header.Get("X-RateLimit-Remaining"))
	switch {
	case res.StatusCode == http.StatusNotModified && known:
	case res.StatusCode == http.StatusOK:
		body, err := io.ReadAll(io.LimitReader(res.Body, answerMax+1))
		if err != nil || len(body) > answerMax {
			return ErrNet
		}
		old = cached{etag: res.Header.Get("ETag"), body: body}
		if old.etag != "" {
			c.mu.Lock()
			if len(c.cache) >= cacheMax {
				clear(c.cache)
			}
			c.cache[key] = old
			c.mu.Unlock()
		}
	case res.StatusCode == http.StatusTooManyRequests,
		res.StatusCode == http.StatusForbidden && (errLeft == nil && left == 0 || res.Header.Get("Retry-After") != ""):
		return LimitError{c.reset(res.Header)}
	case res.StatusCode == http.StatusUnauthorized:
		return ErrToken
	case res.StatusCode == http.StatusForbidden:
		return ErrAccess
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusMovedPermanently:
		return ErrMissing
	default:
		return ErrNet
	}
	if json.Unmarshal(old.body, v) != nil {
		return ErrNet
	}
	if res.StatusCode == http.StatusOK && errLeft == nil && left < reserve {
		return LimitError{c.reset(res.Header)}
	}
	return nil
}

func (c *Client) reset(h http.Header) time.Time {
	now := c.now()
	until := now.Add(time.Minute)
	if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil && s > 0 {
		until = now.Add(time.Duration(s) * time.Second)
	} else if at, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
		until = time.Unix(at, 0)
	}
	// whatever the header says, try again within an hour or so
	if until.After(now.Add(65 * time.Minute)) {
		until = now.Add(65 * time.Minute)
	}
	return until
}
