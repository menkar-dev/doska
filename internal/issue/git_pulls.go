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
	Project   string
	Token     string // sealed
	CheckedAt string // the last poll that read everything
	Error     string // why the last poll did not, a short code
}

type GitRemoteRow struct {
	RepoID int64
	GitHub string
}

type GitPull struct {
	Number int
	Title  string
	State  string // open, merged, closed
	Tests  string // "", passed, failed, running
	Branch string // empty for a fork's branch
	Head   string
}

type GitPullRow struct {
	RepoName, GitHub string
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

// gitHubStill: a poll writes only while the setting it started from stands.
func gitHubStill(ctx context.Context, atx AdminTx, s *GitHubSetting) (bool, error) {
	archived, found, err := atx.ProjectTx().ProjectState(ctx, s.Project)
	if err != nil || archived || !found {
		return false, err
	}
	now, found, err := atx.GitTx().GitHubSetting(ctx, s.Project)
	return err == nil && found && now.Token == s.Token, err
}

// ApplyGitPulls keeps the pull requests of one repository whose branch or title names an issue of the project, by the
// rules of a commit: a key of another project is skipped like a missing one. It returns those it kept.
func ApplyGitPulls(ctx context.Context, units AdminRepo, s *GitHubSetting, repo int64, pulls []GitPull) (kept []GitPull, err error) {
	err = units.Write(ctx, func(atx AdminTx) error {
		kept = nil
		if ok, err := gitHubStill(ctx, atx, s); err != nil || !ok {
			return err
		}
		tx := atx.GitTx()
		for _, p := range pulls {
			p.Title, p.Branch = gitText(p.Title, gitMaxTitle), gitBranchName(p.Branch)
			if p.Number <= 0 || p.Number > 1<<30 || !gitSHARe.MatchString(p.Head) {
				continue
			}
			var tasks []int64
			for _, k := range gitKeys(p.Branch + " " + p.Title) {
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
				if err := tx.DropGitPull(ctx, repo, p.Number); err != nil {
					return err
				}
				continue
			}
			tests, err := tx.SaveGitPull(ctx, repo, p, tasks)
			if err != nil {
				return err
			}
			p.Tests = tests
			kept = append(kept, p)
		}
		return nil
	})
	return kept, err
}

// SaveGitTests stores the result for the commit it was read for.
func SaveGitTests(ctx context.Context, units AdminRepo, s *GitHubSetting, repo int64, p GitPull) error {
	return units.Write(ctx, func(atx AdminTx) error {
		if ok, err := gitHubStill(ctx, atx, s); err != nil || !ok {
			return err
		}
		return atx.GitTx().SetGitTests(ctx, repo, p.Number, p.Head, p.Tests)
	})
}

// SaveGitHubResult: an empty code means everything was read now.
func SaveGitHubResult(ctx context.Context, units AdminRepo, s *GitHubSetting, code string) error {
	return units.Write(ctx, func(atx AdminTx) error {
		if ok, err := gitHubStill(ctx, atx, s); err != nil || !ok {
			return err
		}
		checked := ""
		if code == "" {
			checked = atx.Stamp()
		}
		return atx.GitTx().SetGitHubResult(ctx, s.Project, checked, code)
	})
}
