package service

import (
	"slices"
	"strconv"

	"github.com/menkar-dev/doska/internal/issue"
)

type GitRepoDTO struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Host      string `json:"host"`
	CreatedAt string `json:"created_at"`
	LastAt    string `json:"last_at,omitempty"`
	Committed bool   `json:"has_commits"`
	QuietDays int    `json:"quiet_days,omitempty"`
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

type GitHubDTO struct {
	// Available: the board has a key to keep tokens with.
	Available bool `json:"available"`
	Enabled   bool `json:"enabled"` // a token is stored; it is never sent back
	// the token itself does not work: token, key
	Error string          `json:"error,omitempty"`
	Repos []GitHubRepoDTO `json:"repos"`
}

type GitHubRepoDTO struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// GitHub is read; Suggested is what the hook saw and waits for an administrator
	GitHub    string `json:"github"`
	Suggested string `json:"suggested,omitempty"`
	CheckedAt string `json:"checked_at,omitempty"`
	Error     string `json:"error,omitempty"` // token, access, missing, limit, net, key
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
			x := GitBranchDTO{Name: b.Name, Total: len(b.Commits), Commits: []GitCommitDTO{}}
			for _, c := range b.Commits[:min(len(b.Commits), gitShownCommits)] {
				x.Commits = append(x.Commits, GitCommitDTO{SHA: c.SHA, Title: c.Title, Author: c.Author, At: c.At})
			}
			d.Branches = append(d.Branches, x)
		}
		for _, p := range w.Pulls {
			// the address is built from a checked "owner/name", never taken from an answer
			url := "https://github.com/" + p.GitHub + "/pull/" + strconv.Itoa(p.Number)
			d.Pulls = append(d.Pulls, GitPullDTO{Number: p.Number, Title: p.Title, State: p.State, Tests: p.Tests, Branch: p.Branch,
				URL: url, ChecksURL: url + "/checks"})
		}
		d.Stale, d.StaleAt = w.Stale, w.StaleAt
		out = append(out, d)
	}
	return out
}

// the card shows the first commits and folds the rest
const gitHeadCommits = 3

func (b GitBranchDTO) Head() []GitCommitDTO {
	return b.Commits[:min(len(b.Commits), gitHeadCommits)]
}

func (b GitBranchDTO) Rest() []GitCommitDTO {
	return b.Commits[min(len(b.Commits), gitHeadCommits):]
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
