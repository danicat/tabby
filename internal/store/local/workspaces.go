// SPDX-License-Identifier: Apache-2.0

package local

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/danicat/tabby/internal/domain"
)

func canonicalPath(absPath string) string {
	if resolved, err := filepath.EvalSymlinks(absPath); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(absPath)
}

func hasGitMarker(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// DiscoverWorkspaces scans each configured root (expanding "~") up to depth 1
// for directories containing a .git file or directory, returning deduplicated
// workspaces sorted alphabetically by name.
func DiscoverWorkspaces(roots []string) ([]domain.DiscoveredWorkspace, error) {
	seen := make(map[string]bool)
	out := []domain.DiscoveredWorkspace{}
	add := func(dir string) {
		canon := canonicalPath(dir)
		if seen[canon] {
			return
		}
		seen[canon] = true
		out = append(out, domain.DiscoveredWorkspace{
			Name: filepath.Base(canon),
			Path: canon,
		})
	}
	for _, raw := range roots {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		root, err := domain.ExpandAbsPath(raw)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(root)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		if !info.IsDir() {
			continue
		}
		if hasGitMarker(root) {
			add(root)
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			child := filepath.Join(root, e.Name())
			ci, err := os.Stat(child)
			if err != nil || !ci.IsDir() {
				continue
			}
			if hasGitMarker(child) {
				add(child)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		ni, nj := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if ni != nj {
			return ni < nj
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}
