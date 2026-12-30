// SPDX-License-Identifier: Apache-2.0
//go:build windows

package local

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type procGroup struct {
	job  windows.Handle
	proc *os.Process
}

func prepareCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP,
	}
}

func attachProcessGroup(cmd *exec.Cmd) (*procGroup, error) {
	if cmd.Process == nil {
		return nil, errors.New("process not started")
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return &procGroup{proc: cmd.Process}, nil
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		return &procGroup{proc: cmd.Process}, nil
	}
	hProc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return &procGroup{proc: cmd.Process}, nil
	}
	assignErr := windows.AssignProcessToJobObject(job, hProc)
	_ = windows.CloseHandle(hProc)
	if assignErr != nil {
		_ = windows.CloseHandle(job)
		return &procGroup{proc: cmd.Process}, nil
	}
	return &procGroup{job: job, proc: cmd.Process}, nil
}

func (pg *procGroup) terminate(waitDone <-chan struct{}, grace time.Duration) {
	if pg == nil {
		return
	}
	if grace <= 0 {
		grace = 5 * time.Second
	}
	select {
	case <-waitDone:
	case <-time.After(min(grace, 250*time.Millisecond)):
	}
	if pg.job != 0 {
		_ = windows.TerminateJobObject(pg.job, 1)
		_ = windows.CloseHandle(pg.job)
		pg.job = 0
	} else if pg.proc != nil {
		_ = pg.proc.Kill()
	}
	<-waitDone
}
