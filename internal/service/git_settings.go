package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/gitserver"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// the server a request without one means
const gitDefaultServer = "github"

// a check of a token asks every repository; it must not outlast the request
const gitCheckTime = 30 * time.Second

// List is what an administrator of the project sees: its repositories and the state of the tokens.
func (s *GitService) List(ctx context.Context, project string) (*GitSettingsDTO, error) {
	if err := s.Require(ctx, project); err != nil {
		return nil, err
	}
	rows, err := s.repo.GitRemotes(ctx, project)
	if err != nil {
		return nil, err
	}
	units := issue.FoldGitRemotes(rows)
	out := &GitSettingsDTO{Repos: []GitRepoDTO{}, Servers: []GitProjectServerDTO{}}
	token := map[string]bool{}
	for _, g := range s.hub.servers {
		v, err := s.projectServer(ctx, g, project, units)
		if err != nil {
			return nil, err
		}
		token[v.ID] = v.Token != "none" && !v.Refused
		out.Servers = append(out.Servers, *v)
	}
	// without a connector the list still shows what is connected
	for _, u := range units {
		out.Repos = append(out.Repos, s.repoDTO(u, token[u.Server]))
	}
	return out, nil
}

func (s *GitService) repoDTO(u *issue.GitUnit, token bool) GitRepoDTO {
	m := u.Rows[0]
	d := GitRepoDTO{ID: m.RepoID, Name: u.Name(), Host: m.Host, CreatedAt: m.CreatedAt, From: []string{}}
	for _, x := range u.Rows {
		d.LastAt = max(d.LastAt, x.LastAt)
		d.Committed = d.Committed || x.CommittedAt != ""
		if x.Host != "" {
			d.Host = x.Host
		}
	}
	hook := slices.ContainsFunc(u.Rows, func(x issue.GitRemoteRow) bool { return x.Hook && (x.Name != "" || u.Path == "") })
	if u.Path == "" {
		d.From = append(d.From, "hook")
		d.ReadAt, d.QuietDays = d.LastAt, issue.GitQuietDays(d.LastAt, s.now())
		switch {
		case d.QuietDays > 0:
			d.State = "quiet"
		case !d.Committed:
			d.State = "waiting"
		default:
			d.State = "ok"
		}
		if g := s.server(m.Server); g != nil && m.Suggested != "" {
			if path, ok := g.ParseRepo(m.Suggested); ok {
				d.Server, d.Suggested = m.Server, path
			}
		}
		return d
	}
	d.Server, d.Path, d.ReadAt = u.Server, u.Path, m.CheckedAt
	d.From = append(d.From, "server")
	if hook {
		d.From = append(d.From, "hook")
	}
	if g := s.server(u.Server); g != nil {
		d.URL = g.RepoURL(u.Path)
	}
	lacks := func(p string) bool { return slices.Contains(m.Missing, p) }
	switch {
	case !token:
		d.State = "waiting"
	case m.Error == gitserver.ErrNotFound.Error() && m.CheckedAt == "":
		d.State = "not_found"
	case m.Error == gitserver.ErrNotFound.Error() || lacks(gitserver.PermBranches) && lacks(gitserver.PermPulls):
		d.State = "denied"
	case m.Error != "":
		d.State = "waiting"
	case m.CheckedAt == "":
		d.State = "waiting"
	case lacks(gitserver.PermPulls):
		d.State = "no_pulls"
	case lacks(gitserver.PermBranches):
		d.State = "no_branches"
	case len(m.Missing) > 0:
		d.State = "no_tests"
	default:
		d.State = "ok"
	}
	return d
}

// missingOf lists the permissions the reading found lacking, in the order of the server.
func missingOf(about gitserver.About, units []*issue.GitUnit) []GitPermissionDTO {
	var out []GitPermissionDTO
	for _, p := range about.Permissions {
		if slices.ContainsFunc(units, func(u *issue.GitUnit) bool { return slices.Contains(u.Rows[0].Missing, p.ID) }) {
			out = append(out, GitPermissionDTO{ID: p.ID, Name: p.Name, Allowed: "no"})
		}
	}
	return out
}

func (s *GitService) projectServer(ctx context.Context, g GitServer, project string, all []*issue.GitUnit) (*GitProjectServerDTO, error) {
	about := g.About()
	v := &GitProjectServerDTO{ID: about.ID, Name: about.Name, Token: "none", Available: s.hub.key != "", NewTokenURL: about.NewTokenURL}
	var units []*issue.GitUnit
	for _, u := range all {
		if u.Path != "" && u.Server == about.ID {
			units = append(units, u)
			v.AsOf = max(v.AsOf, u.Rows[0].CheckedAt)
			v.Refused = v.Refused || u.Rows[0].Error == gitserver.ErrToken.Error()
		}
	}
	common, found, err := s.repo.GitServerToken(ctx, about.ID)
	if err != nil {
		return nil, err
	}
	_, own, err := s.repo.GitProjectToken(ctx, project, about.ID)
	if err != nil {
		return nil, err
	}
	switch {
	case found:
		v.Token = "common"
		v.Refused = v.Refused || common.State == gitserver.ErrToken.Error() && !own
		if v.Available {
			_, err := issue.OpenGitToken(s.hub.key, issue.ServerTokenScope(about.ID), common.Token)
			v.KeyError = err != nil
		}
	case own:
		v.Token = "own"
		v.KeyError = slices.ContainsFunc(units, func(u *issue.GitUnit) bool { return u.Rows[0].Error == "key" })
	}
	if v.Token != "none" {
		v.Missing = missingOf(about, units)
	}
	if !CanManageTokens(ctx) {
		users, err := s.users.Users(ctx)
		if err != nil {
			return nil, err
		}
		for _, u := range users {
			if !u.Disabled && issue.GlobalAdmin(u.Role, u.Kind) {
				name := u.Name
				if name == "" {
					name = u.Username
				}
				v.Admins = append(v.Admins, name)
			}
		}
	}
	return v, nil
}

// Add gives the project a repository of a git server. @input is a path or a link; a token, when given, becomes the
// common one, which only a global administrator may set.
func (s *GitService) Add(ctx context.Context, project, server, input, token, author string) (int64, error) {
	if err := s.Require(ctx, project); err != nil {
		return 0, err
	}
	if server == "" {
		server = gitDefaultServer
	}
	g := s.server(server)
	if g == nil {
		return 0, i18n.Invalid("err.git.server")
	}
	name := g.About().Name
	if s.hub.key == "" {
		return 0, i18n.Invalid("err.git.no_key")
	}
	path, ok := g.ParseRepo(input)
	if !ok {
		return 0, i18n.Invalid("err.git.repo_path", name)
	}
	if token != "" {
		if err := s.SetToken(ctx, server, token, author); err != nil {
			return 0, err
		}
	}
	common, _, _, err := s.commonToken(ctx, server)
	if err != nil {
		return 0, err
	}
	use := common
	if use == nil {
		if use, _, _, err = s.ownToken(ctx, project, server); err != nil {
			return 0, err
		}
	}
	if use == nil {
		return 0, i18n.Invalid("err.git.no_token", name)
	}
	// a name that does not answer is refused at once; anything else is for the reading to show
	access, checked := g.Check(ctx, use.clear, path)
	if errors.Is(checked, gitserver.ErrNotFound) {
		return 0, i18n.Invalid("err.git.not_found")
	}
	id, err := issue.AddGitRemote(ctx, s.units, project, server, path, author)
	if err != nil {
		return 0, err
	}
	if checked == nil && len(access.Missing) > 0 {
		if err := issue.SaveGitAccess(ctx, s.units, project, server, path, "", access.Missing); err != nil {
			return 0, err
		}
	}
	s.kickRead(project)
	return id, nil
}

// ReadSuggested starts reading the repository the hook of a connection named.
func (s *GitService) ReadSuggested(ctx context.Context, project string, repo int64, author string) error {
	if err := s.Require(ctx, project); err != nil {
		return err
	}
	if err := issue.ReadSuggestedGitRemote(ctx, s.units, project, repo, author); err != nil {
		return err
	}
	s.kickRead(project)
	return nil
}

// CanManageTokens: a global administrator signed in personally. The shared token, open mode and agents may not.
func CanManageTokens(ctx context.Context) bool {
	p, a := issue.PrincipalOf(ctx), ActorOf(ctx)
	return p != nil && p.Admin && (a.Via == ViaUI || a.Via == ViaREST) && issue.AgentSessionOf(ctx) == 0
}

func (s *GitService) adminServer(ctx context.Context, server string) (GitServer, error) {
	if !CanManageTokens(ctx) {
		return nil, i18n.Forbidden("err.git.token_person")
	}
	g := s.server(server)
	if g == nil {
		return nil, i18n.Invalid("err.git.server")
	}
	return g, nil
}

// SetToken stores the common token of a server; it is never given back.
func (s *GitService) SetToken(ctx context.Context, server, token, author string) error {
	g, err := s.adminServer(ctx, server)
	if err != nil {
		return err
	}
	if s.hub.key == "" {
		return i18n.Invalid("err.git.no_key")
	}
	token = strings.TrimSpace(token)
	name := g.About().Name
	if !g.ValidToken(token) {
		return i18n.Invalid("err.git.token_form", name)
	}
	access, err := g.Check(ctx, token, "")
	if errors.Is(err, gitserver.ErrToken) {
		return i18n.Invalid("err.git.token_refused", name)
	}
	if err := issue.SaveGitServerToken(ctx, s.units, s.hub.key, server, token, gitExpires(access), author); err != nil {
		return err
	}
	s.forgetWaits()
	if err := s.checkRepos(ctx, g, token); err != nil {
		return err
	}
	s.kickRead("")
	return nil
}

func gitExpires(a gitserver.Access) string {
	if a.Expires.IsZero() {
		return ""
	}
	return a.Expires.UTC().Format(issue.TimeLayout)
}

func (s *GitService) DropToken(ctx context.Context, server, author string) error {
	if _, err := s.adminServer(ctx, server); err != nil {
		return err
	}
	return issue.DropGitServerToken(ctx, s.units, server, author)
}

// CheckToken asks again what the common token may read.
func (s *GitService) CheckToken(ctx context.Context, server string) error {
	g, err := s.adminServer(ctx, server)
	if err != nil {
		return err
	}
	common, stored, bad, err := s.commonToken(ctx, server)
	if err != nil || bad || common == nil {
		if err == nil {
			err = i18n.Invalid("err.git.no_token", g.About().Name)
		}
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, gitCheckTime)
	defer cancel()
	access, failed := g.Check(ctx, common.clear, "")
	state := ""
	if errors.Is(failed, gitserver.ErrToken) {
		state = gitserver.ErrToken.Error()
	} else if failed != nil {
		return i18n.Invalid("err.git.unreachable", g.About().Name)
	}
	if err := issue.SaveGitServerState(ctx, s.units, stored, state, gitExpires(access)); err != nil {
		return err
	}
	s.forgetWaits()
	if state == "" {
		if err := s.checkRepos(ctx, g, common.clear); err != nil {
			return err
		}
		s.kickRead("")
	}
	return nil
}

// checkRepos notes what the token may read of every repository; it stops quietly when the server stops answering.
func (s *GitService) checkRepos(ctx context.Context, g GitServer, token string) error {
	server := g.About().ID
	projects, err := s.repo.GitRemoteProjects(ctx, server)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, gitCheckTime)
	defer cancel()
	for _, project := range projects {
		if archived, found, err := s.proj.ProjectState(ctx, project); err != nil || archived || !found {
			if err != nil {
				return nil
			}
			continue
		}
		rows, err := s.repo.GitRemotes(ctx, project)
		if err != nil {
			return nil
		}
		for _, u := range issue.FoldGitRemotes(rows) {
			if _, ok := g.ParseRepo(u.Path); !ok || u.Server != server {
				continue
			}
			access, failed := g.Check(ctx, token, u.Path)
			code := ""
			switch {
			case errors.Is(failed, gitserver.ErrNotFound):
				code = gitserver.ErrNotFound.Error()
			case failed != nil:
				return nil
			}
			if err := issue.SaveGitAccess(ctx, s.units, project, server, u.Path, code, access.Missing); err != nil {
				return nil
			}
		}
	}
	return nil
}

// Servers is the workspace section: one token per server.
func (s *GitService) Servers(ctx context.Context) ([]GitServerDTO, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	out := []GitServerDTO{}
	for _, g := range s.hub.servers {
		about := g.About()
		v := GitServerDTO{ID: about.ID, Name: about.Name, State: "none", Available: s.hub.key != "", Manage: CanManageTokens(ctx), NewTokenURL: about.NewTokenURL,
			TokensURL: about.TokensURL, Permissions: []GitPermissionDTO{}}
		stored, found, err := s.repo.GitServerToken(ctx, about.ID)
		if err != nil {
			return nil, err
		}
		var units []*issue.GitUnit
		projects, err := s.repo.GitRemoteProjects(ctx, about.ID)
		if err != nil {
			return nil, err
		}
		for _, project := range projects {
			rows, err := s.repo.GitRemotes(ctx, project)
			if err != nil {
				return nil, err
			}
			for _, u := range issue.FoldGitRemotes(rows) {
				if u.Path != "" && u.Server == about.ID {
					units = append(units, u)
				}
			}
		}
		read := slices.ContainsFunc(units, func(u *issue.GitUnit) bool { return u.Rows[0].CheckedAt != "" || len(u.Rows[0].Missing) > 0 })
		lacking := missingOf(about, units)
		for _, p := range about.Permissions {
			d := GitPermissionDTO{ID: p.ID, Name: p.Name}
			if found && read {
				d.Allowed = "yes"
				if slices.ContainsFunc(lacking, func(x GitPermissionDTO) bool { return x.ID == p.ID }) {
					d.Allowed = "no"
				}
			}
			v.Permissions = append(v.Permissions, d)
		}
		if found {
			v.State, v.Expires = "works", stored.Expires
			switch {
			case stored.State == gitserver.ErrToken.Error():
				v.State = "refused"
			case len(lacking) > 0:
				v.State = "partial"
			}
			if v.Available {
				_, err := issue.OpenGitToken(s.hub.key, issue.ServerTokenScope(about.ID), stored.Token)
				v.KeyError = err != nil
			}
		} else {
			own, err := s.repo.GitProjectTokens(ctx, about.ID)
			if err != nil {
				return nil, err
			}
			v.OwnProjects = own
		}
		out = append(out, v)
	}
	return out, nil
}
