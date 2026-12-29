// Package githubtest is a stand-in for api.github.com showing a gitservertest.World. Only tests use it.
package githubtest

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/gitserver"
	"github.com/menkar-dev/doska/internal/gitserver/gitservertest"
)

type Stub struct {
	URL string
	t   *testing.T
	w   *gitservertest.World

	mu sync.Mutex
	// requests answered, and of them those that cost nothing (304)
	calls, unchanged int
	asked            []string
}

// Token has the shape the connector takes.
const Token = "github_pat_11AAAAAAA0abcdefghijklmnopqrstuvwxyz0123456789"

func Start(t *testing.T, w *gitservertest.World) *Stub {
	s := &Stub{t: t, w: w}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// Take returns the counts since the last time.
func (s *Stub) Take() (calls, unchanged int, asked []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	calls, unchanged, asked = s.calls, s.unchanged, s.asked
	s.calls, s.unchanged, s.asked = 0, 0, nil
	return calls, unchanged, asked
}

type obj = map[string]any

func (s *Stub) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	s.w.Lock()
	defer s.w.Unlock()
	s.mu.Lock()
	s.calls++
	s.asked = append(s.asked, r.URL.RequestURI())
	s.mu.Unlock()
	if r.Method != http.MethodGet {
		s.t.Errorf("stub: %s %s", r.Method, r.URL)
	}
	rw.Header().Set("X-RateLimit-Remaining", "4000")
	rw.Header().Set("Github-Authentication-Token-Expiration", "2027-03-14 10:00:00 UTC")
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	only, extra := s.w.Tokens[token]
	switch {
	case s.w.Mode == "token" || token != s.w.Token && !extra:
		rw.WriteHeader(http.StatusUnauthorized)
		return
	case s.w.Mode == "closed" && strings.HasPrefix(r.URL.Path, "/repos/"):
		rw.WriteHeader(http.StatusForbidden)
		return
	case s.w.Mode == "limit":
		rw.Header().Set("X-RateLimit-Remaining", "0")
		rw.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(30*time.Minute).Unix(), 10))
		rw.WriteHeader(http.StatusForbidden)
		return
	case s.w.Mode == "broken":
		rw.WriteHeader(http.StatusBadGateway)
		return
	case s.w.Mode == "redirect":
		http.Redirect(rw, r, s.w.Elsewhere+r.URL.Path, http.StatusFound)
		return
	}
	body, perm, ok := s.answer(r)
	if extra && only != nil && ok && !slices.ContainsFunc(only, func(p string) bool { return strings.HasPrefix(r.URL.Path, "/repos/"+p) }) && r.URL.Path != "/user" {
		perm, ok = "", false
	}
	switch {
	case perm != "" && s.w.Denied[perm]:
		rw.WriteHeader(http.StatusForbidden)
		return
	case !ok:
		rw.WriteHeader(http.StatusNotFound)
		return
	}
	raw, err := json.Marshal(body)
	if err != nil {
		s.t.Error(err)
	}
	etag := fmt.Sprintf(`"%x"`, sha256.Sum256(raw))
	rw.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		s.mu.Lock()
		s.unchanged++
		s.mu.Unlock()
		rw.WriteHeader(http.StatusNotModified)
		return
	}
	rw.Write(raw)
}

func commit(c gitservertest.Commit) obj {
	parents := []obj{}
	for _, p := range c.Parents {
		parents = append(parents, obj{"sha": p})
	}
	n, _ := strconv.ParseInt(c.SHA, 16, 64)
	// later ids are later commits
	date := time.Date(2026, 3, 20, 10, 0, 0, 0, time.UTC).Add(time.Duration(n%100000) * time.Second).Format(time.RFC3339)
	who := obj{"name": c.Author, "date": date, "email": "someone@example.com"}
	return obj{"sha": c.SHA, "commit": obj{"message": c.Message, "author": who, "committer": who}, "parents": parents}
}

// history is what a list of commits from @sha shows: the branch's own, then the main branch from where it left.
func history(repo *gitservertest.Repo, sha string) []gitservertest.Commit {
	if sha == "" {
		return repo.Main
	}
	for _, b := range repo.Branches {
		if b.Head() != sha {
			continue
		}
		from := slices.IndexFunc(repo.Main, func(c gitservertest.Commit) bool { return c.SHA == b.Base })
		return append(slices.Clone(b.Own), repo.Main[max(from, 0):]...)
	}
	return nil
}

func pull(path string, p gitservertest.Pull) obj {
	head := obj{"ref": p.Branch, "sha": p.Head, "repo": obj{"full_name": path}}
	if p.Fork {
		head["repo"] = obj{"full_name": "stranger/fork"}
	}
	out := obj{"number": p.Number, "title": p.Title, "state": "open", "merged_at": nil, "author_association": "NONE", "head": head, "body": "text"}
	if p.Member {
		out["author_association"] = "MEMBER"
	}
	switch p.State {
	case gitserver.Merged:
		out["state"], out["merged_at"] = "closed", "2026-12-28T10:00:00Z"
	case gitserver.Closed:
		out["state"] = "closed"
	}
	return out
}

// answer returns the body and the permission the request needs.
func (s *Stub) answer(r *http.Request) (body any, perm string, ok bool) {
	q := r.URL.Query()
	if r.URL.Path == "/user" {
		return obj{"login": "lydia"}, "", true
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/repos/"), "/")
	if len(parts) < 2 {
		return nil, "", false
	}
	path := parts[0] + "/" + parts[1]
	repo := s.w.Repos[path]
	if repo == nil {
		return nil, "", false
	}
	rest := strings.Join(parts[2:], "/")
	page := func(n int) (int, int) {
		per, _ := strconv.Atoi(q.Get("per_page"))
		if per == 0 {
			per = 30
		}
		from := 0
		if p, _ := strconv.Atoi(q.Get("page")); p > 1 {
			from = (p - 1) * per
		}
		return min(from, n), min(from+per, n)
	}
	switch {
	case rest == "":
		return obj{"default_branch": "main"}, "", true
	case rest == "branches":
		list := []obj{}
		if len(repo.Main) > 0 {
			list = append(list, obj{"name": "main", "commit": obj{"sha": repo.Main[0].SHA}})
		}
		for _, b := range repo.Branches {
			list = append(list, obj{"name": b.Name, "commit": obj{"sha": b.Head()}})
		}
		from, to := page(len(list))
		return list[from:to], gitserver.PermBranches, true
	case rest == "commits":
		all := history(repo, q.Get("sha"))
		if all == nil {
			return nil, gitserver.PermBranches, false
		}
		list := []obj{}
		from, to := page(len(all))
		for _, c := range all[from:to] {
			list = append(list, commit(c))
		}
		return list, gitserver.PermBranches, true
	case strings.HasPrefix(rest, "compare/"):
		_, head, _ := strings.Cut(strings.TrimPrefix(rest, "compare/"), "...")
		if q.Get("page") == "" || q.Get("page") == "1" {
			s.t.Errorf("stub: the first page of a comparison carries the code: %s", r.URL)
		}
		for _, b := range repo.Branches {
			if b.Head() == head {
				return obj{"ahead_by": len(b.Own), "merge_base_commit": obj{"sha": b.Base}, "commits": []obj{}}, gitserver.PermBranches, true
			}
		}
		return nil, gitserver.PermBranches, false
	case rest == "pulls":
		list := []obj{}
		for _, p := range repo.Pulls {
			if !p.Unlisted {
				list = append(list, pull(path, p))
			}
		}
		from, to := page(len(list))
		return list[from:to], gitserver.PermPulls, true
	case strings.HasPrefix(rest, "pulls/"):
		for _, p := range repo.Pulls {
			if strconv.Itoa(p.Number) == parts[3] {
				return pull(path, p), gitserver.PermPulls, true
			}
		}
		return nil, gitserver.PermPulls, false
	case rest == "actions/runs":
		runs := []obj{}
		switch repo.Tests[q.Get("head_sha")] {
		case gitserver.Passed:
			runs = append(runs, obj{"workflow_id": 1, "status": "completed", "conclusion": "success"})
		case gitserver.Failed:
			runs = append(runs, obj{"workflow_id": 1, "status": "completed", "conclusion": "failure"})
		case gitserver.Running:
			runs = append(runs, obj{"workflow_id": 1, "status": "in_progress"})
		}
		return obj{"workflow_runs": runs}, gitserver.PermRuns, true
	case strings.HasPrefix(rest, "commits/") && strings.HasSuffix(rest, "/status"):
		sha := strings.Split(rest, "/")[1]
		state := map[gitserver.Tests]string{gitserver.Passed: "success", gitserver.Failed: "failure", gitserver.Running: "pending"}[repo.Tests[sha]]
		if state == "" {
			return obj{"state": "pending", "total_count": 0}, gitserver.PermStatuses, true
		}
		return obj{"state": state, "total_count": 1}, gitserver.PermStatuses, true
	}
	return nil, "", false
}
