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

// plain — имя или роль для окружения. Это произвольный текст с доски: управляющих знаков в нём быть не должно.
func plain(s string) string {
	if utf8.RuneCountInString(s) > 200 || strings.ContainsFunc(s, unicode.IsControl) {
		return ""
	}
	return s
}

// Приказы доски работающему запуску.
type order int

const (
	orderStop order = iota + 1 // человек нажал «Остановить»
	orderGone                  // запуск больше не наш
)

// take берёт запуск и доводит его до конца. Ответ мог потеряться, поэтому взятие повторяется с тем же ключом до
// ясного ответа.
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
			return // запись осталась: следующая программа повторит с тем же ключом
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

// release — запуск не дали: будить себя незачем, доска сообщит, когда что-то изменится.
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

// work поднимает агента и следит за ним. Пустой итог — запуск больше не наш, сообщать некому.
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

	// Выкладка большой рабочей копии идёт минуты: приказ доски прерывает и её.
	pctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ready := make(chan error, 1)
	var cmd *exec.Cmd
	go func() {
		var err error
		cmd, err = e.prepare(pctx, set, rec)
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

// guardSpare — насколько срок сторожа длиннее обычного: пока программа жива, время считает она.
const guardSpare = time.Minute

const agentLogMax = 64 << 20

// shorten обнуляет разросшийся журнал агента; пишет он в конец, поэтому продолжит с начала файла.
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

// say — ошибка с текстом для карточки: подробности с путями остаются в журнале компьютера.
type say struct {
	public string
	err    error
}

func (s *say) Error() string { return s.err.Error() }
func (s *say) Unwrap() error { return s.err }

// prepare — рабочая копия и команда. От доски сюда попадает только ключ карточки, а в окружение — ещё имя и роль.
func (e *engine) prepare(ctx context.Context, set *Settings, rec *record) (*exec.Cmd, error) {
	p, ok := set.Projects[rec.Project]
	if !ok {
		return nil, &say{"the project is not set up on this computer", errors.New("no project " + rec.Project)}
	}
	role, ok := set.role(p, rec.Role)
	if !ok {
		return nil, &say{"there is no command for this role on this computer", errors.New("no role " + rec.Role)}
	}
	name, err := program(role.Command[0])
	if err != nil {
		return nil, &say{"the agent program is not found on this computer", err}
	}
	root := set.Worktrees
	if root == "" {
		root = e.home.path("worktrees")
	}
	w, err := planWorktree(ctx, p, root, rec.Project, rec.Issue, rec.ID)
	if err == nil {
		rec.Worktree = w
		if err := e.home.save(rec); err != nil {
			return nil, err
		}
		rec.Worktree, err = addWorktree(ctx, w)
	}
	if err != nil {
		return nil, &say{"the git worktree was not created: see the log on the computer", err}
	}
	if token, url, err := e.home.agentToken(); err == nil && token != "" && url == e.board.Load().base+"/mcp" {
		if rec.Title, err = e.board.Load().title(ctx, token, rec.Issue); err != nil {
			e.log.Printf("%s: the title for the commit: %v", rec.Issue, err)
		}
	}
	if err := e.home.save(rec); err != nil {
		return nil, err
	}
	out, err := os.OpenFile(e.home.agentLog(rec), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	c := exec.Command(name, fill(role.Command[1:], rec.Issue)...)
	c.Dir = w.Dir
	c.Stdout, c.Stderr = out, out
	// Последняя переменная — для Windows: без неё программы ищутся сперва в текущей папке, а это рабочая копия.
	c.Env = append(agentEnv(fullPaths(e.environ()), role.PassEnv), "NoDefaultCurrentDirectoryInExePath=1")
	for k, v := range role.Env {
		c.Env = append(c.Env, k+"="+v)
	}
	c.Env = append(c.Env, "DOSKA_ISSUE="+rec.Issue, "DOSKA_AGENT="+rec.Agent, "DOSKA_ROLE="+rec.Role)
	if !p.GitRemotes {
		c.Env = append(c.Env, "GIT_ALLOW_PROTOCOL=none")
	}
	// Папка с файлами репозитория внутри копии могла бы дать git свои настройки, а с ними и команды.
	c.Env = append(gitConfig(c.Env, "safe.bareRepository", "explicit", "core.fsmonitor", "false"), "GIT_EDITOR=true")
	if !p.AgentGit {
		c.Env = append(c.Env, "GIT_DIR="+rec.Worktree.GitDir, "GIT_WORK_TREE="+w.Dir)
	}
	if !p.GitHooks {
		off, err := repoHooksOff(ctx, p.Repo)
		if err != nil {
			out.Close()
			return nil, err
		}
		c.Env = gitConfig(c.Env, append(off, "core.hooksPath", noHooks)...)
	}
	return c, nil
}

// passed — что агент получает из окружения человека само: найти программы, свою папку, временные файлы и сеть. Ключей и
// токенов здесь нет, их человек называет в pass_env.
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

// heartbeat отмечается, пока запуск идёт. Обрыв связи агента не касается: решает только ответ доски.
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

// message — текст коммита программы. Название и имя пришли с доски: каждое остаётся в своей строке.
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

// closeTree сохраняет работу агента в его ветке и убирает рабочую копию; строка — для карточки.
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

// end записывает итог до отправки: дойдёт и после перезапуска.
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

// report сообщает итог до ясного ответа. При выходе программы даёт одну попытку: остальное доделает следующая.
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
