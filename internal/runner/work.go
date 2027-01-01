package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/runner/sys"
)

func plain(s string) string {
	if utf8.RuneCountInString(s) > 200 || strings.ContainsFunc(s, unicode.IsControl) {
		return ""
	}
	return s
}

type order int

const (
	orderStop order = iota + 1
	orderGone
)

func (e *engine) take(ctx context.Context, j *job) {
	rec := j.rec
	var p pause
	for {
		r, err := e.board.Load().claim(ctx, rec.ID, rec.Claim)
		if err == nil {
			rec.Role = plain(r.Role)
			rec.Agent = plain(r.Agent)
			break
		}
		if no, ok := refused(err); ok {
			e.log.Printf("%s: launch %d was not given: %s", rec.Issue, rec.ID, no.Text)
			e.release(rec.ID, refusedWait)
			return
		}
		if useless(err) {
			e.log.Printf("%s: %v", rec.Issue, err)
			e.release(rec.ID, mistakePause)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(p.after(err)):
		}
	}
	rec.Phase = phaseHeld
	outcome, reason := outFailed, "the computer cannot save its state"
	if err := e.home.save(rec); err != nil {
		e.log.Printf("%s: %v", rec.Issue, err)
	} else {
		e.log.Printf("%s: launch %d taken, agent %q, role %q", rec.Issue, rec.ID, rec.Agent, rec.Role)
		outcome, reason = e.work(ctx, j)
	}
	if outcome == "" {
		e.closeTree(rec, "")
		e.forget(rec.ID)
		return
	}
	e.end(j, outcome, reason)
	e.report(ctx, j)
}

func (e *engine) release(id int64, wait time.Duration) {
	if err := e.home.drop(id); err != nil {
		e.log.Print(err)
	}
	e.mu.Lock()
	delete(e.jobs, id)
	e.notBefore[id] = time.Now().Add(wait)
	e.mu.Unlock()
	e.showStatus(func(*Status) {})
}

func (e *engine) work(ctx context.Context, j *job) (outcome, reason string) {
	rec := j.rec
	set, err := e.home.loadSettings()
	if err != nil {
		e.log.Print(err)
		return outFailed, "the settings on the computer have an error"
	}
	orders := make(chan order, 1)
	bctx, stopBeat := context.WithCancel(ctx)
	defer stopBeat()
	e.wg.Go(func() { e.heartbeat(bctx, j, orders) })

	pctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ready := make(chan error, 1)
	var cmd *exec.Cmd
	// every path below receives from ready before it returns
	undo := func() {}
	defer func() { undo() }()
	go func() {
		var err error
		cmd, undo, err = e.prepare(pctx, set, rec)
		ready <- err
	}()
	select {
	case err = <-ready:
	case o := <-orders:
		cancel()
		if <-ready == nil {
			cmd.Stdout.(*os.File).Close()
		}
		return ordered(o)
	}
	if err != nil {
		if ctx.Err() != nil {
			return closed()
		}
		e.log.Printf("%s: %v", rec.Issue, err)
		var s *say
		if errors.As(err, &s) {
			return outFailed, s.public
		}
		return outFailed, "the launch failed: see the log on the computer"
	}
	t, err := sys.StartTree(cmd, rec.Mark, time.Duration(set.Timeout)*e.minute+guardSpare)
	cmd.Stdout.(*os.File).Close()
	if err != nil {
		e.log.Printf("%s: %v", rec.Issue, err)
		return outFailed, "the agent program did not start"
	}
	rec.Proc, rec.Started = t.Proc, time.Now()
	if err := e.home.save(rec); err != nil {
		e.log.Printf("%s: %v", rec.Issue, err)
		t.Stop(e.grace)
		return outFailed, "the computer cannot save its state"
	}
	e.log.Printf("%s: agent started, process %d", rec.Issue, rec.Proc.PID)
	j.running.Store(true)
	poke(j.beatNow)
	e.showStatus(func(*Status) {})

	limit := time.NewTimer(time.Duration(set.Timeout) * e.minute)
	defer limit.Stop()
	size := time.NewTicker(watchEvery)
	defer size.Stop()
	for {
		select {
		case <-t.Done():
			if t.ExitCode() == 0 {
				return outDone, ""
			}
			return outFailed, fmt.Sprintf("exit code %d", t.ExitCode())
		case o := <-orders:
			t.Stop(e.grace)
			return ordered(o)
		case <-limit.C:
			t.Stop(e.grace)
			return outFailed, fmt.Sprintf("time is up: %d min", set.Timeout)
		case <-ctx.Done():
			t.Stop(e.grace)
			return closed()
		case <-size.C:
			shorten(e.home.agentLog(rec), agentLogMax)
		}
	}
}

const guardSpare = time.Minute

const agentLogMax = 64 << 20

func shorten(name string, most int64) {
	if fi, err := os.Stat(name); err != nil || fi.Size() <= most {
		return
	}
	if f, err := os.OpenFile(name, os.O_WRONLY|os.O_TRUNC, 0); err == nil {
		fmt.Fprintln(f, "[doska-runner: the log was too long, its beginning is dropped]")
		f.Close()
	}
}

func ordered(o order) (string, string) {
	if o == orderStop {
		return outStopped, ""
	}
	return "", ""
}

func closed() (string, string) { return outFailed, "the launch program on the computer was closed" }

type say struct {
	public string
	err    error
}

func (s *say) Error() string { return s.err.Error() }
func (s *say) Unwrap() error { return s.err }

func (e *engine) prepare(ctx context.Context, set *Settings, rec *record) (cmd *exec.Cmd, undo func(), err error) {
	undo = func() {}
	p, ok := set.Projects[rec.Project]
	if !ok {
		return nil, undo, &say{"the project is not set up on this computer", errors.New("no project " + rec.Project)}
	}
	role, ok := set.role(p, rec.Role)
	if !ok {
		return nil, undo, &say{"there is no command for this role on this computer", errors.New("no role " + rec.Role)}
	}
	name, err := program(role.Command[0])
	if err != nil {
		return nil, undo, &say{"the agent program is not found on this computer", err}
	}
	root := set.Worktrees
	if root == "" {
		root = e.home.path("worktrees")
	}
	w, err := planWorktree(ctx, p, root, rec.Project, rec.Issue, rec.ID)
	if err == nil {
		rec.Worktree = w
		if err := e.home.save(rec); err != nil {
			return nil, undo, err
		}
		rec.Worktree, err = addWorktree(ctx, w)
	}
	if err != nil {
		return nil, undo, &say{"the git worktree was not created: see the log on the computer", err}
	}
	mcp := ""
	if usesBoard(e.home, role.Command) {
		if mcp, undo, err = e.connect(ctx, rec); err != nil {
			return nil, func() {}, err
		}
	} else if b := e.board.Load(); b.agent != "" {
		if rec.Title, err = b.title(ctx, b.agent, rec.Issue); err != nil {
			e.log.Printf("%s: the title for the commit: %v", rec.Issue, err)
		}
	}
	if err := e.home.save(rec); err != nil {
		return nil, undo, err
	}
	out, err := os.OpenFile(e.home.agentLog(rec), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, undo, err
	}
	argv := fill(role.Command[1:], rec.Issue)
	if mcp != "" {
		for i := range argv {
			argv[i] = strings.ReplaceAll(strings.ReplaceAll(argv[i], e.home.mcp(), mcp), filepath.FromSlash(e.home.mcp()), mcp)
		}
	}
	c := exec.Command(name, argv...)
	c.Dir = w.Dir
	c.Stdout, c.Stderr = out, out
	// Without NoDefaultCurrentDirectoryInExePath Windows searches the worktree for programs first.
	c.Env = append(agentEnv(fullPaths(e.environ()), role.PassEnv), "NoDefaultCurrentDirectoryInExePath=1")
	for k, v := range role.Env {
		c.Env = append(c.Env, k+"="+v)
	}
	c.Env = append(c.Env, "DOSKA_ISSUE="+rec.Issue, "DOSKA_AGENT="+rec.Agent, "DOSKA_ROLE="+rec.Role)
	if !p.GitRemotes {
		c.Env = append(c.Env, "GIT_ALLOW_PROTOCOL=none")
	}
	c.Env = append(gitConfig(c.Env, "safe.bareRepository", "explicit", "core.fsmonitor", "false"), "GIT_EDITOR=true")
	if !p.AgentGit {
		c.Env = append(c.Env, "GIT_DIR="+rec.Worktree.GitDir, "GIT_WORK_TREE="+w.Dir)
	}
	if mcp != "" {
		c.Env = noProxyLocal(c.Env)
	}
	if !p.GitHooks {
		off, err := repoHooksOff(ctx, p.Repo)
		if err != nil {
			out.Close()
			return nil, undo, err
		}
		c.Env = gitConfig(c.Env, append(off, "core.hooksPath", noHooks)...)
	}
	return c, undo, nil
}

var passed = []string{"PATH", "PATHEXT", "HOME", "USER", "LOGNAME", "SHELL", "USERNAME", "USERDOMAIN", "USERPROFILE", "HOMEDRIVE",
	"HOMEPATH", "APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "ALLUSERSPROFILE", "PUBLIC", "PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMW6432",
	"COMMONPROGRAMFILES", "COMMONPROGRAMFILES(X86)", "COMMONPROGRAMW6432", "SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "COMSPEC", "OS", "COMPUTERNAME",
	"NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE", "TEMP", "TMP", "TMPDIR", "LANG", "LANGUAGE", "TZ", "TERM", "XDG_CONFIG_HOME",
	"XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "SSL_CERT_FILE",
	"SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS", "CLAUDE_CONFIG_DIR", "CLAUDE_CODE_GIT_BASH_PATH"}

func agentEnv(env, more []string) []string {
	return slices.DeleteFunc(env, func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		same := func(x string) bool { return strings.EqualFold(x, k) }
		return !slices.ContainsFunc(passed, same) && !slices.ContainsFunc(more, same) && !strings.HasPrefix(k, "LC_")
	})
}

func (h Home) agentLog(rec *record) string {
	return filepath.Join(h.logs(), fmt.Sprintf("%s-%d.log", rec.Issue, rec.ID))
}

func (e *engine) heartbeat(ctx context.Context, j *job, orders chan<- order) {
	give := func(o order) {
		select {
		case orders <- o:
		default:
		}
	}
	var p pause
	for {
		wait := time.Duration(e.beat.Load())
		r, err := e.board.Load().heartbeat(ctx, j.rec.ID, j.rec.Claim, j.running.Load())
		if no, ok := refused(err); ok {
			e.log.Printf("%s: launch %d is over on the board: %s", j.rec.Issue, j.rec.ID, no.Text)
			give(orderGone)
			return
		}
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			if useless(err) {
				e.offline(err)
				break
			}
			wait = min(wait, max(5*time.Second, p.after(err)))
		case r.State == stateStopping:
			e.log.Printf("%s: stop", j.rec.Issue)
			give(orderStop)
		}
		select {
		case <-ctx.Done():
			return
		case <-j.beatNow:
		case <-time.After(wait):
		}
	}
}

func message(rec *record, ending string) string {
	title := rec.Title
	if title == "" {
		title = "work of the agent"
	}
	m := fmt.Sprintf("%s: %s\n\nLeft by the agent %q, launch %d.\n", rec.Issue, title, rec.Agent, rec.ID)
	if ending != outDone {
		m += "The work is not finished.\n"
	}
	return m
}

func (e *engine) closeTree(rec *record, ending string) string {
	if rec.Worktree.Dir == "" {
		return ""
	}
	if rec.Worktree.Making {
		if err := dropWorktree(context.Background(), rec.Worktree); err != nil {
			e.log.Printf("%s: worktree %s is left: %v", rec.Issue, rec.Worktree.Dir, err)
		}
		return ""
	}
	if _, err := os.Stat(rec.Worktree.Dir); err != nil {
		return ""
	}
	note, err := closeWorktree(context.Background(), rec.Worktree, message(rec, ending))
	if err != nil {
		e.log.Printf("%s: worktree %s is left: %v", rec.Issue, rec.Worktree.Dir, err)
	}
	return note
}

func (e *engine) end(j *job, outcome, reason string) {
	rec := j.rec
	if note := e.closeTree(rec, outcome); note != "" {
		reason = strings.TrimPrefix(reason+"; "+note, "; ")
	}
	rec.Phase, rec.Outcome, rec.Reason, rec.Proc = phaseEnded, outcome, reason, sys.Proc{}
	if err := e.home.save(rec); err != nil {
		e.log.Printf("%s: %v", rec.Issue, err)
	}
	e.log.Printf("%s: launch %d %s %s", rec.Issue, rec.ID, outcome, reason)
	e.mu.Lock()
	j.active = false
	e.mu.Unlock()
	e.showStatus(func(*Status) {})
	poke(e.kick)
}

func (e *engine) report(ctx context.Context, j *job) {
	rec := j.rec
	var p pause
	for {
		err := e.board.Load().finish(context.WithoutCancel(ctx), rec.ID, rec.Claim, rec.Outcome, rec.Reason)
		no, isNo := refused(err)
		if isNo {
			e.log.Printf("%s: the outcome of launch %d is not needed: %s", rec.Issue, rec.ID, no.Text)
		}
		if err == nil || isNo {
			e.forget(rec.ID)
			return
		}
		wait := p.after(err)
		if useless(err) {
			e.offline(err)
			wait = mistakePause
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
