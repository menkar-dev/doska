// Package github is the connector to GitHub. It only ever sends GET to one host, never asks for code, and its errors
// name a reason, never an answer or a token.
package github

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/gitserver"
)

const API = "https://api.github.com"

const (
	answerMax = 8 << 20
	// answers remembered per repository: the lists, the pulls asked by number and the tests
	cachePerRepo = 64
	// requests left below this: wait for the window to reset
	reserve = 20
	// pages of 100 branches
	branchPages = 3
	// commits listed of a branch and of the main one
	commitsPage = 100
)

var (
	// fine-grained only: a classic token cannot be limited to reading private repositories
	tokenRe = regexp.MustCompile(`^github_pat_[A-Za-z0-9_]{20,255}$`)
	pathRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)
	shaRe   = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
)

type Client struct {
	base string
	hc   *http.Client
	now  func() time.Time

	mu    sync.Mutex
	tick  uint64
	cache map[[32]byte]map[string]cached // by repository and token, then by path
}

type cached struct {
	etag string
	body []byte
	used uint64
}

func New(base string) *Client {
	return &Client{base: base, now: time.Now, cache: map[[32]byte]map[string]cached{}, hc: &http.Client{Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c *Client) About() gitserver.About {
	return gitserver.About{ID: "github", Name: "GitHub",
		Permissions: []gitserver.Permission{{ID: gitserver.PermBranches, Name: "Contents"}, {ID: gitserver.PermPulls, Name: "Pull requests"},
			{ID: gitserver.PermRuns, Name: "Actions"}, {ID: gitserver.PermStatuses, Name: "Commit statuses"}},
		NewTokenURL: "https://github.com/settings/personal-access-tokens/new?name=Doska&contents=read&pull_requests=read&actions=read&statuses=read",
		TokensURL:   "https://github.com/settings/personal-access-tokens"}
}

func (c *Client) ValidToken(token string) bool { return tokenRe.MatchString(token) }

// ParseRepo takes "owner/name", a link to the repository or to a page of it, or an ssh address.
func (c *Client) ParseRepo(input string) (string, bool) {
	v := strings.TrimSpace(input)
	link := false
	for _, p := range []string{"https://", "http://", "ssh://"} {
		if rest, ok := strings.CutPrefix(v, p); ok {
			v, link = rest, true
		}
	}
	v = strings.TrimPrefix(v, "git@")
	v = strings.TrimPrefix(v, "www.")
	if rest, ok := cutHost(v); ok {
		v, link = rest, true
	} else if link {
		return "", false
	}
	v, _, _ = strings.Cut(v, "?")
	v, _, _ = strings.Cut(v, "#")
	if link {
		if parts := strings.Split(strings.Trim(v, "/"), "/"); len(parts) > 2 {
			v = parts[0] + "/" + parts[1]
		}
	}
	v = strings.TrimSuffix(strings.Trim(v, "/"), ".git")
	_, name, _ := strings.Cut(v, "/")
	if !pathRe.MatchString(v) || name == "." || name == ".." {
		return "", false
	}
	return v, true
}

func cutHost(v string) (string, bool) {
	for _, sep := range []string{"/", ":"} {
		if len(v) > len("github.com") && strings.EqualFold(v[:len("github.com")+1], "github.com"+sep) {
			return v[len("github.com")+1:], true
		}
	}
	return v, false
}

func (c *Client) RepoURL(path string) string { return "https://github.com/" + path }

func (c *Client) PullURL(path string, number int) (string, string) {
	u := c.RepoURL(path) + "/pull/" + strconv.Itoa(number)
	return u, u + "/checks"
}

func (c *Client) Check(ctx context.Context, token, path string) (gitserver.Access, error) {
	var out gitserver.Access
	if path == "" {
		var who struct{}
		h, err := c.get(ctx, token, "", "/user", "", &who)
		out.Expires = expires(h)
		return out, err
	}
	var repo struct {
		Branch string `json:"default_branch"`
	}
	h, err := c.get(ctx, token, path, "", "", &repo)
	out.Expires = expires(h)
	if err != nil {
		return out, err
	}
	var list []struct{}
	var runs, status struct{}
	probes := []struct {
		perm, sub string
		into      any
	}{
		{gitserver.PermBranches, "/branches?per_page=1", &list},
		{gitserver.PermPulls, "/pulls?per_page=1", &list},
		{gitserver.PermRuns, "/actions/runs?per_page=1", &runs},
		{gitserver.PermStatuses, "/commits/" + url.PathEscape(repo.Branch) + "/status?per_page=1", &status},
	}
	for _, p := range probes {
		if _, err := c.get(ctx, token, path, p.sub, p.perm, p.into); err != nil {
			var missing gitserver.MissingError
			switch {
			case errors.As(err, &missing):
				out.Missing = append(out.Missing, p.perm)
			case errors.Is(err, gitserver.ErrNotFound):
				// an empty repository has no commit to ask about
			default:
				return out, err
			}
		}
	}
	return out, nil
}

type ghCommit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message string `json:"message"`
		Author  struct {
			Name string `json:"name"`
		} `json:"author"`
		Committer struct {
			Date string `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
	Parents []struct {
		SHA string `json:"sha"`
	} `json:"parents"`
}

// Branches asks for the list of branches and, for those that moved, how far they are from the main one. Commits are
// listed, never compared as files: the comparison is asked from its second page, which carries no diff.
func (c *Client) Branches(ctx context.Context, token, path string, known map[string]string, most int) (gitserver.Branches, error) {
	var out gitserver.Branches
	var repo struct {
		Branch string `json:"default_branch"`
	}
	if _, err := c.get(ctx, token, path, "", "", &repo); err != nil {
		return out, err
	}
	for page := 1; page <= branchPages; page++ {
		var list []struct {
			Name   string `json:"name"`
			Commit struct {
				SHA string `json:"sha"`
			} `json:"commit"`
		}
		if _, err := c.get(ctx, token, path, "/branches?per_page=100&page="+strconv.Itoa(page), gitserver.PermBranches, &list); err != nil {
			return out, err
		}
		for _, b := range list {
			if b.Name != repo.Branch && shaRe.MatchString(b.Commit.SHA) {
				out.Items = append(out.Items, gitserver.Branch{Name: b.Name, Head: b.Commit.SHA})
			}
		}
		if len(list) < 100 {
			out.Complete = true
			break
		}
	}
	var changed []int
	for i, b := range out.Items {
		if known[b.Name] != b.Head && len(changed) < most {
			changed = append(changed, i)
		}
	}
	if len(changed) == 0 {
		return out, nil
	}
	var main []ghCommit
	if _, err := c.get(ctx, token, path, "/commits?per_page="+strconv.Itoa(commitsPage), gitserver.PermBranches, &main); err != nil {
		return out, err
	}
	if len(main) == 0 || !shaRe.MatchString(main[0].SHA) {
		return out, nil
	}
	onMain := map[string]bool{}
	for _, m := range main {
		onMain[m.SHA] = true
	}
	for _, i := range changed {
		b := &out.Items[i]
		var cmp struct {
			Ahead int `json:"ahead_by"`
			Base  struct {
				SHA string `json:"sha"`
			} `json:"merge_base_commit"`
		}
		_, err := c.get(ctx, token, path, "/compare/"+main[0].SHA+"..."+b.Head+"?per_page=1&page=2", gitserver.PermBranches, &cmp)
		if errors.Is(err, gitserver.ErrNotFound) {
			b.Read = true // no history in common
			continue
		}
		if err != nil {
			return out, err
		}
		if cmp.Ahead > 0 {
			var list []ghCommit
			if _, err := c.get(ctx, token, path, "/commits?sha="+b.Head+"&per_page="+strconv.Itoa(commitsPage), gitserver.PermBranches, &list); err != nil {
				return out, err
			}
			b.Commits = own(list, b.Head, cmp.Base.SHA, onMain, cmp.Ahead)
		}
		b.Total, b.Read = cmp.Ahead, true
	}
	return out, nil
}

// own walks from the head through the parents and stops at the main branch; the list is ordered by date, not by
// history.
func own(list []ghCommit, head, base string, onMain map[string]bool, ahead int) []gitserver.Commit {
	bySHA := map[string]ghCommit{}
	for _, x := range list {
		bySHA[x.SHA] = x
	}
	reached := map[string]bool{}
	for queue := []string{head}; len(queue) > 0; queue = queue[1:] {
		x, ok := bySHA[queue[0]]
		if !ok || reached[x.SHA] || x.SHA == base || onMain[x.SHA] {
			continue
		}
		reached[x.SHA] = true
		for _, p := range x.Parents {
			queue = append(queue, p.SHA)
		}
	}
	var out []gitserver.Commit
	for _, x := range list {
		if reached[x.SHA] && shaRe.MatchString(x.SHA) && len(out) < ahead {
			out = append(out, gitserver.Commit{SHA: x.SHA, Message: x.Commit.Message, Author: x.Commit.Author.Name, At: x.Commit.Committer.Date})
		}
	}
	return out
}

type ghPull struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	Merged string `json:"merged_at"`
	// who opened it, as seen by the repository
	Association string `json:"author_association"`
	Head        struct {
		Ref  string `json:"ref"`
		SHA  string `json:"sha"`
		Repo *struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
}

func (p ghPull) plain(path string) gitserver.Pull {
	out := gitserver.Pull{Number: p.Number, Title: p.Title, State: gitserver.Open, Head: p.Head.SHA}
	switch {
	case p.Merged != "":
		out.State = gitserver.Merged
	case p.State == "closed":
		out.State = gitserver.Closed
	}
	if p.Head.Repo != nil && strings.EqualFold(p.Head.Repo.FullName, path) {
		out.Branch, out.Trusted = p.Head.Ref, true
	} else {
		out.Trusted = p.Association == "OWNER" || p.Association == "MEMBER" || p.Association == "COLLABORATOR"
	}
	return out
}

// Pulls returns the 50 pull requests changed last.
func (c *Client) Pulls(ctx context.Context, token, path string) ([]gitserver.Pull, error) {
	var list []ghPull
	_, err := c.get(ctx, token, path, "/pulls?state=all&sort=updated&direction=desc&per_page=50", gitserver.PermPulls, &list)
	var out []gitserver.Pull
	if list != nil {
		out = []gitserver.Pull{}
	}
	for _, p := range list {
		out = append(out, p.plain(path))
	}
	return out, err
}

func (c *Client) Pull(ctx context.Context, token, path string, number int) (gitserver.Pull, error) {
	var p ghPull
	_, err := c.get(ctx, token, path, "/pulls/"+strconv.Itoa(number), gitserver.PermPulls, &p)
	return p.plain(path), err
}

// worst of two
func join(a, b gitserver.Tests) gitserver.Tests {
	for _, v := range []gitserver.Tests{gitserver.Failed, gitserver.Running, gitserver.Passed} {
		if a == v || b == v {
			return v
		}
	}
	return ""
}

// Tests reads the Actions runs and the commit statuses; a token may be allowed only one of the two.
func (c *Client) Tests(ctx context.Context, token, path, sha string) (gitserver.Tests, error) {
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
	var refused error
	skip := func(err error) bool {
		var missing gitserver.MissingError
		if errors.As(err, &missing) {
			refused = missing
			return true
		}
		return errors.Is(err, gitserver.ErrNotFound)
	}
	if _, err := c.get(ctx, token, path, "/actions/runs?per_page=50&head_sha="+sha, gitserver.PermRuns, &runs); err != nil && !skip(err) {
		return "", err
	}
	if _, err := c.get(ctx, token, path, "/commits/"+sha+"/status", gitserver.PermStatuses, &status); err != nil && !skip(err) {
		return "", err
	}
	var out gitserver.Tests
	seen := map[int64]bool{} // newest first: an old run of the same workflow says nothing
	for _, r := range runs.Runs {
		if seen[r.Workflow] {
			continue
		}
		seen[r.Workflow] = true
		switch {
		case r.Status != "completed":
			out = join(out, gitserver.Running)
		case slices.Contains([]string{"success", "neutral", "skipped"}, r.Conclusion):
			out = join(out, gitserver.Passed)
		default:
			out = join(out, gitserver.Failed)
		}
	}
	if status.Total > 0 {
		switch status.State {
		case "success":
			out = join(out, gitserver.Passed)
		case "pending":
			out = join(out, gitserver.Running)
		default:
			out = join(out, gitserver.Failed)
		}
	}
	return out, refused
}

// get asks with If-None-Match: an unchanged answer costs nothing against the limit. The path is under the repository,
// or under the server with repo "".
func (c *Client) get(ctx context.Context, token, repo, path, perm string, v any) (http.Header, error) {
	at := c.base + path
	if repo != "" {
		at = c.base + "/repos/" + repo + path
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, at, nil)
	if err != nil {
		return nil, gitserver.ErrNetwork
	}
	key := sha256.Sum256([]byte(token + "\x00" + repo))
	old, known := c.recall(key, path)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "doska")
	if known {
		req.Header.Set("If-None-Match", old.etag)
	}
	res, err := c.hc.Do(req)
	if err != nil {
		return nil, gitserver.ErrNetwork
	}
	defer res.Body.Close()
	left, errLeft := strconv.Atoi(res.Header.Get("X-RateLimit-Remaining"))
	switch {
	case res.StatusCode == http.StatusNotModified && known:
		if json.Unmarshal(old.body, v) != nil {
			return res.Header, gitserver.ErrNetwork
		}
		return res.Header, nil
	case res.StatusCode == http.StatusOK:
		body, err := io.ReadAll(io.LimitReader(res.Body, answerMax+1))
		// only the fields read here are remembered
		if err != nil || len(body) > answerMax || json.Unmarshal(body, v) != nil {
			return res.Header, gitserver.ErrNetwork
		}
		if etag := res.Header.Get("ETag"); etag != "" {
			if small, err := json.Marshal(v); err == nil {
				c.remember(key, path, cached{etag: etag, body: small})
			}
		}
		if errLeft == nil && left < reserve {
			return res.Header, gitserver.LimitError{Until: c.reset(res.Header)}
		}
		return res.Header, nil
	case res.StatusCode == http.StatusTooManyRequests,
		res.StatusCode == http.StatusForbidden && (errLeft == nil && left == 0 || res.Header.Get("Retry-After") != ""):
		return res.Header, gitserver.LimitError{Until: c.reset(res.Header)}
	case res.StatusCode == http.StatusUnauthorized:
		return res.Header, gitserver.ErrToken
	case res.StatusCode == http.StatusForbidden && perm == "" && repo != "":
		// the repository itself is closed to the token (SSO, an IP list)
		return res.Header, gitserver.ErrNotFound
	case res.StatusCode == http.StatusForbidden:
		return res.Header, gitserver.MissingError{Permission: perm}
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusMovedPermanently ||
		res.StatusCode == http.StatusConflict || res.StatusCode == http.StatusUnprocessableEntity:
		return res.Header, gitserver.ErrNotFound
	default:
		return res.Header, gitserver.ErrNetwork
	}
}

func expires(h http.Header) time.Time {
	v := h.Get("Github-Authentication-Token-Expiration")
	for _, layout := range []string{"2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func (c *Client) recall(repo [32]byte, path string) (cached, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.cache[repo][path]
	if ok {
		c.tick++
		e.used = c.tick
		c.cache[repo][path] = e
	}
	return e, ok
}

// remember makes room by forgetting the answer of the repository used longest ago.
func (c *Client) remember(repo [32]byte, path string, e cached) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.cache[repo]
	if m == nil {
		m = map[string]cached{}
		c.cache[repo] = m
	}
	if _, ok := m[path]; !ok && len(m) >= cachePerRepo {
		oldest, at := "", uint64(0)
		for p, x := range m {
			if oldest == "" || x.used < at {
				oldest, at = p, x.used
			}
		}
		delete(m, oldest)
	}
	c.tick++
	e.used = c.tick
	m[path] = e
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
