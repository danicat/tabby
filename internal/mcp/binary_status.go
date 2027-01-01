// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// binaryTracker records the running executable's startup modification time
// so Tabby can report when a rebuilt binary is newer on disk.
type binaryTracker struct {
	path           string
	startupModTime time.Time
	statFn         func(string) (os.FileInfo, error)
}

func newDefaultBinaryTracker() *binaryTracker {
	return newBinaryTracker(os.Executable, os.Stat, true)
}

func newBinaryTracker(
	execFn func() (string, error),
	statFn func(string) (os.FileInfo, error),
	skipTempAndTest bool,
) *binaryTracker {
	if execFn == nil || statFn == nil {
		return nil
	}
	execPath, err := execFn()
	if err != nil {
		return nil
	}
	execPath = strings.TrimSpace(execPath)
	if execPath == "" {
		return nil
	}
	if skipTempAndTest && isTempOrTestBinary(execPath) {
		return nil
	}
	info, err := statFn(execPath)
	if err != nil || info == nil || info.IsDir() {
		return nil
	}
	return &binaryTracker{
		path:           execPath,
		startupModTime: info.ModTime(),
		statFn:         statFn,
	}
}

// ReloadRecommended reports whether the executable on disk has a newer
// modification time than when this process started. Any stat error or
// uninitialized tracker fails safe to false.
func (b *binaryTracker) ReloadRecommended() bool {
	if b == nil || b.path == "" || b.startupModTime.IsZero() || b.statFn == nil {
		return false
	}
	info, err := b.statFn(b.path)
	if err != nil || info == nil || info.IsDir() {
		return false
	}
	return info.ModTime().After(b.startupModTime)
}

func isTempOrTestBinary(path string) bool {
	clean := filepath.Clean(path)
	base := strings.ToLower(filepath.Base(clean))
	if strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".test.exe") {
		return true
	}
	if tmp := strings.TrimSpace(os.TempDir()); tmp != "" {
		cleanTmp := filepath.Clean(tmp)
		if isPathWithin(clean, cleanTmp) {
			return true
		}
		if resolvedTmp, err := filepath.EvalSymlinks(cleanTmp); err == nil {
			if isPathWithin(clean, filepath.Clean(resolvedTmp)) {
				return true
			}
		}
	}
	lower := strings.ToLower(filepath.ToSlash(clean))
	return strings.Contains(lower, "/go-build")
}

func isPathWithin(target, root string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
