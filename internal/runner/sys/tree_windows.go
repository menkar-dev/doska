package sys

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// tree — Job Object: потомок попадает в него сам и выйти не может, а со смертью программы система закрывает
// последний описатель и завершает всё дерево.
type tree struct {
	mu  sync.Mutex
	job windows.Handle
}

func (t *Tree) start(time.Duration) error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fmt.Errorf("job object: %w", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return fmt.Errorf("job object: %w", err)
	}
	// Стартует приостановленным: иначе потомок успел бы родиться до включения в Job Object.
	t.cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true,
		CreationFlags: windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
	if err := t.cmd.Start(); err != nil {
		windows.CloseHandle(job)
		return err
	}
	if err = assign(job, uint32(t.cmd.Process.Pid)); err == nil {
		err = resume(uint32(t.cmd.Process.Pid))
	}
	if err != nil {
		t.cmd.Process.Kill()
		t.cmd.Wait()
		windows.CloseHandle(job)
		return err
	}
	t.job = job
	return nil
}

func assign(job windows.Handle, pid uint32) error {
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.AssignProcessToJobObject(job, h)
}

func resume(pid uint32) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snap)
	e := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	for err = windows.Thread32First(snap, &e); err == nil; err = windows.Thread32Next(snap, &e) {
		if e.OwnerProcessID != pid {
			continue
		}
		h, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, e.ThreadID)
		if err != nil {
			return err
		}
		_, err = windows.ResumeThread(h)
		windows.CloseHandle(h)
		return err
	}
	return fmt.Errorf("no thread to resume: %w", err)
}

// ask — консольного сигнала у процесса без окна нет, завершаем сразу.
func (t *Tree) ask() bool { return false }

func (t *Tree) killAll() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job == 0 {
		return
	}
	windows.TerminateJobObject(t.job, 1)
	// Дождаться конца всех: живой процесс держал бы файлы рабочей копии.
	for i := 0; i < 200 && jobActive(t.job) > 0; i++ {
		time.Sleep(25 * time.Millisecond)
	}
}

func (t *Tree) release() {
	t.mu.Lock()
	defer t.mu.Unlock()
	windows.CloseHandle(t.job)
	t.job = 0
}

func jobActive(job windows.Handle) uint32 {
	var a struct { // JOBOBJECT_BASIC_ACCOUNTING_INFORMATION
		times                                          [4]int64
		pageFaults, total, activeProcesses, terminated uint32
	}
	const basicAccounting = 1
	if windows.QueryInformationJobObject(job, basicAccounting, uintptr(unsafe.Pointer(&a)), uint32(unsafe.Sizeof(a)), nil) != nil {
		return 0
	}
	return a.activeProcesses
}

// Guard здесь не нужен: дерево кончается вместе с программой.
func Guard([]string) int { return 2 }

func startTime(int) string { return "" }

// KillLeft — остались ли процессы прежней программы: Job Object закончил их вместе с ней.
func KillLeft(Proc, string) bool { return false }

// Hide — служебная команда (git, проверка) без мелькающего окна.
func Hide(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

// Whole — служебная команда, которую отмена контекста заканчивает вместе с потомками: git выкладывает файлы не сам.
func Whole(c *exec.Cmd) {
	Hide(c)
	c.Cancel = func() error {
		if dir, err := windows.GetSystemDirectory(); err == nil {
			k := exec.Command(filepath.Join(dir, "taskkill.exe"), "/T", "/F", "/PID", strconv.Itoa(c.Process.Pid))
			Hide(k)
			k.Run()
		}
		return c.Process.Kill()
	}
}
