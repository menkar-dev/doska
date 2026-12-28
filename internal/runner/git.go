package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/runner/sys"
)

const gitTimeout = 10 * time.Minute

type worktree struct {
	Repo   string `json:"repo"`
	Dir    string `json:"dir"`
	Branch string `json:"branch"`
	Base   string `json:"base"`
	Making bool   `json:"making,omitempty"`

	GitDir string `json:"git_dir,omitempty"`
	DotGit string `json:"dot_git,omitempty"`
}

// A hooks path that cannot exist (inside our own binary); it must be absolute, git resolves relative ones in the worktree.
var noHooks, noHooksErr = func() (string, error) {
	exe, err := os.Executable()
	if err == nil && !filepath.IsAbs(exe) {
		err = errors.New("the path of the program is not known")
	}
	return filepath.ToSlash(filepath.Join(exe, "hooks")), err
}()

var calm = []string{"-c", "core.hooksPath=" + noHooks, "-c", "core.fsmonitor=false",
	"-c", "commit.gpgSign=false", "-c", "gc.auto=0", "-c", "maintenance.auto=false"}

var placed = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_PREFIX", "GIT_ATTR_SOURCE"}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	return runGit(ctx, "", nil, args[0], append([]string{"-C", dir}, args...))
}

func runGit(ctx context.Context, in string, env []string, name string, args []string) (string, error) {
	if noHooksErr != nil {
		return "", noHooksErr
	}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, "git", append(slices.Clone(calm), args...)...)
	sys.Whole(c)
	c.WaitDelay = 5 * time.Second
	c.Env = slices.DeleteFunc(fullPaths(os.Environ()), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains(placed, strings.ToUpper(k))
	})
	c.Env = append(gitConfig(c.Env, env...), "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "LC_ALL=C")
	c.Stdin = strings.NewReader(in)
	var out, errOut bytes.Buffer
	c.Stdout, c.Stderr = &out, &errOut
	if err := c.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", name, err, strings.TrimSpace(errOut.String()))
	}
	return strings.TrimRight(out.String(), "\r\n"), nil
}

func fullPaths(env []string) []string {
	env = slices.Clone(env)
	for i, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if !strings.EqualFold(k, "PATH") {
			continue
		}
		dirs := slices.DeleteFunc(filepath.SplitList(v), func(d string) bool {
			// A quoted entry containing the separator would split into a relative directory when joined.
			return !filepath.IsAbs(d) || strings.ContainsRune(d, os.PathListSeparator)
		})
		env[i] = k + "=" + strings.Join(dirs, string(os.PathListSeparator))
	}
	return env
}

// Hooks configured as commands are not covered by core.hooksPath.
func hooksOff(out string) (off []string) {
	for _, kv := range strings.Split(out, "\x00") {
		key, _, _ := strings.Cut(kv, "\n")
		if name, ok := strings.CutPrefix(key, "hook."); ok {
			off = append(off, "hook."+strings.TrimSuffix(name, ".command")+".enabled", "false")
		}
	}
	return off
}

const configured = `^(filter\..*\.(clean|smudge|process)|hook\..*\.command)$`

func repoHooksOff(ctx context.Context, repo string) ([]string, error) {
	out, err := git(ctx, repo, "config", "-z", "--get-regexp", configured)
	if nothing(err) {
		err = nil
	}
	return hooksOff(out), err
}

func nothing(err error) bool {
	e := (*exec.ExitError)(nil)
	return errors.As(err, &e) && e.ExitCode() == 1
}

func gitConfig(env []string, pairs ...string) []string {
	n := 0
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "GIT_CONFIG_COUNT="); ok {
			n, _ = strconv.Atoi(v)
		}
	}
	for ; len(pairs) > 1; pairs = pairs[2:] {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", n, pairs[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", n, pairs[1]))
		n++
	}
	return append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(n))
}

func planWorktree(ctx context.Context, p Project, root, project, key string, id int64) (worktree, error) {
	w := worktree{Repo: p.Repo}
	base := p.Base
	if base == "" {
		base = "HEAD"
	}
	var err error
	if w.Base, err = git(ctx, p.Repo, "rev-parse", "--verify", "--end-of-options", base+"^{commit}"); err != nil {
		return w, err
	}
	name := key + "-" + strconv.FormatInt(id, 10)
	dir := filepath.Join(root, dirName(project))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return w, err
	}
	for i := 1; i < 100; i++ {
		n := name
		if i > 1 {
			n = fmt.Sprintf("%s.%d", name, i)
		}
		w.Dir, w.Branch = filepath.Join(dir, n), "agent/"+n
		if _, err := os.Lstat(w.Dir); err == nil {
			continue
		}
		if _, err := git(ctx, p.Repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+w.Branch); err == nil {
			continue
		}
		w.Making = true
		return w, nil
	}
	return w, errors.New("no free name for the worktree")
}

func addWorktree(ctx context.Context, w worktree) (worktree, error) {
	off, err := repoHooksOff(ctx, w.Repo)
	if err != nil {
		return w, err
	}
	if _, err := runGit(ctx, "", off, "worktree", []string{"-C", w.Repo, "worktree", "add", "-b", w.Branch, w.Dir, w.Base}); err != nil {
		return w, err
	}
	dir, err := git(ctx, w.Dir, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return w, err
	}
	dot, err := os.ReadFile(filepath.Join(w.Dir, ".git"))
	if err != nil {
		return w, err
	}
	w.GitDir, w.DotGit, w.Making = dir, string(dot), false
	return w, nil
}

func dropWorktree(ctx context.Context, w worktree) error {
	off, _ := repoHooksOff(ctx, w.Repo)
	runGit(ctx, "", off, "worktree", []string{"-C", w.Repo, "worktree", "remove", "--force", "--force", w.Dir})
	err := os.RemoveAll(w.Dir)
	git(ctx, w.Repo, "worktree", "prune")
	if _, no := git(ctx, w.Repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+w.Branch); no == nil {
		_, berr := runGit(ctx, "", off, "branch", []string{"-C", w.Repo, "branch", "-D", w.Branch})
		err = errors.Join(err, berr)
	}
	return err
}

func dirName(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
}

// Git in the worktree after the agent: the repository is named explicitly, never discovered from its files.
func (w worktree) after(ctx context.Context, in string, conf []string, args ...string) (string, error) {
	return runGit(ctx, in, conf, args[0], append([]string{"-c", "safe.bareRepository=explicit", "--git-dir=" + w.GitDir, "--work-tree=" + w.Dir, "-C", w.Dir}, args...))
}

func (w worktree) restore() (changed bool, err error) {
	name := filepath.Join(w.Dir, ".git")
	fi, err := os.Lstat(name)
	if err == nil && fi.IsDir() {
		return true, errForeign
	}
	if err == nil && fi.Mode().IsRegular() {
		if b, err := os.ReadFile(name); err == nil && string(b) == w.DotGit {
			return false, nil
		}
	}
	if err == nil {
		err = os.Remove(name)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return true, err
	}
	return true, os.WriteFile(name, []byte(w.DotGit), 0o644)
}

var errForeign = errors.New("the folder has another git repository inside")

// A nested repository brings its own config, and therefore commands.
func (w worktree) foreign(ctx context.Context) (bare []string, err error) {
	has := func(p, name string) bool {
		_, err := os.Lstat(filepath.Join(p, name))
		return !errors.Is(err, fs.ErrNotExist)
	}
	err = filepath.WalkDir(w.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeIrregular != 0 { // A Windows junction: git walks through it.
			return errForeign
		}
		if !d.IsDir() || p == w.Dir {
			return nil
		}
		rel, err := filepath.Rel(w.Dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !has(p, ".git") {
			// Case-insensitive: the branch may be checked out on such a file system.
			names := map[string]bool{}
			in, err := os.ReadDir(p)
			if err != nil {
				return err
			}
			for _, e := range in {
				names[strings.ToLower(e.Name())] = true
			}
			if names["head"] && (names["objects"] || names["commondir"]) {
				bare = append(bare, rel+"/")
			}
			return nil
		}
		if _, err := w.after(ctx, rel+"\x00", nil, "check-ignore", "-q", "-z", "--stdin"); err != nil {
			return errForeign
		}
		return fs.SkipDir
	})
	return bare, err
}

// A filter command from the user's config may live in the worktree, where the agent can edit it.
func (w worktree) filters(ctx context.Context) (off []string, names map[string]bool, err error) {
	out, err := w.after(ctx, "", nil, "config", "-z", "--get-regexp", configured)
	if nothing(err) {
		err = nil
	}
	if err != nil {
		return nil, nil, err
	}
	off = hooksOff(out)
	names = map[string]bool{}
	for _, kv := range strings.Split(out, "\x00") {
		key, cmd, _ := strings.Cut(kv, "\n")
		if !strings.HasPrefix(key, "filter.") || strings.HasPrefix(cmd, "git-lfs ") && !strings.ContainsAny(cmd, ";&|<>`$\n") {
			continue
		}
		off = append(off, key, "")
		name := key[len("filter."):strings.LastIndexByte(key, '.')]
		if !names[name] {
			names[name] = true
			off = append(off, "filter."+name+".required", "false")
		}
	}
	return off, names, nil
}

var (
	mostFiles = 20000
	mostBytes = int64(300 << 20)
)

func (w worktree) fits(names, bare []string) error {
	var size int64
	for _, n := range names {
		for _, b := range bare {
			if strings.HasPrefix(n, b) {
				return &say{"a folder there looks like a git repository, do not run git in it", fmt.Errorf("%q looks like a repository", b)}
			}
		}
		if fi, err := os.Lstat(filepath.Join(w.Dir, filepath.FromSlash(n))); err == nil {
			size += fi.Size()
		}
	}
	if len(names) > mostFiles || size > mostBytes {
		text := fmt.Sprintf("too much for a commit: %d files, %d MB", len(names), size>>20)
		return &say{text, errors.New(text)}
	}
	return nil
}

// The message goes through stdin: the card title in it is untrusted text.
func (w worktree) commit(ctx context.Context, conf []string, filters map[string]bool, bare []string, changed, message string) error {
	var names []string
	for _, x := range strings.Split(changed, "\x00") {
		if len(x) > 3 {
			names = append(names, x[3:])
		}
	}
	if err := w.fits(names, bare); err != nil {
		return err
	}
	if len(filters) > 0 {
		out, err := w.after(ctx, strings.Join(names, "\x00")+"\x00", conf, "check-attr", "-z", "--stdin", "filter")
		if err != nil {
			return err
		}
		for i, f := 2, strings.Split(out, "\x00"); i < len(f); i += 3 {
			if filters[f[i]] {
				return &say{"they go through a git filter, which the program does not run", fmt.Errorf("%q goes through the git filter %q", f[i-2], f[i])}
			}
		}
	}
	if _, err := w.after(ctx, "", conf, "add", "-A"); err != nil {
		return err
	}
	_, err := w.after(ctx, message, conf, "commit", "-q", "--no-verify", "--no-gpg-sign", "--cleanup=whitespace", "-F", "-")
	return err
}

const kept = ", uncommitted changes are kept on the computer"

func closeWorktree(ctx context.Context, w worktree, message string) (string, error) {
	const stuck = "the work is not committed and is kept on the computer"
	if w.GitDir == "" {
		return stuck, errors.New("the git folder of the worktree is not known")
	}
	os.Remove(filepath.Join(w.GitDir, "index.lock"))
	swapped, err := w.restore()
	var bare []string
	if err == nil {
		bare, err = w.foreign(ctx)
	}
	if errors.Is(err, errForeign) {
		return stuck + ": " + err.Error() + ", do not run git in it", err
	}
	if err != nil {
		return stuck, err
	}
	conf, filters, err := w.filters(ctx)
	if err != nil {
		return stuck, err
	}
	status := func() (string, error) {
		return w.after(ctx, "", conf, "status", "--porcelain", "-z", "--untracked-files=all", "--no-renames")
	}
	changed, err := status()
	if err != nil {
		return stuck, err
	}
	at, aside := w.after(ctx, "", conf, "symbolic-ref", "-q", "HEAD")
	left := aside != nil || at != "refs/heads/"+w.Branch
	var undone error
	if changed != "" && !left {
		if undone = w.commit(ctx, conf, filters, bare, changed, message); undone == nil {
			if changed, err = status(); err != nil {
				return stuck, err
			}
		}
	}
	n, err := git(ctx, w.Repo, "rev-list", "--count", w.Base+".."+w.Branch)
	if err != nil {
		return "", err
	}
	note := "no commits"
	if n != "0" {
		note = fmt.Sprintf("branch %s, commits: %s", w.Branch, n)
	}
	if swapped {
		note += ", the agent had changed the .git file of its folder"
	}
	if changed != "" {
		note += kept
		if why := (*say)(nil); errors.As(undone, &why) {
			note += ": " + why.public
		}
	}
	if left {
		note += ", the agent left its branch, the folder is kept on the computer"
	}
	if changed != "" || left {
		return note, undone
	}
	if _, err := runGit(ctx, "", conf, "worktree", []string{"-C", w.Repo, "worktree", "remove", w.Dir}); err != nil {
		return note, err
	}
	if n == "0" {
		_, err = runGit(ctx, "", conf, "branch", []string{"-C", w.Repo, "branch", "-D", w.Branch})
	}
	return note, err
}
