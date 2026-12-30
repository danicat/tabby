// SPDX-License-Identifier: Apache-2.0
//go:build !windows

package local

import (
	"os"
	"syscall"
)

func lockFileShared(f *os.File) error    { return syscall.Flock(int(f.Fd()), syscall.LOCK_SH) }
func lockFileExclusive(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX) }
func unlockFile(f *os.File) error        { return syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }
