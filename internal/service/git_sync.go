package service

import (
	"context"
	"errors"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/gitserver"
	"github.com/menkar-dev/doska/internal/issue"
)

const (
	// per repository and round: branches read, test results, and open pull requests that left the latest list
	gitBranchesMax = 10
	gitTestsMax    = 20
	gitAskMax      = 10
	// a refused token is not offered again every round
	gitTokenRetry = time.Hour
)

type gitHub struct {
	key     string
	servers []GitServer
	kick    chan string // a project to read now

	mu        sync.Mutex
	notBefore map[string]time.Time // by token
	asked     map[int64]int        // the last number asked for, by connection
}

func newGitHub(key string, servers ...GitServer) *gitHub {
	return &gitHub{key: key, servers: servers, kick: make(chan string, 64), notBefore: map[string]time.Time{}, asked: map[int64]int{}}
}

// UseServers gives the service its way out; without a key no token is stored and nothing is read.
func (s *GitService) UseServers(key string, servers ...GitServer) { s.hub = newGitHub(key, servers...) }

func (s *GitService) server(id string) GitServer {
	for _, g := range s.hub.servers {
		if g.About().ID == id {
			return g
		}
	}
	return nil
}

func (s *GitService) pullURL(server, path string, number int) (string, string) {
	if g := s.server(server); g != nil {
		return g.PullURL(path, number)
	}
	return "", ""
}

// gitToken is an opened token and what a reading with it must still find stored.
type gitToken struct {
	id     string // for the waiting
	clear  string
	sealed string
	common bool
}

func (s *GitService) waiting(t *gitToken) bool {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	return s.now().Before(s.hub.notBefore[t.id])
}

func (s *GitService) wait(t *gitToken, until time.Time) {
	s.hub.mu.Lock()
	s.hub.notBefore[t.id] = until
	s.hub.mu.Unlock()
}

func (s *GitService) forgetWaits() {
	s.hub.mu.Lock()
	clear(s.hub.notBefore)
	s.hub.mu.Unlock()
}

func (s *GitService) kickRead(project string) {
	select {
	case s.hub.kick <- project:
	default: // the next round reads it
	}
}

// commonToken: nil without one; bad says that the stored one does not open.
func (s *GitService) commonToken(ctx context.Context, server string) (t *gitToken, stored *issue.GitServerToken, bad bool, err error) {
	stored, found, err := s.repo.GitServerToken(ctx, server)
	if err != nil || !found {
		return nil, nil, false, err
	}
	clear, err := issue.OpenGitToken(s.hub.key, issue.ServerTokenScope(server), stored.Token)
	if err != nil {
		return nil, stored, true, nil
	}
	return &gitToken{id: "server:" + server, clear: clear, sealed: stored.Token, common: true}, stored, false, nil
}

func (s *GitService) ownToken(ctx context.Context, project, server string) (t *gitToken, found, bad bool, err error) {
	sealed, found, err := s.repo.GitProjectToken(ctx, project, server)
	if err != nil || !found {
		return nil, false, false, err
	}
	clear, err := issue.OpenGitToken(s.hub.key, project, sealed)
	if err != nil {
		return nil, true, true, nil
	}
	return &gitToken{id: "project:" + project + ":" + server, clear: clear, sealed: sealed}, true, false, nil
}

// Start polls until the context ends; the channel closes once nothing of it touches the database.
func (s *GitService) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	if s.hub.key == "" {
		close(done)
		return done
	}
	go func() {
		defer close(done)
		t := time.NewTicker(issue.GitEvery)
		defer t.Stop()
		only := ""
		for {
			s.poll(ctx, only)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				only = ""
			case only = <-s.hub.kick:
			}
		}
	}()
	return done
}

// Poll reads every repository of every project.
func (s *GitService) Poll(ctx context.Context) {
	if s.hub.key != "" {
		s.poll(ctx, "")
	}
}

func (s *GitService) poll(ctx context.Context, only string) {
	for _, g := range s.hub.servers {
		if err := s.pollServer(ctx, g, only); err != nil && ctx.Err() == nil {
			log.Printf("git %s: %v", g.About().ID, err)
		}
	}
}

// pollServer returns only the board's own failures; the server's are stored for the settings.
func (s *GitService) pollServer(ctx context.Context, g GitServer, only string) error {
	id := g.About().ID
	projects, err := s.repo.GitRemoteProjects(ctx, id)
	if err != nil {
		return err
	}
	common, stored, badCommon, err := s.commonToken(ctx, id)
	if err != nil {
		return err
	}
	for _, project := range projects {
		if only != "" && project != only || ctx.Err() != nil {
			continue
		}
		if err := s.pollProject(ctx, g, project, common, stored, badCommon); err != nil {
			log.Printf("git %s %s: %v", id, project, err)
		}
	}
	return nil
}

func (s *GitService) pollProject(ctx context.Context, g GitServer, project string, common *gitToken, stored *issue.GitServerToken, badCommon bool) error {
	if archived, found, err := s.proj.ProjectState(ctx, project); err != nil || archived || !found {
		return err
	}
	server := g.About().ID
	own, hasOwn, badOwn, err := s.ownToken(ctx, project, server)
	if err != nil {
		return err
	}
	rows, err := s.repo.GitRemotes(ctx, project)
	if err != nil {
		return err
	}
	var units []*issue.GitUnit
	for _, u := range issue.FoldGitRemotes(rows) {
		// the path goes into addresses: what does not pass the connector is not asked
		if _, ok := g.ParseRepo(u.Path); ok && u.Server == server {
			units = append(units, u)
		}
	}
	var tokens []*gitToken
	for _, t := range []*gitToken{common, own} {
		if t != nil {
			tokens = append(tokens, t)
		}
	}
	allCommon := common != nil && len(units) > 0
	for _, u := range units {
		m := u.Rows[0]
		at := issue.GitReading{Project: project, Server: server, Path: m.Path, Repo: m.RepoID}
		if len(tokens) == 0 {
			if badCommon || badOwn {
				at.Common = badCommon
				if err := s.saveKeyError(ctx, project, server, m.Path); err != nil {
					return err
				}
			}
			continue
		}
		var out *gitResult
		for _, t := range tokens {
			if s.waiting(t) {
				allCommon = allCommon && !t.common
				continue
			}
			at.Token, at.Common = t.sealed, t.common
			if out, err = s.readRepo(ctx, g, t.clear, at, m); err != nil {
				return err
			}
			if out.limit != nil {
				s.wait(t, *out.limit)
			}
			if out.code == gitserver.ErrToken.Error() {
				s.wait(t, s.now().Add(gitTokenRetry))
			}
			if t.common && stored != nil {
				state := ""
				if out.code == gitserver.ErrToken.Error() {
					state = out.code
				}
				if state != stored.State && (state != "" || out.read) {
					if err := issue.SaveGitServerState(ctx, s.units, stored, state, ""); err != nil {
						return err
					}
					stored.State = state
				}
			}
			if !out.clean() && t.common {
				allCommon = false
				continue // the former token of the project may still read it
			}
			break
		}
		if ctx.Err() != nil {
			return nil
		}
		if out == nil {
			allCommon = false
			continue
		}
		if err := issue.SaveGitResult(ctx, s.units, at, out.read, out.code, out.missing); err != nil {
			return err
		}
	}
	if hasOwn && allCommon {
		return s.retireOwnToken(ctx, g, project, common, units)
	}
	return nil
}

// retireOwnToken removes the former token once the common one may read all that the repositories of the project hold.
func (s *GitService) retireOwnToken(ctx context.Context, g GitServer, project string, common *gitToken, units []*issue.GitUnit) error {
	for _, u := range units {
		access, err := g.Check(ctx, common.clear, u.Path)
		if err != nil || len(access.Missing) > 0 {
			return nil
		}
	}
	return issue.DropGitProjectToken(ctx, s.units, project, g.About().ID)
}

func (s *GitService) saveKeyError(ctx context.Context, project, server, path string) error {
	return issue.SaveGitAccess(ctx, s.units, project, server, path, "key", nil)
}

type gitResult struct {
	read    bool // something was read now
	code    string
	missing []string
	limit   *time.Time
}

func (r *gitResult) clean() bool { return r.code == "" && len(r.missing) == 0 }

// fail notes an error of the server and says whether to go on with this repository.
func (r *gitResult) fail(err error) bool {
	var missing gitserver.MissingError
	var limit gitserver.LimitError
	switch {
	case err == nil:
		return true
	case errors.As(err, &missing):
		if !slices.Contains(r.missing, missing.Permission) {
			r.missing = append(r.missing, missing.Permission)
		}
		return true
	case errors.As(err, &limit):
		r.code, r.limit = limit.Error(), &limit.Until
	default:
		r.code = gitErrorCode(err)
	}
	return false
}

func gitErrorCode(err error) string {
	for _, known := range []error{gitserver.ErrToken, gitserver.ErrNotFound, gitserver.ErrNetwork} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return gitserver.ErrNetwork.Error()
}

// readRepo returns an error only for the board's own failures.
func (s *GitService) readRepo(ctx context.Context, g GitServer, token string, at issue.GitReading, m issue.GitRemoteRow) (*gitResult, error) {
	out := &gitResult{}
	pulls, failed := g.Pulls(ctx, token, at.Path)
	var kept []issue.GitPull
	goOn := out.fail(failed)
	// a list that came is applied even when the limit is nearly spent
	if pulls != nil {
		out.read = true
		if goOn {
			older, err := s.openBeyond(ctx, g, token, at, pulls, out)
			if err != nil {
				return nil, err
			}
			pulls = append(pulls, older...)
			goOn = out.code == ""
		}
		list := make([]issue.GitPull, len(pulls))
		for i, p := range pulls {
			list[i] = issue.GitPull{Number: p.Number, Title: p.Title, State: p.State, Head: p.Head, Branch: p.Branch, Trusted: p.Trusted}
		}
		var err error
		if kept, err = issue.ApplyGitPulls(ctx, s.units, at, list); err != nil {
			return nil, err
		}
	}
	if !goOn {
		return out, nil
	}
	known, err := s.repo.GitHeads(ctx, at.Repo)
	if err != nil {
		return nil, err
	}
	branches, failed := g.Branches(ctx, token, at.Path, known, gitBranchesMax)
	goOn = out.fail(failed)
	out.read = out.read || failed == nil
	if err := issue.ApplyGitBranches(ctx, s.units, at, branches); err != nil {
		return nil, err
	}
	if !goOn {
		return out, nil
	}
	return out, s.readTests(ctx, g, token, at, m, kept, out)
}

func (s *GitService) readTests(ctx context.Context, g GitServer, token string, at issue.GitReading, m issue.GitRemoteRow, kept []issue.GitPull, out *gitResult) error {
	// open ones first: their results still change
	slices.SortStableFunc(kept, func(a, b issue.GitPull) int {
		open := func(p issue.GitPull) int {
			if p.State == gitserver.Open {
				return 0
			}
			return 1
		}
		return open(a) - open(b)
	})
	asked := 0
	for _, p := range kept {
		if p.State != gitserver.Open && p.Tests != "" || asked == gitTestsMax {
			continue
		}
		asked++
		tests, failed := g.Tests(ctx, token, at.Path, p.Head)
		var missing gitserver.MissingError
		if failed != nil && !errors.As(failed, &missing) {
			out.fail(failed)
			return nil
		}
		out.fail(failed)
		if string(tests) != p.Tests {
			p.Tests = string(tests)
			if err := issue.SaveGitTests(ctx, s.units, at, p); err != nil {
				return err
			}
		}
	}
	// no result was asked for: a permission noted as lacking is asked about again, so that a repaired token shows
	if asked == 0 && slices.ContainsFunc(m.Missing, testPermission) {
		access, failed := g.Check(ctx, token, at.Path)
		if out.fail(failed) {
			for _, p := range access.Missing {
				if testPermission(p) {
					out.fail(gitserver.MissingError{Permission: p})
				}
			}
		}
	}
	return nil
}

func testPermission(p string) bool { return p == gitserver.PermRuns || p == gitserver.PermStatuses }

// openBeyond asks by number for the pull requests kept as open that left the latest list, a few a round in turn.
func (s *GitService) openBeyond(ctx context.Context, g GitServer, token string, at issue.GitReading, read []gitserver.Pull, result *gitResult) (out []gitserver.Pull, err error) {
	open, err := s.repo.GitOpenPulls(ctx, at.Repo)
	if err != nil {
		return nil, err
	}
	open = slices.DeleteFunc(open, func(n int) bool {
		return slices.ContainsFunc(read, func(p gitserver.Pull) bool { return p.Number == n })
	})
	s.hub.mu.Lock()
	after := s.hub.asked[at.Repo]
	s.hub.mu.Unlock()
	next := slices.IndexFunc(open, func(n int) bool { return n > after })
	if next > 0 {
		open = append(open[next:], open[:next]...)
	}
	for _, n := range open[:min(len(open), gitAskMax)] {
		p, failed := g.Pull(ctx, token, at.Path, n)
		gone := errors.Is(failed, gitserver.ErrNotFound)
		if gone {
			if err := issue.DropGonePull(ctx, s.units, at, n); err != nil {
				return nil, err
			}
		} else if p.Number == n {
			out = append(out, p)
		}
		s.hub.mu.Lock()
		s.hub.asked[at.Repo] = n
		s.hub.mu.Unlock()
		if failed != nil && !gone && !result.fail(failed) {
			break
		}
	}
	return out, nil
}
