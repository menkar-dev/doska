package service

import (
	"slices"

	"github.com/menkar-dev/doska/internal/issue"
)

// GitRepoDTO is a repository of a project: what a server is read for, what a hook reports, or both.
type GitRepoDTO struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Server string `json:"server,omitempty"`
	Path   string `json:"path,omitempty"` // the repository read from the server
	URL    string `json:"url,omitempty"`
	// ok, waiting, denied, not_found, no_branches, no_pulls, no_tests, quiet
	State     string   `json:"state"`
	ReadAt    string   `json:"read_at,omitempty"`
	From      []string `json:"from"` // server, hook
	Host      string   `json:"host"`
	CreatedAt string   `json:"created_at"`
	LastAt    string   `json:"last_at,omitempty"`
	Committed bool     `json:"has_commits"`
	QuietDays int      `json:"quiet_days,omitempty"`
	// Suggested is the path the hook saw; reading it takes an administrator.
	Suggested string `json:"suggested,omitempty"`
}

// GitSettingsDTO is the list of a project with what is known of its git servers.
type GitSettingsDTO struct {
	Repos   []GitRepoDTO          `json:"items"`
	Servers []GitProjectServerDTO `json:"servers"`
}

type GitProjectServerDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// common, own (the former token of the project) or none
	Token string `json:"token"`
	// the server does not accept the token; AsOf is when something was read last
	Refused bool   `json:"token_refused,omitempty"`
	AsOf    string `json:"as_of,omitempty"`
	// permissions the token lacks, as far as the reading told
	Missing []GitPermissionDTO `json:"missing,omitempty"`
	// Available: the board has a key to keep tokens with; KeyError: the stored one does not open with it
	Available   bool     `json:"available"`
	KeyError    bool     `json:"key_error,omitempty"`
	NewTokenURL string   `json:"new_token_url,omitempty"`
	Admins      []string `json:"admins,omitempty"`
}

type GitPermissionDTO struct {
	ID   string `json:"id"`   // branches, pulls, runs, statuses
	Name string `json:"name"` // as the server calls it
	// yes, no, or "" while nothing was read with the token
	Allowed string `json:"allowed,omitempty"`
}

// GitServerDTO is what a global administrator sees of a server.
type GitServerDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// none, works, partial, refused
	State       string             `json:"state"`
	Expires     string             `json:"expires,omitempty"`
	Permissions []GitPermissionDTO `json:"permissions"`
	// projects still reading with a token of their own
	OwnProjects []string `json:"own_token_projects,omitempty"`
	Available   bool     `json:"available"`
	KeyError    bool     `json:"key_error,omitempty"`
	NewTokenURL string   `json:"new_token_url,omitempty"`
	TokensURL   string   `json:"tokens_url,omitempty"`
	// Manage: the caller may set and delete the token
	Manage bool `json:"manage"`
}

type GitTokenDTO struct {
	ID    int64  `json:"id"`
	Token string `json:"token"`
}

type TaskGitDTO struct {
	Repo     string         `json:"repo"`
	LastAt   string         `json:"last_at,omitempty"`
	Branches []GitBranchDTO `json:"branches"`
	Pulls    []GitPullDTO   `json:"pull_requests,omitempty"`
	// the pull requests are older than they should be; read whole last at, when ever
	Stale   bool   `json:"pull_requests_stale,omitempty"`
	StaleAt string `json:"pull_requests_as_of,omitempty"`
}

type GitBranchDTO struct {
	Name    string         `json:"name"`
	Total   int            `json:"commits_total"`
	Commits []GitCommitDTO `json:"commits"`
}

type GitPullDTO struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	State     string `json:"state"`
	Tests     string `json:"tests,omitempty"`
	Branch    string `json:"branch,omitempty"`
	URL       string `json:"url"`
	ChecksURL string `json:"checks_url"`
}

type GitCommitDTO struct {
	SHA    string `json:"sha"`
	Title  string `json:"title"`
	Author string `json:"author"`
	At     string `json:"at"`
}

// the card and the answer to an agent carry the last ones only
const gitShownCommits = 20

func TaskGitDTOs(ws []*issue.GitWork) []TaskGitDTO {
	var out []TaskGitDTO
	for _, w := range ws {
		d := TaskGitDTO{Repo: w.Repo, LastAt: w.LastAt}
		for _, b := range w.Branches {
			x := GitBranchDTO{Name: b.Name, Total: b.Total, Commits: []GitCommitDTO{}}
			for _, c := range b.Commits[:min(len(b.Commits), gitShownCommits)] {
				x.Commits = append(x.Commits, GitCommitDTO{SHA: c.SHA, Title: c.Title, Author: c.Author, At: c.At})
			}
			d.Branches = append(d.Branches, x)
		}
		for _, p := range w.Pulls {
			d.Pulls = append(d.Pulls, GitPullDTO{Number: p.Number, Title: p.Title, State: p.State, Tests: p.Tests, Branch: p.Branch,
				URL: p.URL, ChecksURL: p.ChecksURL})
		}
		d.Stale, d.StaleAt = w.Stale, w.StaleAt
		out = append(out, d)
	}
	return out
}

// PullsOf lists the pull requests of a branch, "" those whose branch is not among the listed ones.
func (d TaskGitDTO) PullsOf(branch string) []GitPullDTO {
	var out []GitPullDTO
	for _, p := range d.Pulls {
		known := slices.ContainsFunc(d.Branches, func(b GitBranchDTO) bool { return b.Name == p.Branch })
		if branch == "" && !known || branch != "" && p.Branch == branch {
			out = append(out, p)
		}
	}
	return out
}
