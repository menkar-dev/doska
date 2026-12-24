package sys

import (
	"os/exec"
	"time"
)

// MarkEnv — метка запуска в окружении агента: по ней находятся процессы, ушедшие из группы.
const MarkEnv = "DOSKA_RUN_MARK"

// GuardCommand — внутренняя команда программы: сторож агента (Guard).
const GuardCommand = "guard"

// Proc — процесс, каким его узнает следующий запуск программы. Номер система выдаёт повторно, поэтому с ним
// хранится время старта.
type Proc struct {
	PID   int    `json:"pid,omitempty"`
	Start string `json:"start,omitempty"`
}

// Tree — агент со всеми процессами, которые он породил.
type Tree struct {
	Proc Proc
	mark string
	cmd  *exec.Cmd
	done chan struct{}
	code int
	tree // своё у каждой системы
}

// StartTree запускает команду так, чтобы её можно было закончить вместе с потомками. Со смертью программы кончается и
// агент; limit — крайний срок и на этот случай. Вывод команды — только файлы: с трубой Wait ждал бы каждого потомка.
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
		t.killAll() // сам агент закончил, его фоновые процессы не остаются
		t.release()
		close(t.done)
	}()
	return t, nil
}

// Done закрывается, когда не осталось ни агента, ни его процессов.
func (t *Tree) Done() <-chan struct{} { return t.done }

// ExitCode — код выхода агента; действителен после Done.
func (t *Tree) ExitCode() int { return t.code }

// Stop просит процессы закончить, через grace добивает и ждёт конца.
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
