package issue

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/gitserver"
	"github.com/menkar-dev/doska/internal/i18n"
)

const (
	GitEvery = 5 * time.Minute
	// Data older than this is shown with its time.
	GitStale = 3 * GitEvery
	// pull requests kept per issue, the newest
	gitKeptPulls = 20
)

// the only server the hook script knows how to name
const gitHubServer = "github"

var gitHubPathRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)

// gitHubPath reports whether what the hook sent is "owner/name" safe to put into an address.
func gitHubPath(v string) bool {
	_, name, _ := strings.Cut(v, "/")
	return gitHubPathRe.MatchString(v) && name != "." && name != ".."
}

// GitRemoteRow is a connection of a project: a hook token, a repository of a git server, or both.
type GitRemoteRow struct {
	RepoID      int64
	Name        string
	Host        string
	Hook        bool // has a token for the hook
	CreatedAt   string
	LastAt      string // the last report of the hook
	CommittedAt string
	Server      string
	Suggested   string // the path the hook saw; the server is read only after an administrator says so
	Path        string // the repository read from the server
	CheckedAt   string // the last time something was read from it
	Error       string // why the last reading failed: token, missing, limit, net, key
	Missing     []string
}

// GitUnit is one repository as people see it.
type GitUnit struct {
	Key    string
	Server string
	Path   string // "" for one known from the hook only
	// Rows: the one the server is read into comes first.
	Rows []GitRemoteRow
}

func (u *GitUnit) Name() string {
	for _, m := range u.Rows {
		if m.Name != "" {
			return m.Name
		}
	}
	return ""
}

func gitUnitKey(server, path string) string { return server + ":" + strings.ToLower(path) }

// FoldGitRemotes joins the connections that stand for one repository of a server: those reading it and the hooks that
// named it. Oldest first.
func FoldGitRemotes(rows []GitRemoteRow) []*GitUnit {
	read := map[string]*GitUnit{}
	for _, m := range rows {
		if m.Path == "" {
			continue
		}
		key := gitUnitKey(m.Server, m.Path)
		u := read[key]
		if u == nil {
			u = &GitUnit{Key: key, Server: m.Server, Path: m.Path}
			read[key] = u
		}
		u.Rows = append(u.Rows, m)
	}
	var out []*GitUnit
	added := map[*GitUnit]bool{}
	for _, m := range rows {
		var u *GitUnit
		switch {
		case m.Path != "":
			u = read[gitUnitKey(m.Server, m.Path)]
		case m.Suggested != "" && read[gitUnitKey(m.Server, m.Suggested)] != nil:
			u = read[gitUnitKey(m.Server, m.Suggested)]
			u.Rows = append(u.Rows, m)
		default:
			u = &GitUnit{Key: "repo:" + strconv.FormatInt(m.RepoID, 10), Server: m.Server, Rows: []GitRemoteRow{m}}
		}
		if !added[u] {
			added[u] = true
			out = append(out, u)
		}
	}
	return out
}

// GitServerToken is the one token of the board for a server.
type GitServerToken struct {
	Server  string
	Token   string // sealed
	State   string // "" or "token": refused
	Expires string
}

type GitPull struct {
	Number int
	Title  string
	State  string // open, merged, closed
	Tests  string // "", passed, failed, running
	Branch string // empty for a fork's branch
	Head   string
	// Trusted: a branch of the repository itself, or a fork of one of its people.
	Trusted bool
}

type GitPullRow struct {
	Repo             int64
	Server, Path     string
	CheckedAt, Error string
	Missing          []string
	// filled by the service from the connector
	URL, ChecksURL string
	GitPull
}

// ServerTokenScope is what a board token is sealed for; no project key holds a zero byte.
func ServerTokenScope(server string) string { return "\x00server\x00" + server }

const gitDomain = "doska-github-token-v1:"

// each use of the server key derives its own
func cipherFor(domain, key string) (cipher.AEAD, error) {
	sum := sha256.Sum256([]byte(domain + key))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// SealGitToken encrypts for one scope, a project or a server: a row copied to another does not open.
func SealGitToken(key, scope, token string) (string, error) {
	return sealWith(gitDomain, key, scope, []byte(token))
}

func sealWith(domain, key, scope string, plain []byte) (string, error) {
	aead, err := cipherFor(domain, key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(aead.Seal(nonce, nonce, plain, []byte(scope))), nil
}

func OpenGitToken(key, scope, sealed string) (string, error) {
	b, err := openWith(gitDomain, key, scope, sealed)
	return string(b), err
}

func openWith(domain, key, scope, sealed string) ([]byte, error) {
	aead, err := cipherFor(domain, key)
	if err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil || len(raw) < aead.NonceSize() {
		return nil, errors.New("key")
	}
	out, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte(scope))
	if err != nil {
		return nil, errors.New("key")
	}
	return out, nil
}

func serverSubject(server string) string { return "server:" + server }

// SaveGitServerToken sets the token of the board for a server.
func SaveGitServerToken(ctx context.Context, units AdminRepo, key, server, token, expires, author string) error {
	sealed, err := SealGitToken(key, ServerTokenScope(server), token)
	if err != nil {
		return err
	}
	return units.Write(ctx, func(atx AdminTx) error {
		if err := atx.GitTx().SaveGitServerToken(ctx, server, sealed, expires); err != nil {
			return err
		}
		return atx.Audit(ctx, AuthorOr(author), serverSubject(server), Ev("au.git_token", server))
	})
}

// DropGitServerToken forgets the token; what was read stays and grows old.
func DropGitServerToken(ctx context.Context, units AdminRepo, server, author string) error {
	return units.Write(ctx, func(atx AdminTx) error {
		found, err := atx.GitTx().DropGitServerToken(ctx, server)
		if err != nil || !found {
			return err
		}
		return atx.Audit(ctx, AuthorOr(author), serverSubject(server), Ev("au.git_token_removed", server))
	})
}

func SaveGitServerState(ctx context.Context, units AdminRepo, t *GitServerToken, state, expires string) error {
	return units.Write(ctx, func(atx AdminTx) error {
		return atx.GitTx().SetGitServerState(ctx, t.Server, t.Token, state, expires)
	})
}

// DropGitProjectToken removes the former token of a project once the common one reads all its repositories.
func DropGitProjectToken(ctx context.Context, units AdminRepo, project, server string) error {
	return units.Write(ctx, func(atx AdminTx) error {
		found, err := atx.GitTx().DropGitProjectToken(ctx, project, server)
		if err != nil || !found {
			return err
		}
		return atx.Audit(ctx, "doska", ProjectSubject(project), Ev("au.git_project_token_removed", server))
	})
}

// AddGitRemote gives the project a repository of a server. A hook that already named it gets it; otherwise a new
// connection is made.
func AddGitRemote(ctx context.Context, units AdminRepo, project, server, path, author string) (id int64, err error) {
	err = units.Write(ctx, func(atx AdminTx) error {
		if err := CheckProjectWritable(ctx, atx.ProjectTx(), project); err != nil {
			return err
		}
		tx := atx.GitTx()
		rows, err := tx.GitRemotes(ctx, project)
		if err != nil {
			return err
		}
		for _, m := range rows {
			if m.Server == server && strings.EqualFold(m.Path, path) {
				return i18n.Invalid("err.git.added")
			}
		}
		id = 0
		for _, m := range rows {
			if m.Path == "" && m.Server == server && strings.EqualFold(m.Suggested, path) {
				id = m.RepoID
				break
			}
		}
		if id == 0 {
			if len(rows) >= GitMaxRepos {
				return i18n.Invalid("err.git.too_many", GitMaxRepos)
			}
			name := path[strings.LastIndexByte(path, '/')+1:]
			if id, err = tx.AddGitServerRepo(ctx, project, gitText(name, gitMaxName), atx.Stamp()); err != nil {
				return err
			}
		}
		if _, err := tx.SetGitRemote(ctx, project, id, server, path); err != nil {
			return err
		}
		return atx.Audit(ctx, AuthorOr(author), ProjectSubject(project), Ev("au.git_remote", path))
	})
	return id, err
}

// ReadSuggestedGitRemote reads from the server the repository the hook of a connection named.
func ReadSuggestedGitRemote(ctx context.Context, units AdminRepo, project string, repo int64, author string) error {
	return units.Write(ctx, func(atx AdminTx) error {
		if err := CheckProjectWritable(ctx, atx.ProjectTx(), project); err != nil {
			return err
		}
		tx := atx.GitTx()
		rows, err := tx.GitRemotes(ctx, project)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(rows, func(m GitRemoteRow) bool { return m.RepoID == repo })
		if i < 0 || rows[i].Path == "" && rows[i].Suggested == "" {
			return i18n.NotFound("err.nf.git_repo", repo)
		}
		m := rows[i]
		if m.Path != "" || slices.ContainsFunc(rows, func(x GitRemoteRow) bool {
			return x.Server == m.Server && strings.EqualFold(x.Path, m.Suggested)
		}) {
			return nil
		}
		if _, err := tx.SetGitRemote(ctx, project, repo, m.Server, m.Suggested); err != nil {
			return err
		}
		return atx.Audit(ctx, AuthorOr(author), ProjectSubject(project), Ev("au.git_remote", m.Suggested))
	})
}

// GitReading is what a poll writes for: it writes only while the token and the repository it started from stand.
type GitReading struct {
	Project, Server, Path string
	Repo                  int64
	Token                 string // sealed
	Common                bool   // the token of the board, not the project's own
}

func gitStill(ctx context.Context, atx AdminTx, s GitReading) (bool, error) {
	archived, found, err := atx.ProjectTx().ProjectState(ctx, s.Project)
	if err != nil || archived || !found {
		return false, err
	}
	tx := atx.GitTx()
	var token string
	if s.Common {
		t, found, err := tx.GitServerToken(ctx, s.Server)
		if err != nil || !found {
			return false, err
		}
		token = t.Token
	} else {
		if token, found, err = tx.GitProjectToken(ctx, s.Project, s.Server); err != nil || !found {
			return false, err
		}
	}
	if token != s.Token {
		return false, nil
	}
	return tx.GitRemoteIs(ctx, s.Project, s.Repo, s.Server, s.Path)
}

// ApplyGitBranches links what the server told of the branches, by the rules of the hook: the keys of a branch name
// apply to all its commits, the keys of a message to that commit.
func ApplyGitBranches(ctx context.Context, units AdminRepo, s GitReading, list gitserver.Branches) error {
	return units.Write(ctx, func(atx AdminTx) error {
		if ok, err := gitStill(ctx, atx, s); err != nil || !ok {
			return err
		}
		tx := atx.GitTx()
		now := atx.Stamp()
		at, err := time.Parse(TimeLayout, now)
		if err != nil {
			return err
		}
		issues := gitIssues(ctx, tx, s.Project)
		touched := map[int64]bool{}
		var names []string
		for _, b := range list.Items {
			if branch := gitBranchName(b.Name); branch != "" {
				names = append(names, branch)
			}
		}
		for _, b := range list.Items {
			branch := gitBranchName(b.Name)
			if branch == "" || !b.Read {
				continue
			}
			own, err := issues(gitKeys(branch))
			if err != nil {
				return err
			}
			for _, task := range own {
				if err := tx.AddGitBranch(ctx, s.Repo, task, branch, now, true, b.Total); err != nil {
					return err
				}
				touched[task] = true
			}
			var shas []string
			for _, c := range b.Commits {
				if !gitSHARe.MatchString(c.SHA) {
					continue
				}
				shas = append(shas, c.SHA)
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
					if !slices.Contains(own, task) {
						if err := tx.AddGitBranch(ctx, s.Repo, task, branch, now, true, 0); err != nil {
							return err
						}
					}
					if err := tx.AddGitCommit(ctx, s.Repo, task, commit, true); err != nil {
						return err
					}
					touched[task] = true
				}
			}
			// a renamed branch: its commits follow it
			if list.Complete {
				if err := tx.MoveGitCommits(ctx, s.Repo, branch, shas, names); err != nil {
					return err
				}
			}
			// a whole list of the branch: what was rewritten is gone
			if b.Total > 0 && len(b.Commits) >= b.Total {
				if err := tx.KeepGitServerCommits(ctx, s.Repo, branch, shas); err != nil {
					return err
				}
			}
			if err := tx.SetGitHead(ctx, s.Repo, branch, b.Head); err != nil {
				return err
			}
		}
		if list.Complete {
			if err := tx.KeepGitServerBranches(ctx, s.Repo, names); err != nil {
				return err
			}
		}
		for task := range touched {
			if err := tx.TrimGit(ctx, s.Repo, task, gitKeptCommits, gitKeptBranch); err != nil {
				return err
			}
		}
		return nil
	})
}

// ApplyGitPulls keeps the pull requests of one repository whose branch or title names an issue of the project, by the
// rules of a commit. It returns those it kept.
func ApplyGitPulls(ctx context.Context, units AdminRepo, s GitReading, pulls []GitPull) (kept []GitPull, err error) {
	err = units.Write(ctx, func(atx AdminTx) error {
		kept = nil
		if ok, err := gitStill(ctx, atx, s); err != nil || !ok {
			return err
		}
		tx := atx.GitTx()
		issues := gitIssues(ctx, tx, s.Project)
		touched := map[int64]bool{}
		var saved []GitPull
		for _, p := range pulls {
			p.Title, p.Branch = gitText(p.Title, gitMaxTitle), gitBranchName(p.Branch)
			if p.Number <= 0 || p.Number > 1<<30 || !gitSHARe.MatchString(p.Head) {
				continue
			}
			var keys []string
			if p.Trusted {
				keys = gitKeys(p.Branch + " " + p.Title)
			}
			tasks, err := issues(keys)
			if err != nil {
				return err
			}
			if len(tasks) == 0 {
				if err := tx.DropGitPull(ctx, s.Repo, p.Number); err != nil {
					return err
				}
				continue
			}
			tests, err := tx.SaveGitPull(ctx, s.Repo, p, tasks)
			if err != nil {
				return err
			}
			p.Tests = tests
			saved = append(saved, p)
			for _, task := range tasks {
				touched[task] = true
			}
		}
		for task := range touched {
			if err := tx.TrimGitPulls(ctx, task, gitKeptPulls); err != nil {
				return err
			}
		}
		left, err := tx.DropUnlinkedPulls(ctx, s.Repo)
		if err != nil {
			return err
		}
		for _, p := range saved {
			if slices.Contains(left, p.Number) {
				kept = append(kept, p)
			}
		}
		return nil
	})
	return kept, err
}

// SaveGitTests stores the result for the commit it was read for.
func SaveGitTests(ctx context.Context, units AdminRepo, s GitReading, p GitPull) error {
	return units.Write(ctx, func(atx AdminTx) error {
		if ok, err := gitStill(ctx, atx, s); err != nil || !ok {
			return err
		}
		return atx.GitTx().SetGitTests(ctx, s.Repo, p.Number, p.Head, p.Tests)
	})
}

// DropGonePull removes a pull request the server no longer has.
func DropGonePull(ctx context.Context, units AdminRepo, s GitReading, number int) error {
	return units.Write(ctx, func(atx AdminTx) error {
		if ok, err := gitStill(ctx, atx, s); err != nil || !ok {
			return err
		}
		return atx.GitTx().DropGitPull(ctx, s.Repo, number)
	})
}

// SaveGitResult records the outcome of one repository; @read says that something was read now.
func SaveGitResult(ctx context.Context, units AdminRepo, s GitReading, read bool, code string, missing []string) error {
	return units.Write(ctx, func(atx AdminTx) error {
		if ok, err := gitStill(ctx, atx, s); err != nil || !ok {
			return err
		}
		checked := ""
		if read {
			checked = atx.Stamp()
		}
		return atx.GitTx().SetGitResult(ctx, s.Project, s.Server, s.Path, checked, code, missing)
	})
}

// SaveGitAccess records what a check of the common token found for one repository.
func SaveGitAccess(ctx context.Context, units AdminRepo, project, server, path, code string, missing []string) error {
	return units.Write(ctx, func(atx AdminTx) error {
		return atx.GitTx().SetGitResult(ctx, project, server, path, "", code, missing)
	})
}
