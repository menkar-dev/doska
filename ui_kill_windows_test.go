//go:build ui && windows

package main

// Chrome живёт в job object с KILL_ON_JOB_CLOSE: если тест упадёт по
// таймауту или его прервут, ОС закроет описатель вместе с процессом теста и
// добьёт Chrome со всеми дочерними процессами. Только syscall — без x/sys.

import (
	"io"
	"os/exec"
	"syscall"
	"unsafe"
)

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW         = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
)

const (
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnJobClose      = 0x2000
	processSetQuota                   = 0x0100
	processTerminate                  = 0x0001
)

type ioCounters struct{ R, W, O, RB, WB, OB uint64 }

type jobBasicLimit struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type jobExtendedLimit struct {
	Basic                 jobBasicLimit
	IO                    ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

type jobHandle syscall.Handle

func (h jobHandle) Close() error { return syscall.CloseHandle(syscall.Handle(h)) }

func prepareKill(cmd *exec.Cmd) {}

func guardProcess(cmd *exec.Cmd) io.Closer {
	job, _, _ := procCreateJobObjectW.Call(0, 0)
	if job == 0 {
		return nil
	}
	var info jobExtendedLimit
	info.Basic.LimitFlags = jobObjectLimitKillOnJobClose
	r, _, _ := procSetInformationJobObject.Call(job, jobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	if r == 0 {
		syscall.CloseHandle(syscall.Handle(job))
		return nil
	}
	ph, err := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(cmd.Process.Pid))
	if err != nil {
		syscall.CloseHandle(syscall.Handle(job))
		return nil
	}
	defer syscall.CloseHandle(ph)
	// Дочерние процессы Chrome (рендереры, GPU) наследуют job, если родитель
	// успел попасть в него до их запуска; опоздавших добьёт Browser.close.
	if r, _, _ := procAssignProcessToJobObject.Call(job, uintptr(ph)); r == 0 {
		syscall.CloseHandle(syscall.Handle(job))
		return nil
	}
	return jobHandle(job)
}
