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

// test results asked for in one repository and poll
const gitHubTestsMax = 20

type gitPoller struct {
	client *github.Client
	key    string
	kick   chan struct{}

	mu        sync.Mutex
	notBefore map[string]time.Time
}

// UseGitHub gives the service its way out; without a key nothing is stored and nothing is polled.
func (s *GitService) UseGitHub(client *github.Client, key string) {
	s.hub = &gitPoller{client: client, key: key, kick: make(chan struct{}, 1), notBefore: map[string]time.Time{}}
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
	out := &GitHubDTO{Available: s.gitHubKey() != "", Repos: []string{}}
	set, found, err := s.repo.GitHubSetting(ctx, project)
	if err != nil {
		return nil, err
	}
	if found {
		out.Enabled, out.CheckedAt, out.Error = true, set.CheckedAt, set.Error
	}
	remotes, err := s.repo.GitRemotes(ctx, project)
	if err != nil {
		return nil, err
	}
	for _, m := range remotes {
		if !slices.Contains(out.Repos, m.GitHub) {
			out.Repos = append(out.Repos, m.GitHub)
		}
	}
	return out, nil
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
	select {
	case s.hub.kick <- struct{}{}:
	default:
	}
	return nil
}

func (s *GitService) DisableGitHub(ctx context.Context, project, author string) error {
	if err := s.Require(ctx, project); err != nil {
		return err
	}
	return issue.DisableGitHub(ctx, s.units, project, author)
}

// Loop polls until the context ends; a saved token is read at once.
func (s *GitService) Loop(ctx context.Context) {
	if s.gitHubKey() == "" {
		return
	}
	t := time.NewTicker(issue.GitHubEvery)
	defer t.Stop()
	for {
		s.Poll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.hub.kick:
		}
	}
}

// Poll reads every project that has GitHub on.
func (s *GitService) Poll(ctx context.Context) {
	if s.gitHubKey() == "" {
		return
	}
	all, err := s.repo.GitHubSettings(ctx)
	if err != nil {
		log.Printf("github: %v", err)
		return
	}
	for _, set := range all {
		s.hub.mu.Lock()
		wait := s.now().Before(s.hub.notBefore[set.Project])
		s.hub.mu.Unlock()
		if wait || ctx.Err() != nil {
			continue
		}
		if err := s.pollProject(ctx, set); err != nil {
			log.Printf("github %s: %v", set.Project, err)
		}
	}
}

// pollProject returns only the board's own failures; GitHub's are stored for the settings.
func (s *GitService) pollProject(ctx context.Context, set *issue.GitHubSetting) error {
	if archived, found, err := s.proj.ProjectState(ctx, set.Project); err != nil || archived || !found {
		return err
	}
	token, err := issue.OpenGitHubToken(s.hub.key, set.Project, set.Token)
	if err != nil {
		return issue.SaveGitHubResult(ctx, s.units, set, "key")
	}
	remotes, err := s.repo.GitRemotes(ctx, set.Project)
	if err != nil {
		return err
	}
	code := ""
	seen := map[string]bool{} // two clones of one repository are read once
	for _, m := range remotes {
		if seen[strings.ToLower(m.GitHub)] || !issue.GitRemote(m.GitHub) {
			continue
		}
		seen[strings.ToLower(m.GitHub)] = true
		failed, err := s.pollRepo(ctx, set, token, m)
		if err != nil {
			return err
		}
		if failed == nil {
			continue
		}
		code = failed.Error()
		if limit := (github.LimitError{}); errors.As(failed, &limit) {
			s.hub.mu.Lock()
			s.hub.notBefore[set.Project] = limit.Until
			s.hub.mu.Unlock()
		}
		// a repository out of reach leaves the others readable
		if !errors.Is(failed, github.ErrMissing) && !errors.Is(failed, github.ErrAccess) {
			break
		}
	}
	return issue.SaveGitHubResult(ctx, s.units, set, code)
}

func (s *GitService) pollRepo(ctx context.Context, set *issue.GitHubSetting, token string, m issue.GitRemoteRow) (failed, err error) {
	read, failed := s.hub.client.Pulls(ctx, token, m.GitHub)
	// the answer is read even when the limit is nearly spent
	if read == nil {
		return failed, nil
	}
	pulls := make([]issue.GitPull, len(read))
	for i, p := range read {
		pulls[i] = issue.GitPull{Number: p.Number, Title: p.Title, State: "open", Head: p.Head.SHA}
		switch {
		case p.Merged != "":
			pulls[i].State = "merged"
		case p.State == "closed":
			pulls[i].State = "closed"
		}
		// a fork's branch is not the branch the hooks reported
		if p.Head.Repo != nil && strings.EqualFold(p.Head.Repo.FullName, m.GitHub) {
			pulls[i].Branch = p.Head.Ref
		}
	}
	kept, err := issue.ApplyGitPulls(ctx, s.units, set, m.RepoID, pulls)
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
			if err := issue.SaveGitTests(ctx, s.units, set, m.RepoID, p); err != nil {
				return nil, err
			}
		}
	}
	return nil, nil
}
