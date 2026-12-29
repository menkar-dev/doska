package service

import "github.com/menkar-dev/doska/internal/issue"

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
}

type GitBranchDTO struct {
	Name    string         `json:"name"`
	Total   int            `json:"commits_total"`
	Commits []GitCommitDTO `json:"commits"`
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
