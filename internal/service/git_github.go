package service

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/github"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

const (
	// per repository and round: test results, and open pull requests that left the latest list
	gitHubTestsMax = 20
	gitHubAskMax   = 10
	// a refused token is not offered again every round
	gitHubTokenRetry = time.Hour
)

type gitPoller struct {
	client *github.Client
	key    string
	kick   chan string // a project to read now

	mu        sync.Mutex
	notBefore map[string]time.Time
	asked     map[int64]int // the last number asked for, by connection
}

// UseGitHub gives the service its way out; without a key nothing is stored and nothing is polled.
func (s *GitService) UseGitHub(client *github.Client, key string) {
	s.hub = &gitPoller{client: client, key: key, kick: make(chan string, 64), notBefore: map[string]time.Time{}, asked: map[int64]int{}}
}

func (s *GitService) gitHubKey() string {
	if s.hub == nil {
		return ""
	}
	return s.hub.key
}

func (s *GitService) GitHub(ctx context.Context, project string) (*GitHubDTO, error) {
	if err := s.Require(ctx, project); err != nil {
		return nil, err
	}
	out := &GitHubDTO{Available: s.gitHubKey() != "", Repos: []GitHubRepoDTO{}}
	set, found, err := s.repo.GitHubSetting(ctx, project)
	if err != nil {
		return nil, err
	}
	out.Enabled = found
	if found && out.Available {
		if _, err := issue.OpenGitHubToken(s.hub.key, project, set.Token); err != nil {
			out.Error = "key"
		}
	}
	remotes, err := s.repo.GitRemotes(ctx, project)
	if err != nil {
		return nil, err
	}
	for _, m := range remotes {
		// a token nobody has used names nothing
		if m.RepoName == "" && m.Suggested == "" && m.GitHub == "" {
			continue
		}
		if m.Error == github.ErrToken.Error() {
			out.Error = m.Error
		}
		out.Repos = append(out.Repos, GitHubRepoDTO{ID: m.RepoID, Name: m.RepoName, GitHub: m.GitHub,
			Suggested: m.Suggested, CheckedAt: m.CheckedAt, Error: m.Error})
	}
	return out, nil
}

// ConfirmGitHubRepo sets the repository a connection is read from.
func (s *GitService) ConfirmGitHubRepo(ctx context.Context, project string, repo int64, name, author string) error {
	if err := s.Require(ctx, project); err != nil {
		return err
	}
	if err := issue.ConfirmGitHubRepo(ctx, s.units, project, repo, name, author); err != nil {
		return err
	}
	s.kickGitHub(project)
	return nil
}

func (s *GitService) kickGitHub(project string) {
	if s.hub == nil {
		return
	}
	select {
	case s.hub.kick <- project:
	default: // the next round reads it
	}
}

func (s *GitService) EnableGitHub(ctx context.Context, project, token, author string) error {
	if err := s.Require(ctx, project); err != nil {
		return err
	}
	if s.gitHubKey() == "" {
		return i18n.Invalid("err.git.github_key")
	}
	if err := issue.EnableGitHub(ctx, s.units, s.hub.key, project, token, author); err != nil {
		return err
	}
	s.hub.mu.Lock()
	delete(s.hub.notBefore, project)
	s.hub.mu.Unlock()
	s.kickGitHub(project)
	return nil
}

func (s *GitService) DisableGitHub(ctx context.Context, project, author string) error {
	if err := s.Require(ctx, project); err != nil {
		return err
	}
	return issue.DisableGitHub(ctx, s.units, project, author)
}

// Start polls until the context ends; the channel closes once nothing of it touches the database.
func (s *GitService) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	if s.gitHubKey() == "" {
		close(done)
		return done
	}
	go func() {
		defer close(done)
		t := time.NewTicker(issue.GitHubEvery)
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

// Poll reads every project that has GitHub on.
func (s *GitService) Poll(ctx context.Context) {
	if s.gitHubKey() != "" {
		s.poll(ctx, "")
	}
}

func (s *GitService) poll(ctx context.Context, only string) {
	all, err := s.repo.GitHubSettings(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("github: %v", err)
		}
		return
	}
	for _, set := range all {
		s.hub.mu.Lock()
		wait := s.now().Before(s.hub.notBefore[set.Project])
		s.hub.mu.Unlock()
		if wait || only != "" && set.Project != only || ctx.Err() != nil {
			continue
		}
		if err := s.pollProject(ctx, set); err != nil && ctx.Err() == nil {
			log.Printf("github %s: %v", set.Project, err)
		}
	}
}

// pollProject returns only the board's own failures; GitHub's are stored for the settings.
func (s *GitService) pollProject(ctx context.Context, set *issue.GitHubSetting) error {
	if archived, found, err := s.proj.ProjectState(ctx, set.Project); err != nil || archived || !found {
		return err
	}
	// what stops every repository of the project
	var stop error
	token, err := issue.OpenGitHubToken(s.hub.key, set.Project, set.Token)
	if err != nil {
		stop = errors.New("key")
	}
	remotes, err := s.repo.GitRemotes(ctx, set.Project)
	if err != nil {
		return err
	}
	seen := map[string]bool{} // two clones of one repository are read once
	for _, m := range remotes {
		if seen[strings.ToLower(m.GitHub)] || !issue.GitRemote(m.GitHub) {
			continue
		}
		seen[strings.ToLower(m.GitHub)] = true
		failed := stop
		if stop == nil {
			if failed, err = s.pollRepo(ctx, set, token, m); err != nil {
				return err
			}
		}
		if ctx.Err() != nil {
			return nil
		}
		code := ""
		if failed != nil {
			code = failed.Error()
			limit := github.LimitError{}
			switch {
			case errors.As(failed, &limit):
				s.wait(set.Project, limit.Until)
				stop = failed
			case errors.Is(failed, github.ErrToken):
				s.wait(set.Project, s.now().Add(gitHubTokenRetry))
				stop = failed
			}
		}
		if err := issue.SaveGitHubResult(ctx, s.units, set, m, code); err != nil {
			return err
		}
	}
	return nil
}

func (s *GitService) wait(project string, until time.Time) {
	s.hub.mu.Lock()
	s.hub.notBefore[project] = until
	s.hub.mu.Unlock()
}

func (s *GitService) pollRepo(ctx context.Context, set *issue.GitHubSetting, token string, m issue.GitRemoteRow) (failed, err error) {
	read, failed := s.hub.client.Pulls(ctx, token, m.GitHub)
	// the answer is read even when the limit is nearly spent
	if read == nil {
		return failed, nil
	}
	if failed == nil {
		var older []github.Pull
		if older, failed, err = s.openBeyond(ctx, set, token, m, read); err != nil {
			return nil, err
		}
		read = append(read, older...)
	}
	pulls := make([]issue.GitPull, len(read))
	for i, p := range read {
		pulls[i] = gitHubPull(p, m.GitHub)
	}
	kept, err := issue.ApplyGitPulls(ctx, s.units, set, m, pulls)
	if err != nil || failed != nil {
		return failed, err
	}
	// open ones first: their results still change
	slices.SortStableFunc(kept, func(a, b issue.GitPull) int {
		open := func(p issue.GitPull) int {
			if p.State == "open" {
				return 0
			}
			return 1
		}
		return open(a) - open(b)
	})
	asked := 0
	for _, p := range kept {
		if p.State != "open" && p.Tests != "" || asked == gitHubTestsMax {
			continue
		}
		asked++
		tests, failed := s.hub.client.Tests(ctx, token, m.GitHub, p.Head)
		if failed != nil {
			return failed, nil
		}
		if string(tests) != p.Tests {
			p.Tests = string(tests)
			if err := issue.SaveGitTests(ctx, s.units, set, m, p); err != nil {
				return nil, err
			}
		}
	}
	return nil, nil
}

// openBeyond asks by number for the pull requests kept as open that left the latest list, a few a round in turn.
func (s *GitService) openBeyond(ctx context.Context, set *issue.GitHubSetting, token string, m issue.GitRemoteRow, read []github.Pull) (out []github.Pull, failed, err error) {
	open, err := s.repo.GitOpenPulls(ctx, m.RepoID)
	if err != nil {
		return nil, nil, err
	}
	open = slices.DeleteFunc(open, func(n int) bool {
		return slices.ContainsFunc(read, func(p github.Pull) bool { return p.Number == n })
	})
	s.hub.mu.Lock()
	after := s.hub.asked[m.RepoID]
	s.hub.mu.Unlock()
	next := slices.IndexFunc(open, func(n int) bool { return n > after })
	if next > 0 {
		open = append(open[next:], open[:next]...)
	}
	for _, n := range open[:min(len(open), gitHubAskMax)] {
		p, failed := s.hub.client.Pull(ctx, token, m.GitHub, n)
		if errors.Is(failed, github.ErrMissing) {
			if err := issue.DropGonePull(ctx, s.units, set, m, n); err != nil {
				return nil, nil, err
			}
		} else if p.Number == n {
			out = append(out, p)
		}
		s.hub.mu.Lock()
		s.hub.asked[m.RepoID] = n
		s.hub.mu.Unlock()
		if failed != nil && !errors.Is(failed, github.ErrMissing) {
			return out, failed, nil
		}
	}
	return out, nil, nil
}

func gitHubPull(p github.Pull, repo string) issue.GitPull {
	out := issue.GitPull{Number: p.Number, Title: p.Title, State: "open", Head: p.Head.SHA}
	switch {
	case p.Merged != "":
		out.State = "merged"
	case p.State == "closed":
		out.State = "closed"
	}
	// anyone may open a pull request from a fork and name any issue in it; a fork's branch is also not the branch
	// the hooks reported
	if p.Head.Repo != nil && strings.EqualFold(p.Head.Repo.FullName, repo) {
		out.Branch, out.Trusted = p.Head.Ref, true
	} else {
		out.Trusted = p.Association == "OWNER" || p.Association == "MEMBER" || p.Association == "COLLABORATOR"
	}
	return out
}
