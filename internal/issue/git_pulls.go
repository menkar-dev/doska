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
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

const (
	GitHubEvery = 5 * time.Minute
	// Data older than this is shown with its time.
	GitHubStale = 3 * GitHubEvery
)

var (
	// fine-grained only: a classic token cannot be limited to reading private repositories
	gitHubTokenRe = regexp.MustCompile(`^github_pat_[A-Za-z0-9_]{20,255}$`)
	gitRemoteRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)
)

// GitRemote reports whether v is "owner/name" safe to put into an address.
func GitRemote(v string) bool {
	_, name, _ := strings.Cut(v, "/")
	return gitRemoteRe.MatchString(v) && name != "." && name != ".."
}

type GitHubSetting struct {
	Project string
	Token   string // sealed
}

// GitRemoteRow is a connection and the GitHub repository it stands for. The hook only suggests a name; the board reads
// the one an administrator confirmed.
type GitRemoteRow struct {
	RepoID    int64
	RepoName  string
	Suggested string
	GitHub    string // confirmed
	CheckedAt string // the last poll that read it whole
	Error     string // why the last poll did not, a short code
}

// pull requests kept per issue, the newest
const gitKeptPulls = 20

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
	RepoName, GitHub string
	CheckedAt, Error string
	GitPull
}

func gitHubCipher(key string) (cipher.AEAD, error) {
	sum := sha256.Sum256([]byte("doska-github-token-v1:" + key))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// SealGitHubToken encrypts for one project: a row copied to another does not open.
func SealGitHubToken(key, project, token string) (string, error) {
	aead, err := gitHubCipher(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(aead.Seal(nonce, nonce, []byte(token), []byte(project))), nil
}

func OpenGitHubToken(key, project, sealed string) (string, error) {
	aead, err := gitHubCipher(key)
	if err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil || len(raw) < aead.NonceSize() {
		return "", errors.New("key")
	}
	out, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte(project))
	if err != nil {
		return "", errors.New("key")
	}
	return string(out), nil
}

// EnableGitHub turns the polling on for a project, or replaces its token.
func EnableGitHub(ctx context.Context, units AdminRepo, key, project, token, author string) error {
	token = strings.TrimSpace(token)
	if !gitHubTokenRe.MatchString(token) {
		return i18n.Invalid("err.git.github_token")
	}
	sealed, err := SealGitHubToken(key, project, token)
	if err != nil {
		return err
	}
	return units.Write(ctx, func(atx AdminTx) error {
		if err := CheckProjectWritable(ctx, atx.ProjectTx(), project); err != nil {
			return err
		}
		if err := atx.GitTx().SaveGitHub(ctx, project, sealed); err != nil {
			return err
		}
		return atx.Audit(ctx, AuthorOr(author), ProjectSubject(project), Ev("au.github_token"))
	})
}

// DisableGitHub forgets the token and everything read with it.
func DisableGitHub(ctx context.Context, units AdminRepo, project, author string) error {
	return units.Write(ctx, func(atx AdminTx) error {
		if err := CheckProjectWritable(ctx, atx.ProjectTx(), project); err != nil {
			return err
		}
		if err := atx.GitTx().DropGitHub(ctx, project); err != nil {
			return err
		}
		return atx.Audit(ctx, AuthorOr(author), ProjectSubject(project), Ev("au.github_off"))
	})
}

// ConfirmGitHubRepo names the GitHub repository of a connection; "" stops reading it. The pull requests of the former
// name go.
func ConfirmGitHubRepo(ctx context.Context, units AdminRepo, project string, repo int64, name, author string) error {
	name = strings.TrimSpace(name)
	if name != "" && !GitRemote(name) {
		return i18n.Invalid("err.git.github_repo")
	}
	return units.Write(ctx, func(atx AdminTx) error {
		if err := CheckProjectWritable(ctx, atx.ProjectTx(), project); err != nil {
			return err
		}
		tx := atx.GitTx()
		found, err := tx.ConfirmGitRemote(ctx, project, repo, name)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.git_repo", repo)
		}
		if name == "" {
			return atx.Audit(ctx, AuthorOr(author), ProjectSubject(project), Ev("au.github_repo_off"))
		}
		return atx.Audit(ctx, AuthorOr(author), ProjectSubject(project), Ev("au.github_repo", name))
	})
}

// gitHubStill: a poll writes only while the settings it started from stand.
func gitHubStill(ctx context.Context, atx AdminTx, s *GitHubSetting, repo int64, name string) (bool, error) {
	archived, found, err := atx.ProjectTx().ProjectState(ctx, s.Project)
	if err != nil || archived || !found {
		return false, err
	}
	now, found, err := atx.GitTx().GitHubSetting(ctx, s.Project)
	if err != nil || !found || now.Token != s.Token {
		return false, err
	}
	return atx.GitTx().GitRemoteIs(ctx, s.Project, repo, name)
}

// ApplyGitPulls keeps the pull requests of one repository whose branch or title names an issue of the project, by the
// rules of a commit: a key of another project is skipped like a missing one. It returns those it kept.
func ApplyGitPulls(ctx context.Context, units AdminRepo, s *GitHubSetting, m GitRemoteRow, pulls []GitPull) (kept []GitPull, err error) {
	err = units.Write(ctx, func(atx AdminTx) error {
		kept = nil
		if ok, err := gitHubStill(ctx, atx, s, m.RepoID, m.GitHub); err != nil || !ok {
			return err
		}
		tx := atx.GitTx()
		touched := map[int64]bool{}
		var saved []GitPull
		for _, p := range pulls {
			p.Title, p.Branch = gitText(p.Title, gitMaxTitle), gitBranchName(p.Branch)
			if p.Number <= 0 || p.Number > 1<<30 || !gitSHARe.MatchString(p.Head) {
				continue
			}
			var tasks []int64
			var keys []string
			if p.Trusted {
				keys = gitKeys(p.Branch + " " + p.Title)
			}
			for _, k := range keys {
				task, err := ResolveRef(ctx, tx, k)
				if errors.Is(err, i18n.ErrNotFound) || errors.Is(err, i18n.ErrInvalid) {
					continue
				}
				if err != nil {
					return err
				}
				project, found, err := tx.ProjectOf(ctx, task)
				if err != nil {
					return err
				}
				if found && project == s.Project && !slices.Contains(tasks, task) {
					tasks = append(tasks, task)
				}
			}
			if len(tasks) == 0 {
				if err := tx.DropGitPull(ctx, m.RepoID, p.Number); err != nil {
					return err
				}
				continue
			}
			tests, err := tx.SaveGitPull(ctx, m.RepoID, p, tasks)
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
		left, err := tx.DropUnlinkedPulls(ctx, m.RepoID)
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
func SaveGitTests(ctx context.Context, units AdminRepo, s *GitHubSetting, m GitRemoteRow, p GitPull) error {
	return units.Write(ctx, func(atx AdminTx) error {
		if ok, err := gitHubStill(ctx, atx, s, m.RepoID, m.GitHub); err != nil || !ok {
			return err
		}
		return atx.GitTx().SetGitTests(ctx, m.RepoID, p.Number, p.Head, p.Tests)
	})
}

// DropGonePull removes a pull request GitHub no longer has.
func DropGonePull(ctx context.Context, units AdminRepo, s *GitHubSetting, m GitRemoteRow, number int) error {
	return units.Write(ctx, func(atx AdminTx) error {
		if ok, err := gitHubStill(ctx, atx, s, m.RepoID, m.GitHub); err != nil || !ok {
			return err
		}
		return atx.GitTx().DropGitPull(ctx, m.RepoID, number)
	})
}

// SaveGitHubResult records the outcome of one repository; an empty code means it was read whole now.
func SaveGitHubResult(ctx context.Context, units AdminRepo, s *GitHubSetting, m GitRemoteRow, code string) error {
	return units.Write(ctx, func(atx AdminTx) error {
		if ok, err := gitHubStill(ctx, atx, s, m.RepoID, m.GitHub); err != nil || !ok {
			return err
		}
		checked := ""
		if code == "" {
			checked = atx.Stamp()
		}
		return atx.GitTx().SetGitHubResult(ctx, s.Project, m.GitHub, checked, code)
	})
}
