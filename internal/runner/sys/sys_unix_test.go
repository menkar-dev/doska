//go:build !windows

package sys

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Срок держит сторож: программа его не отсчитывает.
func TestGuardKeepsTheDeadline(t *testing.T) {
	out := filepath.Join(t.TempDir(), "tick")
	tree, err := StartTree(exec.Command(os.Args[0], "role", "agent", out), "mark-of-the-deadline", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	waitTick(t, out)
	select {
	case <-tree.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("срок не соблюдён")
	}
	if ticking(out) {
		t.Fatal("потомок жив")
	}
}

// Вместе с программой убили и сторожа: оставшихся находит по метке следующая программа.
func TestOrphansAreFoundByTheMark(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("окружение чужого процесса здесь видно не всегда")
	}
	out := filepath.Join(t.TempDir(), "tick")
	c := exec.Command(os.Args[0], "role", "program", out)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	waitTick(t, out)
	waitTick(t, out+".pid")
	raw, _ := os.ReadFile(out + ".pid")
	guard, _ := strconv.Atoi(string(raw))
	if guard < 2 {
		t.Fatalf("%q", raw)
	}
	c.Process.Signal(syscall.SIGSTOP) // иначе программа успела бы заметить смерть сторожа и убрать за ним
	syscall.Kill(guard, syscall.SIGKILL)
	c.Process.Kill()
	c.Wait()
	if !ticking(out) {
		t.Fatal("проверять некого")
	}
	if !KillLeft(Proc{}, "mark-of-the-test") {
		t.Error("оставшийся агент не найден")
	}
	if ticking(out) {
		t.Fatal("потомок жив")
	}
}

func TestGuardKeepsTheExitCode(t *testing.T) {
	for script, want := range map[string]int{"exit 7": 7, "kill -9 $$": 137, "exit 0": 0} {
		tree, err := StartTree(exec.Command("/bin/sh", "-c", script), "mark-of-the-code", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if <-tree.Done(); tree.ExitCode() != want {
			t.Errorf("%s: %d", script, tree.ExitCode())
		}
	}
}

func TestLockedKeyring(t *testing.T) {
	began := time.Now()
	_, _, err := Secrets{Wait: 200 * time.Millisecond}.tool(nil, "/bin/sh", "-c", "sleep 30")
	if !errors.Is(err, ErrNoStore) || !strings.Contains(err.Error(), "locked") || time.Since(began) > 5*time.Second {
		t.Fatalf("%v через %v", err, time.Since(began))
	}
}

func TestMarkedIn(t *testing.T) {
	out := " 12 node a.js A=1 DOSKA_RUN_MARK=abc B=2\n 13 node DOSKA_RUN_MARK=abcd\nbad DOSKA_RUN_MARK=abc\n 14 x\n"
	if got := markedIn(out, "abc"); !slices.Equal(got, []int{12}) {
		t.Fatal(got)
	}
	if got := markedIn(out, ""); got != nil {
		t.Fatal(got)
	}
}
