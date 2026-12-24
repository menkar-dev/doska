//go:build !windows

package sys

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// tree — группа процессов во главе со сторожем. life открыт, пока жива программа.
type tree struct{ life *os.File }

func (t *Tree) start(limit time.Duration) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	c := t.cmd
	g := exec.Command(exe, append([]string{GuardCommand, strconv.Itoa(int(limit.Seconds())), c.Path}, c.Args[1:]...)...)
	g.Dir, g.Env, g.Stdin, g.Stdout, g.Stderr = c.Dir, c.Env, r, c.Stdout, c.Stderr
	g.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := g.Start(); err != nil {
		w.Close()
		return err
	}
	t.cmd, t.life = g, w
	return nil
}

// Guard держит агента: args — срок в секундах, программа, её аргументы. Стандартный ввод — труба от программы запуска;
// её конец значит, что программы больше нет, и агент кончается вместе с нею. Код выхода — код агента.
func Guard(args []string) int {
	if len(args) < 2 {
		return 2
	}
	sec, err := strconv.Atoi(args[0])
	if err != nil {
		return 2
	}
	// Просьба закончить приходит всей группе: агент закончит, а сторож дождётся его.
	asked := make(chan os.Signal, 1)
	signal.Notify(asked, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	c := exec.Command(args[1], args[2:]...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if err := c.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "doska-runner:", err)
		return 127
	}
	orphan, done := make(chan struct{}), make(chan struct{})
	go func() {
		io.Copy(io.Discard, os.Stdin)
		close(orphan)
	}()
	go func() {
		c.Wait()
		close(done)
	}()
	select {
	case <-done:
		if st, ok := c.ProcessState.Sys().(syscall.WaitStatus); ok && st.Signaled() {
			return 128 + int(st.Signal())
		}
		return c.ProcessState.ExitCode()
	case <-orphan:
	case <-time.After(time.Duration(sec) * time.Second):
	}
	syscall.Kill(0, syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(guardGrace):
	}
	killMarked(os.Getenv(MarkEnv))
	syscall.Kill(0, syscall.SIGKILL)
	return 1
}

const guardGrace = 10 * time.Second

func (t *Tree) ask() bool {
	// Собранный процесс свой номер уже отдал.
	if startTime(t.Proc.PID) == t.Proc.Start {
		syscall.Kill(-t.Proc.PID, syscall.SIGTERM)
	}
	return true
}

func (t *Tree) killAll() { killGroup(t.cmd.Process.Pid, t.mark) }

func (t *Tree) release() { t.life.Close() }

func groupAlive(pgid int) bool {
	err := syscall.Kill(-pgid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// killGroup завершает группу и процессы с меткой, пока не кончатся: между обходами могут родиться новые.
func killGroup(pgid int, mark string) {
	for i := 0; i < 100; i++ {
		syscall.Kill(-pgid, syscall.SIGKILL)
		left := marked(mark)
		for _, pid := range left {
			syscall.Kill(pid, syscall.SIGKILL)
		}
		if len(left) == 0 && !groupAlive(pgid) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// KillLeft завершает агента, которого прежняя программа не успела закончить; true — было кого.
func KillLeft(p Proc, mark string) bool {
	ours := p.PID > 0 && p.Start != "" && startTime(p.PID) == p.Start
	if !ours && len(marked(mark)) == 0 {
		return false
	}
	if !ours {
		p.PID = 0
	}
	if p.PID > 0 {
		killGroup(p.PID, mark)
		return true
	}
	killMarked(mark)
	return true
}

func killMarked(mark string) {
	for i := 0; i < 100; i++ {
		left := marked(mark)
		if len(left) == 0 {
			return
		}
		for _, pid := range left {
			syscall.Kill(pid, syscall.SIGKILL)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func Hide(*exec.Cmd) {}

// Whole — служебная команда, которую отмена контекста заканчивает вместе с потомками: git выкладывает файлы не сам.
func Whole(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
}

// markedIn — номера процессов с меткой в выводе ps, где за командой идёт окружение.
func markedIn(out, mark string) []int {
	if mark == "" {
		return nil
	}
	var pids []int
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 2 || !slices.Contains(f[1:], MarkEnv+"="+mark) {
			continue
		}
		if pid, err := strconv.Atoi(f[0]); err == nil && pid > 1 && pid != os.Getpid() {
			pids = append(pids, pid)
		}
	}
	return pids
}
