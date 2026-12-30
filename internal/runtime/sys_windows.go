// SPDX-License-Identifier: Apache-2.0
//go:build windows

package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/danicat/tabby/internal/backend"
	"golang.org/x/sys/windows"
)

type leaderLock struct {
	f *os.File
}

func acquireLeaderLock(path string) (*leaderLock, bool, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, false, fmt.Errorf("create leader lock dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("open leader lock: %w", err)
	}
	var ov windows.Overlapped
	err = windows.LockFileEx(
		windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, &ov,
	)
	if err != nil {
		_ = f.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("acquire leader lock: %w", err)
	}
	_ = f.Truncate(0)
	_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
	return &leaderLock{f: f}, true, nil
}

func (l *leaderLock) release() error {
	if l == nil || l.f == nil {
		return nil
	}
	var ov windows.Overlapped
	err1 := windows.UnlockFileEx(windows.Handle(l.f.Fd()), 0, 1, 0, &ov)
	err2 := l.f.Close()
	l.f = nil
	if err1 != nil {
		return err1
	}
	return err2
}

func runShellCmd(ctx context.Context, workDir, command string) (int, string, error) {
	cmd := exec.Command("cmd", "/C", command)
	cmd.Dir = workDir
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	out := backend.NewCappedBuffer(4096)
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Start(); err != nil {
		return -1, "", err
	}
	job := assignWindowsJob(cmd.Process.Pid)
	defer func() {
		if job != 0 {
			_ = windows.TerminateJobObject(job, 1)
			_ = windows.CloseHandle(job)
		}
	}()

	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()

	select {
	case err := <-waitDone:
		return exitCodeFrom(err), out.String(), err
	case <-ctx.Done():
		if job != 0 {
			_ = windows.TerminateJobObject(job, 1)
		} else {
			_ = cmd.Process.Kill()
		}
		<-waitDone
		return -1, out.String(), ctx.Err()
	}
}

func assignWindowsJob(pid int) windows.Handle {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0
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
		return 0
	}
	hProc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	assignErr := windows.AssignProcessToJobObject(job, hProc)
	_ = windows.CloseHandle(hProc)
	if assignErr != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	return job
}
