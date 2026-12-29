package issue

import (
	"context"
	"crypto/subtle"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/menkar-dev/doska/internal/i18n"
)

// A repository token "dsg_<prefix>_<secret>" can only report for the one repository it was issued to.
const GitTokenScheme = "dsg_"

const (
	GitMaxRepos    = 50
	GitMaxCommits  = 100 // in one report
	gitMaxDeleted  = 20
	gitMaxKeys     = 20  // per branch name or commit message
	gitKeptCommits = 200 // per repository and issue
	gitKeptBranch  = 20
	gitMaxBranch   = 255
	gitMaxName     = 100
	gitMaxTitle    = 200
	gitMaxMessage  = 4000
	// Older than this without a report, a repository is "silent".
	GitQuietAfter = 7 * 24 * time.Hour
)

type GitRepo struct {
	ID          int64
	Project     string
	Name        string // empty until the first report
	Host        string
	Prefix      string
	CreatedAt   string
	LastAt      string
	CommittedAt string
}

type GitCommit struct {
	SHA    string
	Branch string
	Title  string
	Author string
	At     string
}

type GitBranchRow struct {
	RepoName, RepoLast, Branch string
}

type GitCommitRow struct {
	RepoName string
	GitCommit
}

// GitWork is what one repository name (all its clones) did on an issue.
type GitWork struct {
	Repo     string
	LastAt   string
	Branches []*GitBranch
	Pulls    []*GitPullRow
	// Set while the pull requests are older than they should be.
	StaleAt string
}

type GitBranch struct {
	Name    string
	Commits []GitCommit // newest first, without repeats between clones
}

// GitReport is one message of the hook script; everything in it is untrusted.
type GitReport struct {
	Repo, Host, Branch string
	GitHub             string // "owner/name" when the remote is on GitHub
	// Own: the commits were made on Branch, so the keys in its name apply to them too.
	Own     bool
	Deleted []string
	Gone    []string
	Commits []GitReported
}

type GitReported struct{ SHA, Author, At, Message string }

var (
	gitKeyRe = regexp.MustCompile(`[A-Za-z][A-Za-z0-9]{1,9}-[0-9]{1,9}`)
	gitSHARe = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
)

var ErrGitRevoked = errors.New("err.git.token")

func NewGitToken() (secret, prefix, hash string, err error) {
	p, err := randHex(tokenPrefix)
	if err != nil {
		return "", "", "", err
	}
	s, err := randHex(tokenSecret)
	if err != nil {
		return "", "", "", err
	}
	return GitTokenScheme + p + "_" + s, p, hashSecret(s), nil
}

func AuthenticateGit(ctx context.Context, r GitReads, token string) (*GitRepo, error) {
	prefix, secret, ok := splitToken(GitTokenScheme, token)
	if !ok {
		return nil, ErrGitRevoked
	}
	repo, hash, found, err := r.GitRepoByPrefix(ctx, prefix)
	if err != nil {
		return nil, err
	}
	if !found || subtle.ConstantTimeCompare([]byte(hashSecret(secret)), []byte(hash)) != 1 {
		return nil, ErrGitRevoked
	}
	return repo, nil
}

func ConnectGitRepo(ctx context.Context, units AdminRepo, project, author string) (repo *GitRepo, token string, err error) {
	token, prefix, hash, err := NewGitToken()
	if err != nil {
		return nil, "", err
	}
	err = units.Write(ctx, func(atx AdminTx) error {
		if err := CheckProjectWritable(ctx, atx.ProjectTx(), project); err != nil {
			return err
		}
		tx := atx.GitTx()
		all, err := tx.GitRepos(ctx, project)
		if err != nil {
			return err
		}
		if len(all) >= GitMaxRepos {
			return i18n.Invalid("err.git.too_many", GitMaxRepos)
		}
		repo = &GitRepo{Project: project, Prefix: prefix, CreatedAt: atx.Stamp()}
		if repo.ID, err = tx.AddGitRepo(ctx, repo, hash); err != nil {
			return err
		}
		return atx.Audit(ctx, AuthorOr(author), ProjectSubject(project), Ev("au.git_added"))
	})
	return repo, token, err
}

func RemoveGitRepo(ctx context.Context, units AdminRepo, project string, id int64, author string) error {
	return units.Write(ctx, func(atx AdminTx) error {
		if err := CheckProjectWritable(ctx, atx.ProjectTx(), project); err != nil {
			return err
		}
		name, found, err := atx.GitTx().RemoveGitRepo(ctx, project, id)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.git_repo", id)
		}
		return atx.Audit(ctx, AuthorOr(author), ProjectSubject(project), Ev("au.git_removed", name))
	})
}

// gitText keeps one line of printable text, no longer than max runes.
func gitText(v string, max int) string {
	v, _, _ = strings.Cut(strings.ToValidUTF8(v, ""), "\n")
	v = strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case unicode.IsControl(r), r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
			return -1
		}
		return r
	}, v)
	v = strings.TrimSpace(v)
	if r := []rune(v); len(r) > max {
		v = strings.TrimSpace(string(r[:max]))
	}
	return v
}

func gitBranchName(v string) string {
	if len(v) > gitMaxBranch || v != gitText(v, gitMaxBranch) {
		return ""
	}
	return v
}

func gitKeys(text string) []string {
	var out []string
	alnum := func(i int) bool {
		if i < 0 || i >= len(text) {
			return false
		}
		c := text[i]
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
	}
	for _, at := range gitKeyRe.FindAllStringIndex(text, -1) {
		if len(out) == gitMaxKeys {
			break
		}
		if alnum(at[0]-1) || alnum(at[1]) {
			continue
		}
		if k := NormKeyRef(text[at[0]:at[1]]); !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

func gitTime(v string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, v)
	if err != nil || t.After(now.Add(24*time.Hour)) || t.Year() < 1970 {
		t = now
	}
	return t.UTC().Format(TimeLayout)
}

// ApplyGitReport links the commits and the branch to issues of the repository's own project. A key of any other project
// is skipped exactly like a key that does not exist, and the reporter is told neither. A repeated report changes nothing.
func ApplyGitReport(ctx context.Context, units AdminRepo, id int64, in GitReport) error {
	if len(in.Commits) > GitMaxCommits || len(in.Gone) > GitMaxCommits || len(in.Deleted) > gitMaxDeleted {
		return i18n.Invalid("err.git.report")
	}
	return units.Write(ctx, func(atx AdminTx) error {
		tx := atx.GitTx()
		repo, found, err := tx.GitRepoByID(ctx, id)
		if err != nil {
			return err
		}
		if !found {
			return ErrGitRevoked
		}
		name := repo.Name
		if name == "" {
			if name = gitText(in.Repo, gitMaxName); name == "" {
				return i18n.Invalid("err.git.report")
			}
		}
		if archived, found, err := atx.ProjectTx().ProjectState(ctx, repo.Project); err != nil || archived || !found {
			return err
		}
		now := atx.Stamp()
		at, err := time.Parse(TimeLayout, now)
		if err != nil {
			return err
		}
		if err := tx.TouchGitRepo(ctx, id, name, gitText(in.Host, gitMaxName), now, len(in.Commits) > 0); err != nil {
			return err
		}
		known := map[string]int64{} // 0: nothing to link to
		issues := func(keys []string) ([]int64, error) {
			var out []int64
			for _, k := range keys {
				task, ok := known[k]
				if !ok {
					var err error
					if task, err = ResolveRef(ctx, tx, k); errors.Is(err, i18n.ErrNotFound) || errors.Is(err, i18n.ErrInvalid) {
						task = 0
					} else if err != nil {
						return nil, err
					}
					if task != 0 {
						p, found, err := tx.ProjectOf(ctx, task)
						if err != nil {
							return nil, err
						}
						if !found || p != repo.Project {
							task = 0
						}
					}
					known[k] = task
				}
				if task != 0 && !slices.Contains(out, task) {
					out = append(out, task)
				}
			}
			return out, nil
		}
		branch := gitBranchName(in.Branch)
		var gone []string
		for _, sha := range in.Gone {
			if gitSHARe.MatchString(sha) {
				gone = append(gone, sha)
			}
		}
		if GitRemote(in.GitHub) {
			if err := tx.SetGitRemote(ctx, id, in.GitHub); err != nil {
				return err
			}
		}
		if branch != "" && len(gone) > 0 {
			if err := tx.RemoveGitCommits(ctx, id, branch, gone); err != nil {
				return err
			}
		}
		var own []int64
		if branch != "" && in.Own {
			if own, err = issues(gitKeys(branch)); err != nil {
				return err
			}
		}
		touched := map[int64]bool{}
		link := func(task int64) error {
			if touched[task] {
				return nil
			}
			touched[task] = true
			return tx.AddGitBranch(ctx, id, task, branch, now)
		}
		for _, task := range own {
			if err := link(task); err != nil {
				return err
			}
		}
		for _, c := range in.Commits {
			if branch == "" || !gitSHARe.MatchString(c.SHA) {
				continue
			}
			message := c.Message
			if len(message) > gitMaxMessage {
				message = message[:gitMaxMessage]
			}
			named, err := issues(gitKeys(message))
			if err != nil {
				return err
			}
			for _, task := range own {
				if !slices.Contains(named, task) {
					named = append(named, task)
				}
			}
			commit := GitCommit{SHA: c.SHA, Branch: branch, Title: gitText(message, gitMaxTitle), Author: gitText(c.Author, gitMaxName), At: gitTime(c.At, at)}
			for _, task := range named {
				if err := link(task); err != nil {
					return err
				}
				if err := tx.AddGitCommit(ctx, id, task, commit); err != nil {
					return err
				}
			}
		}
		for _, v := range in.Deleted {
			if v = gitBranchName(v); v != "" {
				if err := tx.DropGitBranch(ctx, id, v); err != nil {
					return err
				}
			}
		}
		for task := range touched {
			if err := tx.TrimGit(ctx, id, task, gitKeptCommits, gitKeptBranch); err != nil {
				return err
			}
		}
		return nil
	})
}

// LoadTaskGit groups by repository name and branch: two clones of one repository read as one.
func LoadTaskGit(ctx context.Context, r GitReads, task int64, project string, now time.Time) ([]*GitWork, error) {
	if project == "" {
		return nil, nil
	}
	branches, commits, err := r.TaskGit(ctx, task, project)
	if err != nil {
		return nil, err
	}
	var out []*GitWork
	repos, byBranch, seen := map[string]*GitWork{}, map[[2]string]*GitBranch{}, map[[2]string]bool{}
	add := func(repo, branch string) *GitBranch {
		w := repos[repo]
		if w == nil {
			w = &GitWork{Repo: repo}
			repos[repo] = w
			out = append(out, w)
		}
		b := byBranch[[2]string{repo, branch}]
		if b == nil {
			b = &GitBranch{Name: branch}
			byBranch[[2]string{repo, branch}] = b
			w.Branches = append(w.Branches, b)
		}
		return b
	}
	for _, x := range branches {
		add(x.RepoName, x.Branch)
		if w := repos[x.RepoName]; x.RepoLast > w.LastAt {
			w.LastAt = x.RepoLast
		}
	}
	for _, c := range commits {
		key := [2]string{c.RepoName, c.SHA}
		if seen[key] {
			continue
		}
		seen[key] = true
		b := add(c.RepoName, c.Branch)
		b.Commits = append(b.Commits, c.GitCommit)
	}
	pulls, err := r.TaskPulls(ctx, task, project)
	if err != nil || len(pulls) == 0 {
		return out, err
	}
	setting, found, err := r.GitHubSetting(ctx, project)
	if err != nil || !found {
		return out, err
	}
	stale := ""
	if at, err := time.Parse(TimeLayout, setting.CheckedAt); err == nil && (setting.Error != "" || now.Sub(at) > GitHubStale) {
		stale = setting.CheckedAt
	}
	dup := map[[2]string]bool{}
	for _, p := range pulls {
		key := [2]string{p.GitHub, strconv.Itoa(p.Number)}
		if dup[key] {
			continue
		}
		dup[key] = true
		w := repos[p.RepoName]
		if w == nil {
			w = &GitWork{Repo: p.RepoName}
			repos[p.RepoName] = w
			out = append(out, w)
		}
		w.Pulls, w.StaleAt = append(w.Pulls, p), stale
	}
	return out, nil
}

// GitQuietDays: whole days without a report, 0 while the repository is not silent.
func GitQuietDays(last string, now time.Time) int {
	t, err := time.Parse(TimeLayout, last)
	if err != nil || now.Sub(t) < GitQuietAfter {
		return 0
	}
	return int(now.Sub(t) / (24 * time.Hour))
}
