// SPDX-License-Identifier: Apache-2.0

package domain

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/danicat/mcp-app-kit/pathguard"
)

// ExpandHomePath trims raw and expands a leading "~", "~/", or "~\\" to the user's home directory.
func ExpandHomePath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", fmt.Errorf("path cannot be empty")
	}
	if strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("path cannot contain NUL bytes")
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if p == "~" {
			return home, nil
		}
		return filepath.Join(home, p[2:]), nil
	}
	return p, nil
}

// ExpandAbsPath expands a leading "~" path and resolves it to an absolute path.
func ExpandAbsPath(raw string) (string, error) {
	p, err := ExpandHomePath(raw)
	if err != nil {
		return "", err
	}
	return filepath.Abs(p)
}

// IsFilesystemRoot reports whether cleanAbs is the filesystem or volume root (such as "/" or "C:\").
func IsFilesystemRoot(cleanAbs string) bool {
	c := filepath.Clean(cleanAbs)
	return filepath.Dir(c) == c
}

// ValidateWorkspaceRoots verifies every configured workspace root is an absolute
// non-root path without NUL bytes.
func ValidateWorkspaceRoots(roots []string) error {
	for _, r := range roots {
		trimmed := strings.TrimSpace(r)
		if trimmed == "" {
			continue
		}
		if strings.ContainsRune(trimmed, 0) {
			return fmt.Errorf("workspace root %q contains NUL byte", r)
		}
		exp, err := ExpandHomePath(trimmed)
		if err != nil {
			return fmt.Errorf("workspace root %q: %w", r, err)
		}
		if !filepath.IsAbs(exp) {
			return fmt.Errorf("workspace root %q must be an absolute path", r)
		}
		if IsFilesystemRoot(exp) {
			return fmt.Errorf("workspace root %q cannot be the filesystem root", r)
		}
	}
	return nil
}

// resolveRawPathForConfinement resolves symlinks step-by-step on an uncleaned path so
// patterns like "/allowed/symlink_out/.." cannot collapse the symlink before confinement checks.
func resolveRawPathForConfinement(raw string) (string, error) {
	expanded, err := ExpandHomePath(raw)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(expanded) {
		return "", fmt.Errorf("workspace path %q must be absolute", raw)
	}
	// If the exact path exists on disk, EvalSymlinks resolves symlinks in OS traversal order.
	if realPath, err := filepath.EvalSymlinks(expanded); err == nil {
		return filepath.Clean(realPath), nil
	}
	// For non-existent targets (such as a new directory to initialize), reject raw ".."
	// segments before cleaning so "<symlink>/.." cannot escape before symlink resolution.
	for seg := range strings.SplitSeq(filepath.ToSlash(expanded), "/") {
		if seg == ".." {
			return "", fmt.Errorf("non-existent workspace path %q cannot contain '..' segments", raw)
		}
	}
	return filepath.Clean(expanded), nil
}

// IsProtectedPath reports whether cleanAbs points to or inside a sensitive
// credential or keychain directory (such as ~/.ssh, ~/.gnupg, ~/.aws, or Library/Keychains).
func IsProtectedPath(cleanAbs string) bool {
	slashed := "/" + strings.ToLower(strings.Trim(filepath.ToSlash(filepath.Clean(cleanAbs)), "/")) + "/"
	for _, blocked := range []string{
		"/.ssh/",
		"/.gnupg/",
		"/.aws/",
		"/.kube/",
		"/.config/gcloud/",
		"/library/keychains/",
	} {
		if strings.Contains(slashed, blocked) {
			return true
		}
	}
	return false
}

// IsWorkspaceAllowed reports whether a local workspace path is confined within
// configured workspace roots (failing closed when roots is empty) and not inside
// sensitive credential directories.
func IsWorkspaceAllowed(workspace string, roots []string) bool {
	ws := strings.TrimSpace(workspace)
	if ws == "" || strings.ContainsRune(ws, 0) {
		return false
	}
	resolvedTarget, err := resolveRawPathForConfinement(ws)
	if err != nil || IsFilesystemRoot(resolvedTarget) || IsProtectedPath(resolvedTarget) {
		return false
	}
	absRoots := make([]string, 0, len(roots))
	for _, r := range roots {
		if strings.TrimSpace(r) == "" {
			continue
		}
		ar, err := ExpandAbsPath(r)
		if err != nil || IsFilesystemRoot(ar) {
			return false
		}
		absRoots = append(absRoots, ar)
	}
	if len(absRoots) == 0 {
		return false
	}
	return pathguard.EnsureConfined(absRoots, resolvedTarget) == nil
}
