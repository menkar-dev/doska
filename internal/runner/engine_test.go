package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/runner/sys"
)

// TestMain: этот же бинарь служит агентом и проверкой перед запуском.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == sys.GuardCommand {
		os.Exit(sys.Guard(os.Args[2:]))
	}
	if name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"); slices.Contains(hookNames, name) {
		os.WriteFile(filepath.Join(os.Getenv("FAKE_OUT"), "ran-"+name), nil, 0o600)
		return
	}
	if len(os.Args) > 2 && os.Args[1] == "fake" {
		fakeAgent(os.Args[2:])
		return
	}
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		os.Setenv("GIT_"+who+"_NAME", "person")
		os.Setenv("GIT_"+who+"_EMAIL", "person@example.com")
	}
	os.Exit(m.Run())
}

// hookNames — хуки, до которых доходят worktree, status, add, commit и checkout.
var hookNames = []string{"post-checkout", "post-index-change", "pre-commit", "prepare-commit-msg", "commit-msg", "post-commit",
	"reference-transaction"}

// hookPlaces — папки, на которые мог бы прийтись относительный или «пустой» путь хуков.
var hookPlaces = []string{"hooks", "NUL/hooks", "nul/hooks", "dev/null/hooks", "null/hooks"}

func plantHooks(logf func(string, ...any), dir string) {
	if runtime.GOOS == "windows" { // папку NUL обычный путь не создаст, а Git Bash и этот — создают
		abs, _ := filepath.Abs(".")
		if !filepath.IsAbs(dir) {
			dir = abs + `\` + dir
		}
		dir = `\\?\` + filepath.FromSlash(dir)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		logf("%s: %v", dir, err)
		return
	}
	raw, err := os.ReadFile(os.Args[0])
	if err != nil {
		logf("%v", err)
		return
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	one := filepath.Join(dir, hookNames[0]+ext)
	os.WriteFile(one, raw, 0o700)
	for _, h := range hookNames[1:] {
		os.Link(one, filepath.Join(dir, h+ext))
	}
}

type fakeReport struct {
	Args []string
	Env  []string
	Dir  string
}

func fakeAgent(args []string) {
	out := os.Getenv("FAKE_OUT")
	switch args[0] {
	case "report", "commit", "hang", "leave", "push":
		dir, _ := os.Getwd()
		b, _ := json.Marshal(fakeReport{Args: args, Env: os.Environ(), Dir: dir})
		os.WriteFile(filepath.Join(out, os.Getenv("DOSKA_ISSUE")+".json"), b, 0o600)
	}
	sh := func(name string, a ...string) error {
		c := exec.Command(name, a...)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		return c.Run()
	}
	child := func() {
		c := exec.Command(os.Args[0], "fake", "tick", filepath.Join(out, "tick-"+os.Getenv("DOSKA_ISSUE")))
		if err := c.Start(); err != nil {
			panic(err)
		}
	}
	switch args[0] {
	case "commit":
		os.WriteFile("work.txt", []byte("work"), 0o600)
		sh("git", "add", ".")
		sh("git", "-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-q", "-m", "work")
	case "push":
		if sh("git", "push", "origin", "HEAD:refs/heads/pushed") != nil {
			os.Exit(7)
		}
	case "dirty":
		os.WriteFile("draft.txt", []byte("draft"), 0o600)
		os.Exit(3)
	case "hook": // пишет хук в рабочую копию и коммитит
		os.Mkdir(".githooks", 0o700)
		for _, h := range []string{"pre-commit", "post-index-change"} {
			os.WriteFile(".githooks/"+h, []byte("#!/bin/sh\necho ran > \"$FAKE_OUT/hook-$DOSKA_ISSUE\"\n"), 0o700)
		}
		sh("git", "add", ".")
		if sh("git", "-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-q", "-m", "work") != nil {
			os.Exit(5)
		}
	case "detach":
		sh("git", "checkout", "-q", "--detach")
		sh("git", "-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-q", "--allow-empty", "-m", "aside")
	case "plant": // раскладывает хуки всюду, куда git мог бы за ними прийти
		os.WriteFile(".gitignore", []byte("hooks\n"), 0o600)
		for _, dir := range hookPlaces {
			plantHooks(func(f string, a ...any) { fmt.Printf(f+"\n", a...) }, dir)
		}
		os.WriteFile("work.txt", []byte("work"), 0o600)
		if len(args) > 1 {
			os.Exit(4)
		}
	case "bare":
		os.MkdirAll("x/refs", 0o700)
		os.WriteFile("x/Head", []byte("ref: refs/heads/main\n"), 0o600)
		if args[1] == "objects" {
			os.Mkdir("x/Objects", 0o700)
			os.WriteFile("x/Objects/keep", nil, 0o600)
		} else {
			os.WriteFile("x/commondir", []byte("../y\n"), 0o600)
		}
	case "trap": // подсовывает git свои репозитории: в подпапке и вместо своего, сам зовёт git и оставляет замок
		mark := func(n string) string {
			return "echo ran > '" + filepath.ToSlash(filepath.Join(out, "trap-"+n)) + "'; cat"
		}
		bare := func(dir string) {
			os.MkdirAll(dir+"/objects", 0o700)
			os.MkdirAll(dir+"/refs", 0o700)
			os.WriteFile(dir+"/objects/keep", nil, 0o600)
			os.WriteFile(dir+"/refs/keep", nil, 0o600)
			os.WriteFile(dir+"/HEAD", []byte("ref: refs/heads/main\n"), 0o600)
			os.WriteFile(dir+"/config", []byte(fmt.Sprintf("[core]\n\trepositoryformatversion = 0\n\tworktree = ..\n\tfsmonitor = %q\n[filter \"m\"]\n\tclean = %q\n",
				mark(args[1]+"-monitor"), mark(args[1]+"-filter"))), 0o600)
		}
		os.WriteFile("work.txt", []byte("work"), 0o600)
		os.WriteFile(".gitattributes", []byte("*.txt filter=m\n"), 0o600)
		os.WriteFile(".gitignore", []byte("x\n"), 0o600)
		bare("x")
		c := exec.Command("git", "add", "-A")
		c.Dir = "x"
		c.Run()
		sh("git", "-C", "x", "status")
		switch args[1] {
		case "swap":
			os.Remove(".git")
			os.WriteFile(".git", []byte("gitdir: x\n"), 0o600)
		case "gone":
			os.Remove(".git")
		case "nested":
			os.Mkdir("y", 0o700)
			bare("y/.git")
		}
		sh("git", "status")
		if dir := os.Getenv("GIT_DIR"); dir != "" {
			os.WriteFile(filepath.Join(dir, "index.lock"), nil, 0o600)
		}
	case "elsewhere": // тест, который заводит себе репозиторий
		sh("git", "init", "-q", out+"/own")
		c := exec.Command("git", "-C", out+"/own", "rev-parse", "--absolute-git-dir")
		b, _ := c.Output()
		os.WriteFile(filepath.Join(out, "elsewhere-"+os.Getenv("DOSKA_ISSUE")), b, 0o600)
	case "fail":
		fmt.Println("boom")
		os.Exit(3)
	case "hang":
		child()
		time.Sleep(10 * time.Minute)
	case "leave":
		child()
		time.Sleep(300 * time.Millisecond)
	case "tick": // живой потомок пишет, пока жив
		for i := 0; ; i++ {
			os.WriteFile(args[1], []byte(strconv.Itoa(i)), 0o600)
			time.Sleep(20 * time.Millisecond)
		}
	case "deny":
		if b, err := os.ReadFile(args[1]); err == nil {
			fmt.Printf("%s\nsecond line\n", b)
			os.Exit(1)
		}
	}
}

// bench — программа, папка, репозиторий и заглушка доски.
type bench struct {
	t      *testing.T
	s      *stub
	h      Home
	repo   string
	out    string
	log    *syncBuf
	stops  []func()
	minute time.Duration
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func testGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(context.Background(), dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func newBench(t *testing.T) *bench {
	t.Helper()
	b := &bench{t: t, s: newStub(t), repo: filepath.Join(t.TempDir(), "repo with space"), out: t.TempDir(), log: &syncBuf{}}
	t.Setenv(HomeEnv, filepath.Join(t.TempDir(), "home"))
	t.Setenv("FAKE_OUT", b.out)
	var err error
	if b.h, err = OpenHome(); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(b.repo, 0o700)
	testGit(t, b.repo, "init", "-q", "-b", "main")
	testGit(t, b.repo, "commit", "-q", "--allow-empty", "-m", "first")
	b.settings(func(*Settings) {})
	t.Cleanup(b.stop)
	return b
}

func fake(args ...string) Role {
	return Role{Command: append([]string{os.Args[0], "fake"}, args...), PassEnv: []string{"FAKE_OUT"}}
}

func (b *bench) settings(change func(*Settings)) {
	b.t.Helper()
	s := &Settings{MaxAgents: 2, Timeout: 5, Projects: map[string]Project{"demo": {Repo: b.repo}},
		Roles: map[string]Role{"dev": fake("report", "{issue}"), "commit": fake("commit"), "fail": fake("fail"), "hang": fake("hang"),
			"leave": fake("leave"), "dirty": fake("dirty"), "hook": fake("hook"), "detach": fake("detach"), "push": fake("push")}}
	change(s)
	if err := saveSettings(b.h.settings(), s); err != nil {
		b.t.Fatal(err)
	}
}

// start поднимает программу; возвращённая функция заканчивает её.
func (b *bench) start() func() {
	ctx, cancel := context.WithCancel(context.Background())
	e := newEngine(b.h, Credential{Board: b.s.srv.URL, Token: testToken}, log.New(b.log, "", 0))
	e.poll, e.grace, e.beatMin = 300*time.Millisecond, 2*time.Second, time.Second
	if b.minute > 0 {
		e.minute = b.minute
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := e.Run(ctx); err != nil {
			b.t.Error(err)
		}
	}()
	stop := func() { cancel(); <-done }
	b.stops = append(b.stops, stop)
	return stop
}

func (b *bench) stop() {
	for _, f := range b.stops {
		f()
	}
	if b.t.Failed() {
		b.t.Logf("журнал:\n%s", b.log)
	}
}

func (b *bench) report(key string) fakeReport {
	b.t.Helper()
	var r fakeReport
	raw, err := os.ReadFile(filepath.Join(b.out, key+".json"))
	if err != nil {
		b.t.Fatal(err)
	}
	json.Unmarshal(raw, &r)
	return r
}

// ticks ждёт, что потомок агента жив.
func (b *bench) ticks(key string) string {
	b.t.Helper()
	name := filepath.Join(b.out, "tick-"+key)
	for i := 0; i < 1000; i++ {
		if _, err := os.Stat(name); err == nil {
			return name
		}
		time.Sleep(10 * time.Millisecond)
	}
	b.t.Fatal("потомок агента не поднялся")
	return ""
}

// silent — потомок больше не пишет.
func (b *bench) silent(name string) {
	b.t.Helper()
	if ticking(name) {
		b.t.Fatal("потомок агента ещё жив")
	}
}

func ticking(name string) bool {
	one, _ := os.ReadFile(name)
	time.Sleep(300 * time.Millisecond)
	two, _ := os.ReadFile(name)
	return !bytes.Equal(one, two)
}

func (b *bench) noRecords() {
	b.t.Helper()
	for i := 0; ; i++ {
		rs, err := b.h.records() // в Windows чтение сталкивается с заменой файла: спрашиваем ещё раз
		if err == nil && len(rs) == 0 {
			return
		}
		if i > 1500 {
			b.t.Fatalf("записи не убраны: %d %v", len(rs), err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunToTheEnd(t *testing.T) {
	b := newBench(t)
	b.settings(func(s *Settings) { s.Roles["dev"] = fake("report", "work on {issue}, a \"quoted\" & word") })
	b.start()
	r := b.s.add(7, "TSK-12", "dev", "bot-dev-1")
	v := b.s.waitState(r, outDone)
	if !v.WasRunning || v.Reason != "no commits" || v.Claims != 1 || v.Finishes != 1 {
		t.Fatalf("%+v", v)
	}
	got := b.report("TSK-12")
	if want := []string{"report", `work on TSK-12, a "quoted" & word`}; !slices.Equal(got.Args, want) {
		t.Fatalf("команда: %q", got.Args)
	}
	for _, want := range []string{"DOSKA_ISSUE=TSK-12", "DOSKA_AGENT=bot-dev-1", "DOSKA_ROLE=dev", "GIT_ALLOW_PROTOCOL=none"} {
		if !slices.Contains(got.Env, want) {
			t.Errorf("нет %s", want)
		}
	}
	if !strings.HasSuffix(filepath.ToSlash(got.Dir), "worktrees/demo/TSK-12-7") {
		t.Errorf("рабочая копия: %s", got.Dir)
	}
	b.noRecords()
	if out := testGit(t, b.repo, "worktree", "list"); strings.Contains(out, "TSK-12") {
		t.Errorf("пустая рабочая копия осталась: %s", out)
	}
	if out := testGit(t, b.repo, "branch", "--list", "agent/*"); out != "" {
		t.Errorf("пустая ветка осталась: %s", out)
	}
}

func TestCommitsAndDrafts(t *testing.T) {
	b := newBench(t)
	b.start()
	c, d := b.s.add(1, "TSK-1", "commit", "a"), b.s.add(2, "TSK-2", "dirty", "b")
	if v := b.s.waitState(c, outDone); v.Reason != "branch agent/TSK-1-1, commits: 1" {
		t.Errorf("%q", v.Reason)
	}
	if v := b.s.waitState(d, outFailed); v.Reason != "exit code 3; branch agent/TSK-2-2, commits: 1" {
		t.Errorf("%q", v.Reason)
	}
	b.noRecords()
	if out := testGit(t, b.repo, "log", "--format=%s", "-1", "agent/TSK-1-1"); out != "work" {
		t.Errorf("коммит агента: %q", out)
	}
	if out := testGit(t, b.repo, "log", "--format=%s", "-1", "main"); out != "first" {
		t.Errorf("ветка человека тронута: %q", out)
	}
	if out := testGit(t, b.repo, "show", "--format=%an %B", "--name-only", "agent/TSK-2-2"); out != "person TSK-2: work of the agent\n\nLeft by the agent \"b\", launch 2.\nThe work is not finished.\n\n\ndraft.txt" {
		t.Errorf("коммит программы: %q", out)
	}
	if kept, _ := filepath.Glob(filepath.Join(b.h.Dir, "worktrees", "demo", "*")); len(kept) > 0 {
		t.Errorf("рабочие копии остались: %s", kept)
	}
}

func TestPushIsOffByDefault(t *testing.T) {
	b := newBench(t)
	remote := t.TempDir()
	testGit(t, remote, "init", "-q", "--bare")
	testGit(t, b.repo, "remote", "add", "origin", remote)
	b.start()
	b.s.waitState(b.s.add(1, "TSK-1", "push", "a"), outFailed)
	if out := testGit(t, remote, "for-each-ref"); out != "" {
		t.Fatalf("отправлено: %s", out)
	}
	b.settings(func(s *Settings) { s.Projects["demo"] = Project{Repo: b.repo, GitRemotes: true} })
	b.s.waitState(b.s.add(2, "TSK-2", "push", "a"), outDone)
}

// Хуки лежат в самом репозитории, и агент может их поправить: ни его коммит, ни уборка за ним их не выполняют.
func TestHooksAreOffByDefault(t *testing.T) {
	b := newBench(t)
	testGit(t, b.repo, "config", "core.hooksPath", ".githooks")
	b.start()
	if v := b.s.waitState(b.s.add(1, "TSK-1", "hook", "a"), outDone); v.Reason != "branch agent/TSK-1-1, commits: 1" {
		t.Errorf("%q", v.Reason)
	}
	b.noRecords()
	if _, err := os.Stat(filepath.Join(b.out, "hook-TSK-1")); err == nil {
		t.Fatal("хук выполнен")
	}
	b.settings(func(s *Settings) {
		s.Projects["demo"] = Project{Repo: b.repo, GitHooks: true}
	})
	b.s.waitState(b.s.add(2, "TSK-2", "hook", "a"), outDone)
	if _, err := os.Stat(filepath.Join(b.out, "hook-TSK-2")); err != nil {
		t.Error("git_hooks не действует, и проверка выше ничего не проверяет")
	}
}

// Агент подсунул git свои настройки: ни его команды, ни уборка программы их не выполняют, а работа цела.
func TestRepositoriesOfTheAgentRunNothing(t *testing.T) {
	b := newBench(t)
	b.settings(func(s *Settings) {
		for _, r := range []string{"swap", "gone", "nested"} {
			s.Roles[r] = fake("trap", r)
		}
	})
	b.start()
	for i, r := range []string{"swap", "gone"} {
		key := fmt.Sprintf("TSK-%d", i+1)
		v := b.s.waitState(b.s.add(int64(i+1), key, r, "a"), outDone)
		if want := fmt.Sprintf("branch agent/%s-%d, commits: 1, the agent had changed the .git file of its folder", key, i+1); v.Reason != want {
			t.Errorf("%s: %q", r, v.Reason)
		}
		if out := testGit(t, b.repo, "show", fmt.Sprintf("agent/%s-%d:work.txt", key, i+1)); out != "work" {
			t.Errorf("%s: %q", r, out)
		}
	}
	if v := b.s.waitState(b.s.add(3, "TSK-3", "nested", "a"), outDone); !strings.Contains(v.Reason, "another git repository inside") {
		t.Errorf("%q", v.Reason)
	}
	b.noRecords()
	if ran, _ := filepath.Glob(filepath.Join(b.out, "trap-*")); len(ran) > 0 {
		t.Errorf("выполнено: %s", ran)
	}
	if raw, _ := os.ReadFile(filepath.Join(b.h.Dir, "worktrees", "demo", "TSK-3-3", "work.txt")); string(raw) != "work" {
		t.Error("работа не осталась в папке")
	}
}

// Команда фильтра из настроек человека может лежать в рабочей копии, где её правил агент.
func TestFiltersAreNotRun(t *testing.T) {
	b := newBench(t)
	os.WriteFile(filepath.Join(b.repo, ".gitattributes"), []byte("draft.* filter=tool\n"), 0o600)
	testGit(t, b.repo, "add", ".")
	testGit(t, b.repo, "commit", "-q", "-m", "attributes")
	ran := filepath.ToSlash(filepath.Join(b.out, "filter"))
	testGit(t, b.repo, "config", "filter.tool.clean", "echo ran > '"+ran+"'; cat")
	testGit(t, b.repo, "config", "filter.tool.required", "true")
	testGit(t, b.repo, "config", "filter.lfs.process", "git-lfs filter-process")
	b.start()
	if v := b.s.waitState(b.s.add(1, "TSK-1", "dirty", "a"), outFailed); v.Reason != "exit code 3; no commits"+kept+": they go through a git filter, which the program does not run" {
		t.Errorf("%q", v.Reason)
	}
	b.s.waitState(b.s.add(2, "TSK-2", "commit", "a"), outDone)
	if _, err := os.Stat(ran); err == nil {
		t.Error("фильтр выполнен")
	}
	dir := filepath.Join(b.h.Dir, "worktrees", "demo", "TSK-1-1")
	w := worktree{Repo: b.repo, Dir: dir, GitDir: testGit(t, dir, "rev-parse", "--absolute-git-dir")}
	if off, names, err := w.filters(context.Background()); err != nil || !names["tool"] || names["lfs"] || len(off) != 4 {
		t.Errorf("%q %v %v", off, names, err)
	}
}

func TestTitleGoesToTheCommitAsText(t *testing.T) {
	b := newBench(t)
	if err := b.h.saveAgentToken(b.s.srv.URL, "dsk_good"); err != nil {
		t.Fatal(err)
	}
	b.start()
	b.s.waitState(b.s.add(1, "TSK-1", "dirty", "a"), outFailed)
	if out := testGit(t, b.repo, "log", "-1", "--format=%s|%(trailers)", "agent/TSK-1-1"); out != `TSK-1: --amend $(calc) "x" Co-authored-by: someone <s@example.com>|` {
		t.Errorf("%q", out)
	}
}

// Другой репозиторий git внутри агента находит, только если это разрешил человек.
func TestAgentGitIsPinned(t *testing.T) {
	b := newBench(t)
	b.settings(func(s *Settings) { s.Roles["dev"] = fake("elsewhere") })
	b.start()
	b.s.waitState(b.s.add(1, "TSK-1", "dev", "a"), outDone)
	b.settings(func(s *Settings) {
		s.Roles["dev"] = fake("elsewhere")
		s.Projects["demo"] = Project{Repo: b.repo, AgentGit: true}
	})
	b.s.waitState(b.s.add(2, "TSK-2", "dev", "a"), outDone)
	for key, want := range map[string]string{"TSK-1": "/worktrees/TSK-1-1", "TSK-2": "/own/.git"} {
		if raw, _ := os.ReadFile(filepath.Join(b.out, "elsewhere-"+key)); !strings.HasSuffix(strings.TrimSpace(string(raw)), want) {
			t.Errorf("%s: %q", key, raw)
		}
	}
}

func TestEnvironmentIsAShortList(t *testing.T) {
	b := newBench(t)
	t.Setenv("SOME_TOKEN", "one")
	t.Setenv("NAMED_KEY", "two")
	t.Setenv("LC_TIME", "C")
	b.settings(func(s *Settings) {
		r := fake("report")
		r.PassEnv, r.Env = append(r.PassEnv, "NAMED_KEY"), map[string]string{"OWN": "three"}
		s.Roles["dev"] = r
	})
	b.start()
	b.s.waitState(b.s.add(1, "TSK-1", "dev", "a"), outDone)
	env := strings.Join(b.report("TSK-1").Env, "\n")
	for _, want := range []string{"NAMED_KEY=two", "OWN=three", "LC_TIME=C", "safe.bareRepository"} {
		if !strings.Contains(env, want) {
			t.Errorf("нет %s", want)
		}
	}
	for _, no := range []string{"SOME_TOKEN", "GIT_AUTHOR_NAME", HomeEnv} {
		if strings.Contains(env, no) {
			t.Errorf("агент получил %s", no)
		}
	}
}

// Папка хуков программы не может появиться в рабочей копии ни под каким именем: относительный путь NUL\hooks в
// Windows был обычной папкой. Хуки — копии этого же бинаря: сценарий Windows по такому пути не запускает.
func TestHooksOfTheAgentHaveNoPlace(t *testing.T) {
	b := newBench(t)
	b.settings(func(s *Settings) {
		s.Roles["dev"] = fake("plant")
		s.Roles["fail"] = fake("plant", "fail")
	})
	os.WriteFile(filepath.Join(b.repo, "seed"), nil, 0o600)
	testGit(t, b.repo, "add", ".")
	testGit(t, b.repo, "commit", "-q", "-m", "seed")
	for _, dir := range hookPlaces {
		plantHooks(t.Logf, filepath.Join(b.repo, dir))
	}
	b.start()
	want := "branch agent/TSK-1-1, commits: 1"
	if runtime.GOOS == "windows" { // папку NUL программа прочесть не может, а чего не видела, того не коммитит
		want = "the work is not committed and is kept on the computer"
	}
	if v := b.s.waitState(b.s.add(1, "TSK-1", "dev", "a"), outDone); v.Reason != want {
		t.Errorf("%q", v.Reason)
	}
	b.s.waitState(b.s.add(2, "TSK-2", "fail", "a"), outFailed)
	b.noRecords()

	// Каждая команда git сама по себе, без проверок, которые стоят перед ней.
	ctx := context.Background()
	w, err := planWorktree(ctx, Project{Repo: b.repo}, b.h.path("worktrees"), "demo", "TSK-3", 3)
	if err == nil {
		w, err = addWorktree(ctx, w)
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range hookPlaces {
		plantHooks(t.Logf, filepath.Join(w.Dir, dir))
	}
	os.WriteFile(filepath.Join(w.Dir, "work.txt"), []byte("work"), 0o600)
	for _, args := range [][]string{{"status", "--porcelain"}, {"add", "work.txt"}, {"commit", "-q", "-m", "x"}, {"checkout", "-q", "--detach"}} {
		if _, err := w.after(ctx, "", nil, args...); err != nil {
			t.Errorf("%s: %v", args[0], err)
		}
	}
	if ran, _ := filepath.Glob(filepath.Join(b.out, "ran-*")); len(ran) > 0 {
		t.Errorf("выполнены хуки: %s", ran)
	}

	// Те же действия с настоящей папкой хуков: метки появляются, значит, проверка выше что-то проверяет.
	live := []string{"core.hooksPath=" + filepath.ToSlash(filepath.Join(b.repo, hookPlaces[0]))}
	at := filepath.Join(t.TempDir(), "w")
	run := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", live[0]}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%s %s", out, err)
		}
	}
	run(b.repo, "worktree", "add", "-q", "-b", "live", at)
	os.WriteFile(filepath.Join(at, "work.txt"), []byte("work"), 0o600)
	run(at, "add", "-A")
	run(at, "commit", "-q", "-m", "live")
	run(at, "checkout", "-q", "--detach")
	for _, h := range hookNames {
		if _, err := os.Stat(filepath.Join(b.out, "ran-"+h)); err != nil {
			t.Errorf("хук %s не сработал и там, где должен", h)
		}
	}
}

func TestHooksKeepOtherGitSettings(t *testing.T) {
	if !filepath.IsAbs(filepath.FromSlash(noHooks)) {
		t.Fatalf("папка хуков названа не полным путём: %s", noHooks)
	}
	b := newBench(t)
	testGit(t, b.repo, "config", "hook.the linter.command", "./lint.sh")
	testGit(t, b.repo, "config", "hook.the linter.event", "post-commit")
	off, err := repoHooksOff(context.Background(), b.repo)
	if err != nil || !slices.Equal(off, []string{"hook.the linter.enabled", "false"}) {
		t.Fatalf("%q %v", off, err)
	}
	env := gitConfig([]string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=bot"}, append(off, "core.hooksPath", noHooks)...)
	c := exec.Command("git", "config", "--get-regexp", "^(user.name|core.hookspath|hook.*enabled)$")
	c.Dir, c.Env = b.repo, append(os.Environ(), env...)
	if out, err := c.Output(); err != nil || !strings.Contains(string(out), "user.name bot") || !strings.Contains(string(out), noHooks) || !strings.Contains(string(out), "enabled false") {
		t.Fatalf("%s %v", out, err)
	}
}

func TestOnlyFullPathsAreSearched(t *testing.T) {
	full, sep := t.TempDir(), string(os.PathListSeparator)
	got := fullPaths([]string{"A=1", "Path=." + sep + full + sep + sep + "bin", "B=."})
	if !slices.Equal(got, []string{"A=1", "Path=" + full, "B=."}) {
		t.Errorf("%q", got)
	}
	if runtime.GOOS == "windows" { // только там папка с разделителем в имени пишется в кавычках
		if got = fullPaths([]string{`PATH="C:\a;b";` + full}); !slices.Equal(got, []string{"PATH=" + full}) {
			t.Errorf("%q", got)
		}
	}
}

// Репозиторий без папки .git: сам коммит безопасен, но человек зашёл бы в него на ветке.
func TestBareRepositoryIsNotCommitted(t *testing.T) {
	b := newBench(t)
	b.settings(func(s *Settings) {
		for _, r := range []string{"objects", "commondir"} {
			s.Roles[r] = fake("bare", r)
		}
	})
	b.start()
	for i, r := range []string{"objects", "commondir"} {
		v := b.s.waitState(b.s.add(int64(i+1), fmt.Sprintf("TSK-%d", i+1), r, "a"), outDone)
		if !strings.HasPrefix(v.Reason, "no commits"+kept) || !strings.Contains(v.Reason, "do not run git in it") {
			t.Errorf("%s: %q", r, v.Reason)
		}
	}
	// Такая папка уже была в проекте: работе рядом с ней она не мешает.
	os.MkdirAll(filepath.Join(b.repo, "fixture", "objects"), 0o700)
	os.WriteFile(filepath.Join(b.repo, "fixture", "objects", "keep"), nil, 0o600)
	os.WriteFile(filepath.Join(b.repo, "fixture", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600)
	testGit(t, b.repo, "add", ".")
	testGit(t, b.repo, "commit", "-q", "-m", "fixture")
	if v := b.s.waitState(b.s.add(3, "TSK-3", "commit", "a"), outDone); v.Reason != "branch agent/TSK-3-3, commits: 1" {
		t.Errorf("%q", v.Reason)
	}
	b.s.waitState(b.s.add(4, "TSK-4", "dirty", "a"), outFailed)
	if out := testGit(t, b.repo, "rev-list", "--count", "main..agent/TSK-4-4"); out != "1" {
		t.Errorf("коммитов: %s", out)
	}
}

func TestCommitHasALimit(t *testing.T) {
	wasFiles, wasBytes := mostFiles, mostBytes
	t.Cleanup(func() { mostFiles, mostBytes = wasFiles, wasBytes })
	for i, set := range []func(){func() { mostFiles = 0 }, func() { mostFiles, mostBytes = wasFiles, 4 }} {
		b := newBench(t)
		set()
		b.start()
		if v := b.s.waitState(b.s.add(1, "TSK-1", "dirty", "a"), outFailed); v.Reason != "exit code 3; no commits"+kept+": too much for a commit: 1 files, 0 MB" {
			t.Errorf("%d: %q", i, v.Reason)
		}
		b.stop()
		if raw, _ := os.ReadFile(filepath.Join(b.h.Dir, "worktrees", "demo", "TSK-1-1", "draft.txt")); string(raw) != "draft" {
			t.Error("работа не осталась в папке")
		}
	}
}

// Команда проекта важнее общей и в другом проекте не действует.
func TestRolesOfTheProject(t *testing.T) {
	b := newBench(t)
	b.settings(func(s *Settings) {
		s.Projects["demo"] = Project{Repo: b.repo, Roles: map[string]Role{anyRole: fake("report", "project")}}
	})
	b.start()
	b.s.waitState(b.s.add(1, "TSK-1", "dev", "a"), outDone)
	if got := b.report("TSK-1").Args; !slices.Equal(got, []string{"report", "project"}) {
		t.Errorf("%q", got)
	}
	s, err := b.h.loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := s.role(Project{}, "dev"); !ok || !slices.Contains(r.Command, "{issue}") {
		t.Errorf("команда проекта действует в чужом: %+v", r)
	}
	if _, ok := s.role(Project{}, "nobody"); ok {
		t.Error("нашлась команда для роли, которой нет")
	}
}

func TestCommitsAsideKeepTheFolder(t *testing.T) {
	b := newBench(t)
	b.start()
	if v := b.s.waitState(b.s.add(1, "TSK-1", "detach", "a"), outDone); !strings.Contains(v.Reason, "left its branch") {
		t.Errorf("%q", v.Reason)
	}
	b.noRecords()
	dir := filepath.Join(b.h.Dir, "worktrees", "demo", "TSK-1-1")
	if out := testGit(t, dir, "log", "--format=%s", "-1"); out != "aside" {
		t.Errorf("%q", out)
	}
}

// Выкладку рабочей копии прервали: ни папки, ни ветки, ни записи в git не остаётся.
func TestHalfMadeWorktreeIsDropped(t *testing.T) {
	b := newBench(t)
	for i := range 3000 {
		os.WriteFile(filepath.Join(b.repo, fmt.Sprintf("f%04d", i)), bytes.Repeat([]byte{'x'}, 2000), 0o600)
	}
	testGit(t, b.repo, "add", ".")
	testGit(t, b.repo, "commit", "-q", "-m", "many")
	cut := false
	for _, d := range []time.Duration{50, 100, 200, 400} {
		w, err := planWorktree(context.Background(), Project{Repo: b.repo}, b.h.path("worktrees"), "demo", "TSK-1", 1)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), d*time.Millisecond)
		_, err = addWorktree(ctx, w)
		cancel()
		cut = cut || err != nil
		if err := dropWorktree(context.Background(), w); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(w.Dir); err == nil {
			t.Error("папка осталась")
		}
		if out := testGit(t, b.repo, "worktree", "list") + testGit(t, b.repo, "branch", "--list", "agent/*"); strings.Contains(out, "TSK-1") {
			t.Error(out)
		}
	}
	if !cut {
		t.Skip("компьютер слишком быстрый: выкладку прервать не успели")
	}
}

// Программу убили посреди выкладки: следующая убирает недоделанное.
func TestHalfMadeWorktreeAfterRestart(t *testing.T) {
	b := newBench(t)
	r := b.s.add(1, "TSK-1", "dev", "a")
	w, err := planWorktree(context.Background(), Project{Repo: b.repo}, b.h.path("worktrees"), "demo", "TSK-1", 1)
	if err == nil {
		_, err = addWorktree(context.Background(), w)
	}
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(w.Dir, "half"), nil, 0o600)
	rec := &record{ID: 1, Owner: fingerprint(testToken), Issue: "TSK-1", Project: "demo", Role: "dev", Claim: randomKey(), Mark: randomKey(), Phase: phaseHeld, Worktree: w}
	b.s.set(func() { r.State, r.Claim = "claimed", rec.Claim })
	b.h.save(rec)
	b.start()
	b.s.waitState(r, outFailed)
	b.noRecords()
	if _, err := os.Stat(w.Dir); err == nil {
		t.Error("недоделанная копия осталась")
	}
}

func TestAgentLogIsLimited(t *testing.T) {
	name := filepath.Join(t.TempDir(), "TSK-1-1.log")
	f, err := os.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.Write(make([]byte, 5000))
	shorten(name, 5000)
	if fi, _ := os.Stat(name); fi.Size() != 5000 {
		t.Fatal(fi.Size())
	}
	f.Write([]byte("x"))
	shorten(name, 5000)
	fmt.Fprintln(f, "next")
	if b, _ := os.ReadFile(name); !strings.HasPrefix(string(b), "[doska-runner") || !strings.HasSuffix(string(b), "\nnext\n") {
		t.Errorf("%q", b)
	}
}

func TestHeartbeatHasBounds(t *testing.T) {
	for sec, want := range map[int]time.Duration{-1: time.Second, 1: time.Second, 30: 30 * time.Second, 1 << 60: 5 * time.Minute} {
		if got := beatOf(sec); got != want {
			t.Errorf("%d: %s", sec, got)
		}
	}
}

func TestWordsOfTheBoardAreClean(t *testing.T) {
	if got := oneLine("a\x1b[2Jb\nc"); got != "a [2Jb c" {
		t.Errorf("%q", got)
	}
	if got := oneLine("a\u202eb\u200bc\ufeff\u2066d\u2028e"); got != "abcd e" {
		t.Errorf("%q", got)
	}
	if got := []rune(oneLine(strings.Repeat("я", 1000))); len(got) != 301 {
		t.Error(len(got))
	}
	if plain("dev\x00") != "" || plain("dev") != "dev" {
		t.Error("роль с управляющим знаком пропущена")
	}
}

func TestStopEndsTheTree(t *testing.T) {
	b := newBench(t)
	b.start()
	r := b.s.add(1, "TSK-1", "hang", "a")
	b.s.waitState(r, "running")
	tick := b.ticks("TSK-1")
	b.s.stop(r)
	b.s.waitState(r, outStopped)
	b.silent(tick)
	b.noRecords()
}

// Агент закончил, а его фоновый процесс — нет.
func TestLeftoversEndWithTheAgent(t *testing.T) {
	b := newBench(t)
	b.start()
	r := b.s.add(1, "TSK-1", "leave", "a")
	b.s.waitState(r, outDone)
	b.silent(filepath.Join(b.out, "tick-TSK-1"))
}

func TestFailureAndItsLog(t *testing.T) {
	b := newBench(t)
	b.start()
	r := b.s.add(1, "TSK-1", "fail", "a")
	if v := b.s.waitState(r, outFailed); !strings.HasPrefix(v.Reason, "exit code 3") {
		t.Errorf("%q", v.Reason)
	}
	raw, err := os.ReadFile(filepath.Join(b.h.logs(), "TSK-1-1.log"))
	if err != nil || !strings.Contains(string(raw), "boom") {
		t.Errorf("вывод агента: %q %v", raw, err)
	}
}

func TestTimeIsUp(t *testing.T) {
	b := newBench(t)
	b.minute = 500 * time.Millisecond
	b.settings(func(s *Settings) { s.Timeout = 2 })
	b.start()
	r := b.s.add(1, "TSK-1", "hang", "a")
	tick := b.ticks("TSK-1")
	if v := b.s.waitState(r, outFailed); !strings.HasPrefix(v.Reason, "time is up: 2 min") {
		t.Errorf("%q", v.Reason)
	}
	b.silent(tick)
}

func TestLimitAndCheckPostpone(t *testing.T) {
	b := newBench(t)
	no := filepath.Join(t.TempDir(), "no")
	os.WriteFile(no, []byte("quota is over"), 0o600)
	b.settings(func(s *Settings) { s.MaxAgents = 1; s.Check = fake("deny", no).Command })
	b.start()
	one := b.s.add(1, "TSK-1", "hang", "a")
	b.s.wait(one, "причина проверки", func(v stubRun) bool { return v.Note == "quota is over" })
	time.Sleep(time.Second)
	b.s.set(func() {
		if len(b.s.defers) != 1 {
			t.Errorf("причина отправлена не один раз: %q", b.s.defers)
		}
	})
	os.Remove(no)
	b.settings(func(s *Settings) { s.MaxAgents = 1 })
	b.s.waitState(one, "running")
	two := b.s.add(2, "TSK-2", "dev", "b")
	b.s.wait(two, "предел", func(v stubRun) bool {
		return v.Note == "the computer is at its limit of agents: 1" && v.State == stateQueued
	})
	b.s.stop(one)
	b.s.waitState(two, outDone)
}

// Доска не может прислать ни проект, ни роль, ни карточку, которых файл или форма ключа не допускают.
func TestOnlyWhatTheFileAllows(t *testing.T) {
	b := newBench(t)
	b.start()
	role := b.s.add(1, "TSK-1", "root", "a")
	b.s.wait(role, "роль", func(v stubRun) bool { return v.Note == "there is no command for this role on this computer" })
	zero := b.s.add(0, "TSK-9", "dev", "a")
	b.s.wait(zero, "номер", func(v stubRun) bool { return v.Note == "unexpected launch number" })
	key := b.s.add(2, `TSK-1" & calc`, "dev", "a")
	b.s.wait(key, "ключ", func(v stubRun) bool { return v.Note == "unexpected issue key" })
	prj := &stubRun{run: run{ID: 3, Issue: "OTH-1", Project: "../other", Role: "dev", State: stateQueued}}
	b.s.set(func() { b.s.list = append(b.s.list, prj) })
	b.s.wait(prj, "проект", func(v stubRun) bool { return v.Note == "the project is not set up on this computer" })
	b.settings(func(s *Settings) { s.Roles["root"] = Role{Command: []string{"no-such-program-here"}} })
	b.s.wait(role, "программа", func(v stubRun) bool { return v.Note == "the agent program is not found on this computer" })
	os.WriteFile(b.h.settings(), []byte("{"), 0o600)
	b.s.wait(role, "файл", func(v stubRun) bool { return v.Note == "the settings on the computer have an error" })
	for _, r := range []*stubRun{role, key, prj} {
		if v := b.s.get(r); v.Claims != 0 {
			t.Errorf("взят: %+v", v)
		}
	}
}

// Потерянный ответ на взятие, отметку и итог не даёт ни второго запуска, ни потерянного.
func TestLostAnswers(t *testing.T) {
	b := newBench(t)
	b.s.lose = map[string]int{"claim": 2, "heartbeat": 1, "finish": 2, "runs": 1}
	b.start()
	r := b.s.add(1, "TSK-1", "commit", "a")
	b.s.waitState(r, outDone)
	b.noRecords()
	v := b.s.get(r)
	if v.Claims != 3 || v.Finishes != 3 {
		t.Errorf("%+v", v)
	}
	if n := strings.Count(b.log.String(), "agent started"); n != 1 {
		t.Errorf("агентов поднято: %d", n)
	}
}

// Доска пропала посреди работы: агент живёт, после возврата запуск доводится до конца.
func TestBoardGoesAway(t *testing.T) {
	for name, set := range map[string]func(*stub, bool){
		"обрыв":              func(s *stub, on bool) { s.down = on },
		"прокси":             func(s *stub, on bool) { s.stray = map[bool]int{true: 404}[on] },
		"401 без кода доски": func(s *stub, on bool) { s.stray = map[bool]int{true: 401}[on] },
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.start()
			r := b.s.add(1, "TSK-1", "hang", "a")
			b.s.waitState(r, "running")
			tick := b.ticks("TSK-1")
			b.s.set(func() { set(b.s, true) })
			b.s.breakStreams("cut")
			time.Sleep(2500 * time.Millisecond)
			b.s.set(func() { set(b.s, false); r.State = "lost" })
			b.s.waitState(r, "running")
			b.s.reopened(2)
			b.s.stop(r)
			b.s.waitState(r, outStopped)
			b.silent(tick)
		})
	}
}

// Токен отозван или запуск отдан другому: агент заканчивается, доске ничего не шлём.
func TestNoLongerOurs(t *testing.T) {
	for name, set := range map[string]func(*stub, *stubRun){
		"отзыв":  func(s *stub, _ *stubRun) { s.revoked = true },
		"повтор": func(_ *stub, r *stubRun) { r.Claim = "someone else has it now" },
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.start()
			r := b.s.add(1, "TSK-1", "hang", "a")
			b.s.waitState(r, "running")
			tick := b.ticks("TSK-1")
			b.s.set(func() { set(b.s, r) })
			b.noRecords()
			b.silent(tick)
			if v := b.s.get(r); v.Finishes != 0 {
				t.Errorf("%+v", v)
			}
		})
	}
}

func TestClosingTheProgram(t *testing.T) {
	b := newBench(t)
	stop := b.start()
	r := b.s.add(1, "TSK-1", "hang", "a")
	b.s.waitState(r, "running")
	tick := b.ticks("TSK-1")
	stop()
	if v := b.s.get(r); v.State != outFailed || !strings.HasPrefix(v.Reason, "the launch program on the computer was closed") {
		t.Fatalf("%+v", v)
	}
	b.silent(tick)
}

// Программа закрыта без связи: итог дошлёт следующая.
func TestOutcomeSurvivesRestart(t *testing.T) {
	b := newBench(t)
	stop := b.start()
	r := b.s.add(1, "TSK-1", "hang", "a")
	b.s.waitState(r, "running")
	b.s.set(func() { b.s.down = true })
	stop()
	b.s.set(func() { b.s.down = false })
	b.start()
	b.s.waitState(r, outFailed)
	b.noRecords()
}

// Программа убита посреди взятия: ключ на диске, следующая берёт тот же запуск.
func TestClaimSurvivesRestart(t *testing.T) {
	b := newBench(t)
	r := b.s.add(1, "TSK-1", "commit", "a")
	rec := &record{ID: 1, Owner: fingerprint(testToken), Issue: "TSK-1", Project: "demo", Role: "commit", Claim: randomKey(), Mark: randomKey(), Phase: phaseClaiming}
	b.s.set(func() { r.State, r.Claim = "claimed", rec.Claim })
	if err := b.h.save(rec); err != nil {
		t.Fatal(err)
	}
	b.start()
	b.s.waitState(r, outDone)
}

// Программа убита, агент остался: следующая его находит, заканчивает и сообщает.
func TestKilledProgramLeavesAnAgent(t *testing.T) {
	b := newBench(t)
	r := b.s.add(1, "TSK-1", "hang", "a")
	mark := randomKey()
	c := exec.Command(os.Args[0], "fake", "hang")
	c.Env = append(os.Environ(), "DOSKA_ISSUE=TSK-1")
	tree, err := sys.StartTree(c, mark, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Stop(0)
	tick := b.ticks("TSK-1")
	rec := &record{ID: 1, Owner: fingerprint(testToken), Issue: "TSK-1", Project: "demo", Role: "hang", Claim: randomKey(), Mark: mark, Phase: phaseHeld, Proc: tree.Proc}
	b.s.set(func() { r.State, r.Claim = "running", rec.Claim })
	b.h.save(rec)
	b.start()
	v := b.s.waitState(r, outFailed)
	if !strings.HasPrefix(v.Reason, "the launch program on the computer was restarted") {
		t.Errorf("%q", v.Reason)
	}
	if rec.Proc.Start != "" { // в Windows дерево кончается вместе с программой: см. sys.TestTreeAfterTheProgramIsKilled
		b.silent(tick)
	}
}

// Доска сломана (503, 429) или запрос ей не нравится (400, 403): о запуске это ничего не говорит, агент работает.
func TestErrorsThatDecideNothing(t *testing.T) {
	for _, status := range []int{400, 403, 415, 429, 503} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			b := newBench(t)
			b.start()
			r := b.s.add(1, "TSK-1", "hang", "a")
			b.s.waitState(r, "running")
			tick := b.ticks("TSK-1")
			b.s.set(func() { b.s.odd = status })
			time.Sleep(1500 * time.Millisecond)
			if !ticking(tick) {
				t.Fatal("агент закончен")
			}
			b.s.set(func() { b.s.odd = 0 })
			b.s.stop(r)
			b.s.waitState(r, outStopped)
		})
	}
}

func TestNewerBoard(t *testing.T) {
	b := newBench(t)
	b.s.protocol = protocol + 1
	b.start()
	r := b.s.add(1, "TSK-1", "dev", "a")
	b.s.wait(r, "просьбу обновиться", func(v stubRun) bool { return v.Note == "doska-runner on the computer has to be updated" })
	if v := b.s.get(r); v.Claims != 0 {
		t.Errorf("%+v", v)
	}
}

// Имя агента — произвольный текст: в окружение попадает как есть, в команду — никогда.
func TestAgentNameIsData(t *testing.T) {
	b := newBench(t)
	b.start()
	name := `бот "1" $(calc) %PATH% & --flag`
	b.s.waitState(b.s.add(1, "TSK-1", "dev", name), outDone)
	got := b.report("TSK-1")
	if !slices.Contains(got.Env, "DOSKA_AGENT="+name) || !slices.Equal(got.Args, []string{"report", "TSK-1"}) {
		t.Errorf("%q", got.Args)
	}
	b.s.waitState(b.s.add(2, "TSK-2", "dev", "a\nPATH=x"), outDone)
	if got = b.report("TSK-2"); !slices.Contains(got.Env, "DOSKA_AGENT=") {
		t.Error("имя с управляющим знаком в окружении")
	}
}

func TestTwoAgentsAtOnce(t *testing.T) {
	b := newBench(t)
	b.start()
	one, two := b.s.add(1, "TSK-1", "hang", "a"), b.s.add(2, "TSK-2", "hang", "b")
	b.s.waitState(one, "running")
	b.s.waitState(two, "running")
	t2 := b.ticks("TSK-2")
	b.s.stop(one)
	b.s.waitState(one, outStopped)
	was, _ := os.ReadFile(t2)
	time.Sleep(200 * time.Millisecond)
	if now, _ := os.ReadFile(t2); bytes.Equal(was, now) || b.s.get(two).State != "running" {
		t.Error("остановка задела соседа")
	}
	b.s.stop(two)
	b.s.waitState(two, outStopped)
}

// Токена нет ни в журнале, ни в файлах состояния, ни в окружении и аргументах агента.
func TestTokenStaysInside(t *testing.T) {
	b := newBench(t)
	t.Setenv("LEAKED_BY_THE_SHELL", testToken)
	b.s.lose = map[string]int{"claim": 1}
	stop := b.start()
	b.s.waitState(b.s.add(1, "TSK-1", "dev", "a"), outDone)
	b.s.set(func() { b.s.revoked = true })
	b.s.breakStreams("cut")
	time.Sleep(700 * time.Millisecond)
	stop()
	secret := testToken[len("dsr_abc123_"):]
	if strings.Contains(b.log.String(), secret) {
		t.Error("токен в журнале")
	}
	filepath.WalkDir(filepath.Dir(b.h.Dir), func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if raw, _ := os.ReadFile(p); bytes.Contains(raw, []byte(secret)) {
				t.Errorf("токен в %s", p)
			}
		}
		return nil
	})
	if raw, _ := os.ReadFile(filepath.Join(b.out, "TSK-1.json")); bytes.Contains(raw, []byte(secret)) || len(raw) == 0 {
		t.Error("токен у агента")
	}
}

func TestStreamSilenceIsABreak(t *testing.T) {
	s := newStub(t)
	c := newBoard(Credential{Board: s.srv.URL, Token: testToken})
	c.silence = 200 * time.Millisecond
	began, events := time.Now(), []string{}
	err := c.stream(context.Background(), func(e, _ string) { events = append(events, e) })
	if err == nil || !strings.Contains(err.Error(), "silent") || time.Since(began) > 5*time.Second {
		t.Fatalf("%v за %s", err, time.Since(began))
	}
	if !slices.Equal(events, []string{"hello", "wake"}) {
		t.Errorf("%q", events)
	}
}

func TestReconnectAfterSleep(t *testing.T) {
	b := newBench(t)
	ctx, cancel := context.WithCancel(context.Background())
	e := newEngine(b.h, Credential{Board: b.s.srv.URL, Token: testToken}, log.New(io.Discard, "", 0))
	done := make(chan struct{})
	go func() { e.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	b.s.reopened(1)
	e.reconnect()
	b.s.reopened(2)
}
