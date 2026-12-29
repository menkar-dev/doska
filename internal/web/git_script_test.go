package web

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// Runs the downloaded script with the real git, sh and curl of the machine.
func TestGitScript(t *testing.T) {
	sh, err := exec.LookPath("sh")
	for _, tool := range []string{"git", "curl"} {
		if _, e := exec.LookPath(tool); e != nil {
			err = e
		}
	}
	if err != nil {
		t.Skip(err)
	}
	e := newOneProject(t)
	id := e.card(t, "infra", "one")
	key := fmt.Sprintf("%d", id)
	store.Must(t, e.st.DB.QueryRow(`SELECT p.prefix || '-' || t.seq FROM tasks t JOIN projects p ON p.key = t.project WHERE t.id = `+key).Scan(&key))

	// the board the hooks see: it can be switched off and made slow
	var down, slow, busy bool
	var posts atomic.Int32
	board := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		if busy {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if slow {
			time.Sleep(8 * time.Second)
		}
		if down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		req, _ := http.NewRequest(r.Method, e.srv.URL+r.URL.Path, r.Body)
		req.Header = r.Header
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer res.Body.Close()
		w.WriteHeader(res.StatusCode)
		io.Copy(w, res.Body)
	}))
	t.Cleanup(board.Close)
	_, token := gitConnect(t, e, "infra")
	script := string(e.admin.want(t, "GET", "/api/v1/projects/infra/git/script", nil, 200))
	script = strings.Replace(script, "url='"+e.srv.URL+"'", "url='"+board.URL+"'", 1)

	root := t.TempDir()
	home := filepath.Join(root, "home")
	store.Must(t, os.MkdirAll(home, 0o755))
	installer := filepath.Join(root, "doska-git.sh")
	store.Must(t, os.WriteFile(installer, []byte(script), 0o644))
	env := append(os.Environ(), "HOME="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME="+home, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Lydia", "GIT_AUTHOR_EMAIL=l@example.com", "GIT_COMMITTER_NAME=Lydia", "GIT_COMMITTER_EMAIL=l@example.com")
	// every argument the script hands to another program, as far as PATH reaches it
	shims, argv := filepath.Join(root, "shims"), filepath.Join(root, "argv")
	store.Must(t, os.MkdirAll(shims, 0o755))
	for _, tool := range []string{"curl", "grep", "sed", "cat", "hostname"} {
		if real, err := exec.LookPath(tool); err == nil {
			store.Must(t, os.WriteFile(filepath.Join(shims, tool), fmt.Appendf(nil, "#!/bin/sh\nprintf '%%s\\n' \"%s $*\" >>'%s'\nexec '%s' \"$@\"\n",
				tool, filepath.ToSlash(argv), filepath.ToSlash(real)), 0o755))
		}
	}
	env = append(env, "PATH="+shims+string(os.PathListSeparator)+os.Getenv("PATH"))
	run := func(dir string, extra []string, name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir, cmd.Env = dir, append(env, extra...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		if strings.Contains(string(out), token) {
			t.Fatalf("%s %v prints the token", name, args)
		}
		return string(out)
	}
	remote := filepath.Join(root, "greenhouse-api.git")
	repo := filepath.Join(root, "work")
	run(root, nil, "git", "init", "-q", "--bare", "-b", "main", remote)
	run(root, nil, "git", "clone", "-q", remote, repo)
	git := func(args ...string) string { return run(repo, nil, "git", args...) }
	git("checkout", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "start")
	git("push", "-q", "origin", "main")

	// read from GitHub, pushed to the local one: the script names the repository and nothing else of the address
	git("remote", "set-url", "origin", "https://lydia:sesame@github.com/lydia/greenhouse-api.git")
	git("remote", "set-url", "--push", "origin", remote)

	// somebody else's hooks, in shell and not
	hooks := filepath.Join(repo, ".git", "hooks")
	mine := "#!/bin/sh\necho ran >>\"$(git rev-parse --git-common-dir)/mine-post-commit\"\n"
	store.Must(t, os.WriteFile(filepath.Join(hooks, "post-commit"), []byte(mine), 0o755))
	// reads what git feeds pre-push: our block must hand it over untouched
	push := "#!/bin/sh\ncat >>\"$(git rev-parse --git-common-dir)/mine-pre-push\"\n"
	store.Must(t, os.WriteFile(filepath.Join(hooks, "pre-push"), []byte(push), 0o755))

	// a dispatcher that picks its job by its name, linked as a hook, and a hook that another one links to
	common := `"$(git rev-parse --git-common-dir)`
	dispatch := "#!/bin/sh\nbasename \"$0\" >>" + common + "/dispatched\"\n[ ! -f " + common + "/refuse\" ] || exit 3\n"
	store.Must(t, os.WriteFile(filepath.Join(hooks, "dispatch"), []byte(dispatch), 0o755))
	links := map[string]string{}
	if os.Symlink("dispatch", filepath.Join(hooks, "post-checkout")) == nil {
		store.Must(t, os.WriteFile(filepath.Join(hooks, "post-merge"), []byte(dispatch), 0o755))
		store.Must(t, os.Symlink("post-merge", filepath.Join(hooks, "post-rewrite")))
		links["post-checkout"], links["post-rewrite"] = "dispatch", "post-merge"
	}
	ran := func(name string) bool {
		n, _ := os.ReadFile(filepath.Join(repo, ".git", "dispatched"))
		return slices.Contains(strings.Fields(string(n)), name)
	}

	out := run(repo, []string{"DOSKA_TOKEN=" + token}, sh, installer)
	if !strings.Contains(out, "greenhouse-api is connected") {
		t.Fatalf("install: %s", out)
	}
	run(repo, []string{"DOSKA_TOKEN=" + token}, sh, installer) // again: nothing doubles
	body, err := os.ReadFile(filepath.Join(hooks, "post-commit"))
	store.Must(t, err)
	if strings.Count(string(body), "# >>> doska-git") != 1 || !strings.Contains(string(body), "echo ran") {
		t.Fatalf("post-commit:\n%s", body)
	}

	wait := func(what string, ok func() bool) {
		t.Helper()
		for until := time.Now().Add(40 * time.Second); !ok(); time.Sleep(200 * time.Millisecond) {
			if time.Now().After(until) {
				queued, _ := filepath.Glob(filepath.Join(repo, ".git", "doska", "queue", "*"))
				t.Fatalf("%s: not delivered, queued %v", what, queued)
			}
		}
	}
	has := func(title string) func() bool {
		return func() bool {
			return e.count(t, fmt.Sprintf(`SELECT COUNT(*) FROM git_commits WHERE task_id = %d AND title = '%s'`, id, title)) == 1
		}
	}
	git("checkout", "-q", "-b", key+"-soil")
	wait("checkout", func() bool { return e.count(t, `SELECT COUNT(*) FROM git_branches`) == 1 })
	git("commit", "-q", "--allow-empty", "-m", "first")
	wait("commit", has("first"))
	if n, _ := os.ReadFile(filepath.Join(repo, ".git", "mine-post-commit")); !strings.Contains(string(n), "ran") {
		t.Fatal("the hook that was there is not run")
	}

	if len(links) > 0 {
		git("commit", "-q", "--amend", "--allow-empty", "-m", "first")
		for _, name := range []string{"post-checkout", "post-rewrite"} {
			if !ran(name) {
				t.Fatalf("the linked hook was not run as %s", name)
			}
		}
		// the foreign hook's own refusal still counts
		store.Must(t, os.WriteFile(filepath.Join(repo, ".git", "refuse"), nil, 0o644))
		cmd := exec.Command("git", "checkout", "-q", "main")
		cmd.Dir, cmd.Env = repo, env
		if err := cmd.Run(); err == nil {
			t.Fatal("the foreign hook's exit code is lost")
		}
		store.Must(t, os.Remove(filepath.Join(repo, ".git", "refuse")))
		git("checkout", "-q", key+"-soil")
	}

	// a board that says "later" is asked once, not in a loop
	time.Sleep(2 * time.Second)
	busy = true
	posts.Store(0)
	git("commit", "-q", "--allow-empty", "-m", "while busy")
	time.Sleep(3 * time.Second)
	if n := posts.Load(); n != 1 {
		t.Fatalf("a refused report was sent %d times", n)
	}
	busy = false

	// a slow board does not hold git back, a missing one loses nothing
	slow = true
	started := time.Now()
	git("commit", "-q", "--allow-empty", "-m", "while slow")
	git("push", "-q", "origin", key+"-soil")
	if took := time.Since(started); took > 6*time.Second {
		t.Fatalf("commit and push took %v", took)
	}
	slow = false
	wait("slow", has("while slow"))
	if n, _ := os.ReadFile(filepath.Join(repo, ".git", "mine-pre-push")); !strings.Contains(string(n), "refs/heads/"+key+"-soil") {
		t.Fatalf("pre-push got %q", n)
	}
	down = true
	git("commit", "-q", "--allow-empty", "-m", "while down")
	time.Sleep(2 * time.Second)
	down = false
	git("commit", "-q", "--allow-empty", "-m", "after")
	wait("kept", has("while down"))
	wait("after", has("after"))
	wait("after busy", has("while busy"))

	// amend replaces, a worktree shares the hooks
	git("commit", "-q", "--amend", "--allow-empty", "-m", "amended")
	wait("amend", has("amended"))
	wait("amend removes the old one", func() bool { return !has("after")() })
	tree := filepath.Join(root, "tree")
	git("worktree", "add", "-q", "-b", key+"-tree", tree)
	run(tree, nil, "git", "commit", "-q", "--allow-empty", "-m", "from the worktree")
	wait("worktree", has("from the worktree"))

	// a rebase replaces the rewritten commits instead of adding to them
	git("checkout", "-q", "main")
	git("commit", "-q", "--allow-empty", "-m", "moved on")
	git("checkout", "-q", key+"-soil")
	old := strings.TrimSpace(git("rev-parse", "HEAD"))
	git("rebase", "-q", "--no-ff", "main")
	rows := func(where string) int { return e.count(t, `SELECT COUNT(*) FROM git_commits WHERE `+where) }
	wait("rebase", func() bool {
		return rows(`sha = '`+old+`'`) == 0 && has("amended")()
	})

	var named string
	store.Must(t, e.st.DB.QueryRow(`SELECT suggested FROM git_remotes`).Scan(&named))
	if named != "lydia/greenhouse-api" {
		t.Fatalf("github: %q", named)
	}

	// the token stays inside .git
	if status := git("status", "--porcelain"); status != "" {
		t.Fatalf("the repository changed: %s", status)
	}

	run(tree, nil, sh, installer, "--remove")
	for name, want := range map[string]string{"post-commit": mine, "pre-push": push} {
		got, err := os.ReadFile(filepath.Join(hooks, name))
		if err != nil || string(got) != want {
			t.Errorf("%s after --remove: %v %q", name, err, got)
		}
	}
	for name, want := range links {
		if got, err := os.Readlink(filepath.Join(hooks, name)); err != nil || got != want {
			t.Errorf("%s after --remove: %v %q", name, err, got)
		}
	}
	calls, err := os.ReadFile(argv)
	store.Must(t, err)
	if strings.Contains(string(calls), token[17:]) {
		t.Errorf("the token is in the arguments of a process")
	}
	// git on Windows puts its own programs first on PATH, so only elsewhere are the hooks surely seen
	if runtime.GOOS != "windows" && !strings.Contains(string(calls), "curl -q -K -") {
		t.Errorf("the calls were not watched")
	}
	left := []string{"hooks/pre-doska.d", "doska"}
	if len(links) == 0 {
		left = append(left, "hooks/post-merge", "hooks/post-checkout")
	}
	for _, gone := range left {
		if _, err := os.Stat(filepath.Join(repo, ".git", gone)); !os.IsNotExist(err) {
			t.Errorf("%s is left", gone)
		}
	}
}
