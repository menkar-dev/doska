package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/menkar-dev/doska/internal/runner/sys"
)

const usage = `doska-runner starts agents on this computer when a person launches them on a Doska board.

  doska-runner login               save the board address, the runner token and the token of the agents
  doska-runner init                create settings.json with a sample command
  doska-runner add KEY FOLDER      add a project: its key on the board and its git repository
      -test COMMAND                let agents run this test command there; can be repeated
  doska-runner run                 work in this window (Ctrl+C ends it and its agents)
  doska-runner connect             how to point your own Claude Code at the board through the program
  doska-runner status              connection, settings and agents
  doska-runner logs [ISSUE]        the end of the program's log or of the last agent on the issue
  doska-runner install | remove    run in the background after sign-in, or stop doing so
  doska-runner stop                end the running program and its agents
  doska-runner logout              delete the saved token
  doska-runner version
`

const (
	exitOK = iota
	exitError
	exitUsage
	exitLocked
)

func Main(args []string) int {
	c := &cli{in: bufio.NewReader(os.Stdin), out: os.Stdout, err: os.Stderr}
	c.secret = func() (string, error) {
		if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
			b, err := term.ReadPassword(fd)
			fmt.Fprintln(c.out)
			return string(b), err
		}
		return c.line()
	}
	return c.main(args)
}

type cli struct {
	in       *bufio.Reader
	out, err io.Writer
	secret   func() (string, error)
	home     Home
}

func (c *cli) line() (string, error) {
	s, err := c.in.ReadString('\n')
	if err != nil && s == "" {
		return "", errors.New("the input has ended")
	}
	return strings.TrimSpace(s), nil
}

func (c *cli) main(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(c.err, usage)
		return exitUsage
	}
	cmds := map[string]func([]string) error{"login": c.login, "logout": c.logout, "init": c.init, "add": c.add, "run": c.run,
		"status": c.status, "connect": c.connect, "logs": c.logs, "install": c.install, "remove": c.remove, "stop": c.stop, "start": c.start, "keep": c.keep}
	name := args[0]
	switch name {
	case sys.GuardCommand:
		return sys.Guard(args[1:])
	case "help", "-h", "--help":
		fmt.Fprint(c.out, usage)
		return exitOK
	case "version", "--version":
		fmt.Fprintln(c.out, "doska-runner", version(), runtime.Version(), runtime.GOOS+"/"+runtime.GOARCH)
		return exitOK
	}
	cmd, ok := cmds[name]
	if !ok {
		fmt.Fprintf(c.err, "unknown command %q\n\n%s", name, usage)
		return exitUsage
	}
	var err error
	if c.home, err = OpenHome(); err == nil {
		if name != "run" {
			c.home.wait = 2 * time.Minute
		}
		err = cmd(args[1:])
	}
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return exitOK
	case errors.Is(err, sys.ErrLocked):
		fmt.Fprintln(c.err, err)
		return exitLocked
	}
	fmt.Fprintln(c.err, "doska-runner:", err)
	return exitError
}

func version() string {
	i, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	for _, s := range i.Settings {
		if s.Key == "vcs.revision" {
			return s.Value[:min(len(s.Value), 7)]
		}
	}
	return i.Main.Version
}

func (c *cli) flags(name string) *flag.FlagSet {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(c.err)
	return f
}

func (c *cli) login(args []string) error {
	f := c.flags("login")
	file := f.Bool("file", false, "keep the token in a file only you can read instead of the system credential store")
	force := f.Bool("no-check", false, "save without asking the board")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() > 0 {
		return errors.New("login takes no arguments: it asks for the address and the token, so that the token stays out of the command history")
	}
	old, _, _ := c.home.credential()
	hint := "https://board.example.com"
	if old.Board != "" {
		hint = "Enter keeps " + old.Board
	}
	fmt.Fprintf(c.out, "Board address (%s): ", hint)
	addr, err := c.line()
	if err != nil {
		return err
	}
	if addr == "" {
		addr = old.Board
	}
	cred := Credential{}
	if cred.Board, err = BoardURL(addr); err != nil {
		return err
	}
	keep := ""
	if old.Token != "" {
		keep = ", Enter keeps the saved one"
	}
	fmt.Fprintf(c.out, "Runner token (not shown%s): ", keep)
	if cred.Token, err = c.secret(); err != nil {
		return err
	}
	if cred.Token = strings.TrimSpace(cred.Token); cred.Token == "" {
		cred.Token = old.Token
	}
	if !strings.HasPrefix(cred.Token, "dsr_") || strings.ContainsAny(cred.Token, " \t\"") {
		return errors.New("this is not a runner token: it starts with dsr_ and is created in the project settings, Agent launch")
	}
	if !*force {
		if _, err := newBoard(cred).runs(context.Background()); err != nil {
			return fmt.Errorf("%w; nothing is saved", err)
		}
		fmt.Fprintln(c.out, "The board accepted the token.")
	}
	cred.Agent = old.Agent
	if cred.Agent == "" {
		if token, _, err := c.home.legacyAgentToken(); err == nil {
			cred.Agent = token
		}
	}
	kind, err := c.home.saveCredential(cred, *file)
	if err != nil {
		return err
	}
	if err := os.Remove(c.home.mcp()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	where := "the credential store of the system"
	if kind == sys.StoreFile {
		where = "a file only you can read: " + c.home.path("credential")
	}
	fmt.Fprintf(c.out, "Saved in %s.\n", where)
	return c.agentLogin(cred, *file)
}

// The token of the ordinary sessions behind the bridge; launched agents get their own from the board.
func (c *cli) agentLogin(cred Credential, file bool) error {
	hint := "Enter skips: your own Claude Code sessions then cannot use the bridge"
	if cred.Agent != "" {
		hint = "Enter keeps the saved one"
	}
	fmt.Fprintf(c.out, "Token of an agent account for your own sessions (not shown, %s): ", hint)
	token, err := c.secret()
	if token = strings.TrimSpace(token); err != nil || token == "" {
		token = cred.Agent
	}
	if token == "" {
		fmt.Fprintln(c.out, "Skipped.")
		return nil
	}
	if strings.HasPrefix(token, "dsr_") {
		return errors.New("this is a runner token; a token of an agent account (dsk_…) is needed")
	}
	if strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return errors.New("this is not a token")
	}
	if err := newBoard(Credential{Board: cred.Board, Token: token}).accepts(context.Background()); err != nil {
		return fmt.Errorf("the token of the agents: %w; it is not saved", err)
	}
	cred.Agent = token
	if _, err := c.home.saveCredential(cred, file); err != nil {
		return err
	}
	fmt.Fprintln(c.out, "Saved. To point your own sessions at the board: doska-runner connect")
	if !strings.HasPrefix(token, "dsk_") {
		fmt.Fprintln(c.out, "This is not a token of an agent account: the board tells agents apart by it.")
	}
	return nil
}

func (c *cli) connect([]string) error {
	key, err := c.home.bridgeKey()
	if err != nil {
		return err
	}
	port := defaultBridgePort
	if set, err := c.home.loadSettings(); err == nil && set.BridgePort != 0 {
		port = set.BridgePort
	}
	if cred, _, err := c.home.credential(); err != nil {
		return err
	} else if old, _, _ := c.home.legacyAgentToken(); cred.Agent == "" && old == "" {
		fmt.Fprintln(c.out, "No token of an agent account is saved yet: run doska-runner login first.")
	}
	fmt.Fprintf(c.out, `Run these once. The secret lets programs of this computer act on the board as your agent account: keep it to yourself.

claude mcp remove --scope user doska
claude mcp add --scope user --transport http doska http://127.0.0.1:%d/mcp --header "Authorization: Bearer %s"

The bridge works while doska-runner runs (doska-runner install starts it after sign-in).
`, port, key)
	return nil
}

func (c *cli) logout([]string) error {
	if err := c.home.forget(); err != nil {
		return err
	}
	fmt.Fprintln(c.out, "The saved token is deleted. Revoke it on the board if the computer is no longer used.")
	return nil
}

func (c *cli) init([]string) error {
	_, err := os.Stat(c.home.settings())
	if err == nil {
		fmt.Fprintf(c.out, "%s is already here.\n", c.home.settings())
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := saveSettings(c.home.settings(), defaultSettings(c.home)); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "Created %s\nRead the command and the permissions in it, then add a project: doska-runner add KEY FOLDER\n", c.home.settings())
	return nil
}

func saveSettings(name string, s *Settings) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(s); err != nil {
		return err
	}
	return sys.WritePrivate(name, b.Bytes())
}

func (c *cli) add(args []string) error {
	f := c.flags("add")
	base := f.String("base", "", "branch or commit new work starts from (default: what is checked out in the folder)")
	noTest := f.Bool("no-test", false, "take the shell and the test commands away from agents in this project")
	var tests []string
	f.Func("test", "a test command agents may run in this project, exactly as written; can be repeated. Tests run code the agent has written", func(s string) error {
		if !testCommand.MatchString(s) {
			return errors.New("one plain command is expected, without *, quotes and shell characters")
		}
		tests = append(tests, s)
		return nil
	})
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 2 || *noTest && len(tests) > 0 {
		return errors.New("usage: doska-runner add [-base BRANCH] [-test COMMAND | -no-test] KEY FOLDER")
	}
	key := f.Arg(0)
	dir, err := filepath.Abs(f.Arg(1))
	if err != nil {
		return err
	}
	if err := c.init(nil); err != nil {
		return err
	}
	s, err := c.home.loadSettings()
	if err != nil {
		return err
	}
	p := s.Projects[key]
	p.Repo = filepath.ToSlash(dir)
	if *base != "" {
		p.Base = *base
	}
	if err := checkProject(p); err != nil {
		return err
	}
	if *noTest {
		p.AgentGit = false
		p.Roles = maps.Clone(p.Roles)
		delete(p.Roles, anyRole)
	}
	if len(tests) > 0 {
		p.AgentGit = true
		p.Roles = maps.Clone(p.Roles)
		if p.Roles == nil {
			p.Roles = map[string]Role{}
		}
		p.Roles[anyRole] = sampleRole(c.home, tests)
	}
	if s.Projects == nil {
		s.Projects = map[string]Project{}
	}
	s.Projects[key] = p
	if err := s.valid(); err != nil {
		return err
	}
	if err := saveSettings(c.home.settings(), s); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "Project %s: %s\n", key, p.Repo)
	if kept := p.shell(); len(kept) > 0 {
		fmt.Fprintf(c.out, "Agents in this project run: %s\nThe agent writes the code these tests run, so an issue of this project can run anything on this computer as you.\nTo take this away: doska-runner add -no-test %s FOLDER\n", strings.Join(kept, ", "), key)
	}
	return nil
}

func checkProject(p Project) error {
	base := p.Base
	if base == "" {
		base = "HEAD"
	}
	if _, err := git(context.Background(), p.Repo, "rev-parse", "--verify", "--end-of-options", base+"^{commit}"); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return errors.New("git is not found")
		}
		return fmt.Errorf("%s is not a git repository with the commit %s", p.Repo, base)
	}
	if _, err := git(context.Background(), p.Repo, "var", "GIT_COMMITTER_IDENT"); err != nil {
		return errors.New("git does not know who commits: set user.name and user.email with git config")
	}
	return nil
}

func (c *cli) run(args []string) error {
	f := c.flags("run")
	quiet := f.Bool("background", false, "write only to the log file")
	if err := f.Parse(args); err != nil {
		return err
	}
	if !*quiet {
		c.home.wait = 2 * time.Minute
	}
	lock, err := sys.Lock(c.home.path("lock"))
	for i := 0; i < 10 && errors.Is(err, sys.ErrLocked); i++ {
		time.Sleep(200 * time.Millisecond)
		lock, err = sys.Lock(c.home.path("lock"))
	}
	if err != nil {
		if *quiet && errors.Is(err, sys.ErrLocked) {
			return nil
		}
		return err
	}
	defer lock.Close()
	file, err := openLog(filepath.Join(c.home.logs(), "runner.log"))
	if err != nil {
		return err
	}
	defer file.Close()
	var e *engine
	var w io.Writer = file
	if !*quiet {
		w = io.MultiWriter(file, c.err)
	}
	l := log.New(hiding{w, func() []string {
		if e == nil {
			return nil
		}
		b := e.board.Load()
		return []string{b.token, b.agent}
	}}, "", log.LstdFlags)
	if err := c.home.adoptAgentToken(l); err != nil {
		l.Print(err)
	}
	cred, _, err := c.home.credential()
	if err != nil {
		l.Print(err)
		return err
	}
	if _, err := c.home.loadSettings(); err != nil {
		l.Print(err)
		return err
	}
	c.home.pruneLogs(time.Now())
	e = newEngine(c.home, cred, l)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	l.Printf("doska-runner %s, board %s", version(), cred.Board)
	err = e.Run(ctx)
	l.Print("ended")
	return err
}

func (c *cli) running() (bool, error) {
	l, err := sys.Lock(c.home.path("lock"))
	if errors.Is(err, sys.ErrLocked) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, l.Close()
}

func (c *cli) status([]string) error {
	on, err := c.running()
	if err != nil {
		return err
	}
	fmt.Fprintln(c.out, "Folder:  ", c.home.Dir)
	bridged := true
	if s, err := c.home.readStatus(); on && err == nil {
		state := "no connection"
		if s.Connected {
			state = "connected"
		}
		if !s.Since.IsZero() {
			state += " since " + s.Since.Local().Format("2006-01-02 15:04:05")
		}
		fmt.Fprintf(c.out, "Program:  running, process %d, %s\n", s.PID, state)
		if s.Error != "" {
			fmt.Fprintln(c.out, "Error:   ", s.Error)
		}
		if s.Bridge != "" {
			fmt.Fprintln(c.out, "Bridge:  ", s.Bridge)
		} else {
			bridged = false
		}
		for _, a := range s.Agents {
			fmt.Fprintf(c.out, "Agent:    %s, %s\n", a.Issue, a.Phase)
		}
	} else {
		fmt.Fprintln(c.out, "Program:  not running")
	}
	bad := !bridged
	if bad {
		fmt.Fprintln(c.out, "Bridge:   not listening: see doska-runner logs")
	}
	cred, kind, err := c.home.credential()
	if err == nil {
		fmt.Fprintf(c.out, "Board:    %s (token in the %s store)\n", cred.Board, kind)
		if _, err = newBoard(cred).runs(context.Background()); err == nil {
			fmt.Fprintln(c.out, "Access:   the board accepts the token")
		}
	}
	if err != nil {
		bad = true
		fmt.Fprintln(c.out, "Access:  ", err)
	}
	set, err := c.home.loadSettings()
	if err != nil {
		fmt.Fprintln(c.out, "Settings:", err)
		return errors.New("not ready")
	}
	fmt.Fprintf(c.out, "Settings: up to %d agents, %d min each\n", set.MaxAgents, set.Timeout)
	mark := func(err error) string {
		if err != nil {
			bad = true
			return err.Error()
		}
		return "ok"
	}
	if len(set.Projects) == 0 {
		fmt.Fprintln(c.out, "Project:  none: doska-runner add KEY FOLDER")
	}
	for _, k := range slices.Sorted(maps.Keys(set.Projects)) {
		fmt.Fprintf(c.out, "Project:  %s, %s: %s\n", k, set.Projects[k].Repo, mark(checkProject(set.Projects[k])))
		if kept := set.Projects[k].shell(); len(kept) > 0 {
			fmt.Fprintf(c.out, "          agents run: %s\n", strings.Join(kept, ", "))
		}
	}
	roles := maps.Clone(set.Roles)
	if roles == nil {
		roles = map[string]Role{}
	}
	for k, p := range set.Projects {
		for n, r := range p.Roles {
			roles[k+" "+n] = r
		}
	}
	for _, k := range slices.Sorted(maps.Keys(roles)) {
		p, err := program(roles[k].Command[0])
		if err == nil {
			err = claudeIsNew(p)
		}
		fmt.Fprintf(c.out, "Role:     %s, %s: %s\n", k, roles[k].Command[0], mark(err))
	}
	old, _, _ := c.home.legacyAgentToken()
	if cred.Agent == "" && old == "" {
		fmt.Fprintln(c.out, "Sessions: no token of the agents: your own Claude Code sessions cannot use the bridge (doska-runner login)")
	}
	root := set.Worktrees
	if root == "" {
		root = c.home.path("worktrees")
	}
	if kept, _ := filepath.Glob(filepath.Join(root, "*", "*")); len(kept) > 0 {
		fmt.Fprintf(c.out, "Folders:  %d in %s, at work or kept with unsaved changes\n", len(kept), root)
	}
	if bad {
		return errors.New("not ready")
	}
	return nil
}

var claudeMin = []int{2, 1, 325}

var versionText = regexp.MustCompile(`\d+\.\d+\.\d+`)

func claudeIsNew(name string) error {
	if base := strings.ToLower(filepath.Base(name)); base != "claude" && base != "claude.exe" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, "--version")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("%s --version: %w", filepath.Base(name), err)
	}
	return claudeVersion(string(out))
}

func claudeVersion(out string) error {
	v := versionText.FindString(out)
	var have []int
	for _, x := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(x)
		have = append(have, n)
	}
	if slices.Compare(have, claudeMin) < 0 {
		return fmt.Errorf("Claude Code %s is too old, %d.%d.%d or newer is needed", v, claudeMin[0], claudeMin[1], claudeMin[2])
	}
	return nil
}

func (c *cli) logs(args []string) error {
	f := c.flags("logs")
	n := f.Int("n", 50, "how many lines")
	if err := f.Parse(args); err != nil {
		return err
	}
	name := filepath.Join(c.home.logs(), "runner.log")
	if key := f.Arg(0); key != "" {
		if !issueKey.MatchString(key) {
			return errors.New("expected an issue key like TSK-12")
		}
		names, _ := filepath.Glob(filepath.Join(c.home.logs(), key+"-*.log"))
		name = ""
		var last time.Time
		for _, x := range names {
			if fi, err := os.Stat(x); err == nil && fi.ModTime().After(last) {
				name, last = x, fi.ModTime()
			}
		}
		if name == "" {
			return fmt.Errorf("no agent has worked on %s here", key)
		}
	}
	lines, err := tail(name, *n)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.err, "%s\n", name)
	_, err = c.out.Write(lines)
	return err
}

func tail(name string, n int) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const most = 1 << 20
	if fi, err := f.Stat(); err == nil && fi.Size() > most {
		f.Seek(-most, io.SeekEnd)
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	lines := bytes.SplitAfter(b, []byte("\n"))
	if len(lines) > 0 && len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	return bytes.Join(lines[max(0, len(lines)-max(n, 0)):], nil), nil
}

func (c *cli) install([]string) error {
	if c.home.private {
		return fmt.Errorf("the background mode works only with the usual folder: unset %s", HomeEnv)
	}
	if _, _, err := c.home.credential(); err != nil {
		return err
	}
	if _, err := c.home.loadSettings(); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := sys.Install(exe); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "%s now works in the background and starts after sign-in. If you move the file, run install again.\n", exe)
	return nil
}

func (c *cli) remove(args []string) error {
	if c.home.private {
		return fmt.Errorf("the background mode works only with the usual folder: unset %s", HomeEnv)
	}
	if err := sys.Remove(); err != nil {
		return err
	}
	return c.stop(args)
}

func (c *cli) stop([]string) error {
	on, err := c.running()
	if err != nil {
		return err
	}
	if on {
		if err := os.WriteFile(c.home.stopFile(), nil, 0o600); err != nil {
			return err
		}
		for i := 0; i < 90 && on; i++ {
			time.Sleep(time.Second)
			if on, err = c.running(); err != nil {
				return err
			}
		}
		if on {
			return errors.New("the program is still working: see doska-runner logs")
		}
	}
	fmt.Fprintln(c.out, "The program is not running.")
	return nil
}

func (c *cli) start([]string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return sys.StartHidden(exe)
}

func (c *cli) keep([]string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	p := pause{min: 5 * time.Second, most: 5 * time.Minute}
	for {
		began := time.Now()
		r := exec.Command(exe, "run", "--background")
		sys.Hide(r)
		err := r.Run()
		var ee *exec.ExitError
		if err == nil || errors.As(err, &ee) && ee.ExitCode() == exitLocked {
			return nil
		}
		if time.Since(began) > 10*time.Minute {
			p.reset()
		}
		time.Sleep(p.next())
	}
}
