package sys

import (
	"os/exec"
	"time"
)

const MarkEnv = "DOSKA_RUN_MARK"

const GuardCommand = "guard"

type Proc struct {
	PID   int    `json:"pid,omitempty"`
	Start string `json:"start,omitempty"`
}

type Tree struct {
	Proc Proc
	mark string
	cmd  *exec.Cmd
	done chan struct{}
	code int
	tree
}

func StartTree(cmd *exec.Cmd, mark string, limit time.Duration) (*Tree, error) {
	t := &Tree{cmd: cmd, mark: mark, done: make(chan struct{})}
	cmd.Env = append(cmd.Env, MarkEnv+"="+mark)
	if err := t.start(limit); err != nil {
		return nil, err
	}
	t.Proc = Proc{PID: t.cmd.Process.Pid, Start: startTime(t.cmd.Process.Pid)}
	go func() {
		t.cmd.Wait()
		t.code = t.cmd.ProcessState.ExitCode()
		t.killAll()
		t.release()
		close(t.done)
	}()
	return t, nil
}

func (t *Tree) Done() <-chan struct{} { return t.done }

func (t *Tree) ExitCode() int { return t.code }

func (t *Tree) Stop(grace time.Duration) {
	if t.ask() {
		select {
		case <-t.done:
			return
		case <-time.After(grace):
		}
	}
	t.killAll()
	<-t.done
}
