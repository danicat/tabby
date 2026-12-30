// SPDX-License-Identifier: Apache-2.0
//go:build !windows

package local

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

type procGroup struct {
	pgid int
}

func prepareCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func attachProcessGroup(cmd *exec.Cmd) (*procGroup, error) {
	if cmd.Process == nil {
		return nil, errors.New("process not started")
	}
	return &procGroup{pgid: cmd.Process.Pid}, nil
}

// terminate sends SIGTERM to the entire process group first and waits up to
// grace for both the leader process and all group members to exit before
// escalating to SIGKILL, preventing orphaned worker or tool grandchildren.
func (pg *procGroup) terminate(waitDone <-chan struct{}, grace time.Duration) {
	if pg == nil || pg.pgid <= 0 {
		return
	}
	if grace <= 0 {
		grace = 5 * time.Second
	}
	_ = syscall.Kill(-pg.pgid, syscall.SIGTERM)

	deadline := time.NewTimer(grace)
	defer deadline.Stop()
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()

	waited := false
	for {
		if !waited {
			select {
			case <-waitDone:
				waited = true
			default:
			}
		}
		if waited && !pgAlive(pg.pgid) {
			return
		}
		select {
		case <-waitDone:
			waited = true
			if !pgAlive(pg.pgid) {
				return
			}
		case <-poll.C:
			if waited && !pgAlive(pg.pgid) {
				return
			}
		case <-deadline.C:
			_ = syscall.Kill(-pg.pgid, syscall.SIGKILL)
			if !waited {
				<-waitDone
			}
			return
		}
	}
}

func pgAlive(pgid int) bool {
	err := syscall.Kill(-pgid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
