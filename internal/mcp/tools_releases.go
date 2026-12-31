// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danicat/mcp-app-kit/mcpui"
	"github.com/danicat/tabby/internal/domain"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	releaseGitTimeout      = 3 * time.Second
	maxReleaseGitWorkers   = 6
	maxReleaseHighlights   = 3
	maxReleaseHighlightLen = 96
	maxReleaseBumpCommits  = 50
)

var (
	semverTagRE     = regexp.MustCompile(`^(v?)(\d+)\.(\d+)\.(\d+)(?:[-+].*)?$`)
	targetVersionRE = regexp.MustCompile(`(?i)\bv?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?\b`)
)

func (s *Server) handleReleases(ctx context.Context, _ *sdkmcp.CallToolRequest, in ReleasesInput) (*sdkmcp.CallToolResult, ReleasesOutput, error) {
	settings, err := s.repo.GetSettings(ctx)
	if err != nil {
		return toolErr[ReleasesOutput](err)
	}
	snap, err := s.loadBoardSnapshot(ctx)
	if err != nil {
		return toolErr[ReleasesOutput](err)
	}

	wsFilter := buildWorkspaceFilter(in.Workspaces)
	query := strings.ToLower(strings.TrimSpace(in.Query))

	// Build active in-progress column map (all non-done columns after the backlog column).
	backlogCol, _ := resolvePlanningColumns(snap.board.Columns)
	activeCols := make(map[string]domain.Column, len(snap.board.Columns))
	for _, c := range snap.board.Columns {
		if !c.MarksDone && c.ID != backlogCol.ID {
			activeCols[c.ID] = c
		}
	}

	// Correlate active release-tagged cards on the board.
	inProgress := make([]InProgressRelease, 0)
	activePaths := make(map[string]struct{})
	for i, full := range snap.fullCards {
		if !domain.HasTag(full.Tags, "release") {
			continue
		}
		col, ok := activeCols[full.Column]
		if !ok {
			continue
		}
		var wsName, wsPath string
		if full.Environment != nil && strings.TrimSpace(full.Environment.Path) != "" {
			wsPath = canonicalReleasePath(full.Environment.Path)
			wsName = filepath.Base(wsPath)
			activePaths[wsPath] = struct{}{}
		}
		if len(wsFilter) > 0 && !matchesWorkspaceFilter(wsFilter, wsName, wsPath) {
			continue
		}
		item := InProgressRelease{
			CardID:        full.ID,
			Title:         full.Title,
			WorkspaceName: wsName,
			WorkspacePath: wsPath,
			TargetVersion: extractTargetVersion(full.Title, full.Description),
			ColumnID:      col.ID,
			ColumnLabel:   col.Label,
			BlockedBy:     snap.cards[i].BlockedBy,
		}
		if query != "" && !inProgressMatchesQuery(item, query) {
			continue
		}
		inProgress = append(inProgress, item)
	}

	// Filter discovered workspaces before running read-only Git inspections.
	targets := make([]domain.DiscoveredWorkspace, 0, len(snap.workspaces))
	for _, ws := range snap.workspaces {
		canon := canonicalReleasePath(ws.Path)
		if _, hasActive := activePaths[canon]; hasActive {
			continue
		}
		if len(wsFilter) > 0 && !matchesWorkspaceFilter(wsFilter, ws.Name, canon) {
			continue
		}
		targets = append(targets, domain.DiscoveredWorkspace{Name: ws.Name, Path: canon})
	}

	// Inspect Git repositories concurrently with bounded parallelism and timeouts.
	results := inspectReleaseWorkspaces(ctx, targets, in.IncludeUntagged)

	pending := make([]ReleaseRepo, 0)
	released := make([]ReleaseRepo, 0)
	for _, res := range results {
		if !res.ok {
			continue
		}
		repo := res.repo
		if repo.Untagged {
			if !in.IncludeUntagged {
				continue
			}
			if query != "" && !releaseRepoMatchesQuery(repo, query) {
				continue
			}
			pending = append(pending, repo)
			continue
		}
		if query != "" && !releaseRepoMatchesQuery(repo, query) {
			continue
		}
		if repo.AheadCount > 0 {
			pending = append(pending, repo)
		} else {
			released = append(released, repo)
		}
	}

	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = "Releases"
	}

	out := ReleasesOutput{
		Surface:    "releases",
		Title:      title,
		Prompt:     strings.TrimSpace(in.Prompt),
		Settings:   settings,
		Pending:    pending,
		InProgress: inProgress,
		Released:   released,
		Revision:   snap.board.Revision,
	}

	return mcpui.StructuredResult(formatReleasesText(out), out)
}

type gitInspectResult struct {
	ok   bool
	repo ReleaseRepo
}

type gitRunnerFunc func(ctx context.Context, dir string, args ...string) (string, error)

func inspectReleaseWorkspaces(ctx context.Context, workspaces []domain.DiscoveredWorkspace, includeUntagged bool) []gitInspectResult {
	results := make([]gitInspectResult, len(workspaces))
	if len(workspaces) == 0 {
		return results
	}
	sem := make(chan struct{}, maxReleaseGitWorkers)
	var wg sync.WaitGroup
	for i, ws := range workspaces {
		wg.Add(1)
		go func(idx int, w domain.DiscoveredWorkspace) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			repo, ok := inspectGitReleaseRepo(ctx, w, includeUntagged)
			results[idx] = gitInspectResult{ok: ok, repo: repo}
		}(i, ws)
	}
	wg.Wait()
	return results
}

func inspectGitReleaseRepo(parentCtx context.Context, ws domain.DiscoveredWorkspace, includeUntagged bool) (ReleaseRepo, bool) {
	return inspectGitReleaseRepoWith(parentCtx, ws, includeUntagged, runReadOnlyGit)
}

func inspectGitReleaseRepoWith(parentCtx context.Context, ws domain.DiscoveredWorkspace, includeUntagged bool, runGit gitRunnerFunc) (ReleaseRepo, bool) {
	ctx, cancel := context.WithTimeout(parentCtx, releaseGitTimeout)
	defer cancel()

	// Skip empty/unborn repos or non-git directories gracefully.
	if _, err := runGit(ctx, ws.Path, "rev-parse", "--verify", "--end-of-options", "HEAD"); err != nil {
		return ReleaseRepo{}, false
	}

	repo := ReleaseRepo{
		Name: ws.Name,
		Path: ws.Path,
	}

	// Check latest reachable tag before git status so excluded untagged repos exit early.
	tagOut, tagErr := runGit(ctx, ws.Path, "describe", "--tags", "--abbrev=0")
	if ctx.Err() != nil {
		return ReleaseRepo{}, false
	}
	if tagErr != nil || strings.TrimSpace(tagOut) == "" {
		if !includeUntagged {
			return ReleaseRepo{}, false
		}
		statusOut, err := runGit(ctx, ws.Path, "status", "--porcelain")
		if err != nil {
			return ReleaseRepo{}, false
		}
		cntOut, err := runGit(ctx, ws.Path, "rev-list", "--count", "--end-of-options", "HEAD")
		if err != nil {
			return ReleaseRepo{}, false
		}
		aheadCount, err := strconv.Atoi(strings.TrimSpace(cntOut))
		if err != nil {
			return ReleaseRepo{}, false
		}
		repo.Untagged = true
		repo.DirtyCount = countNonEmptyLines(statusOut)
		repo.AheadCount = aheadCount
		if logOut, err := runGit(ctx, ws.Path, "log", "--format=%s", "-n", strconv.Itoa(maxReleaseHighlights), "--end-of-options", "HEAD"); err == nil {
			repo.Highlights = parseCommitHighlights(logOut, maxReleaseHighlights)
		} else if ctx.Err() != nil {
			return ReleaseRepo{}, false
		}
		repo.SuggestedBump = "minor"
		repo.SuggestedVersion = "v0.1.0"
		return repo, true
	}

	repo.LatestTag = strings.TrimSpace(tagOut)
	if strings.HasPrefix(repo.LatestTag, "-") {
		return ReleaseRepo{}, false
	}

	// Working-tree cleanliness count: fail closed on error/timeout so dirty repos are never reported clean.
	statusOut, err := runGit(ctx, ws.Path, "status", "--porcelain")
	if err != nil {
		return ReleaseRepo{}, false
	}
	repo.DirtyCount = countNonEmptyLines(statusOut)

	// Unreleased commit count: fail closed on error/timeout so pending repos are never misclassified as released.
	revRange := repo.LatestTag + "..HEAD"
	cntOut, err := runGit(ctx, ws.Path, "rev-list", "--count", "--end-of-options", revRange)
	if err != nil {
		return ReleaseRepo{}, false
	}
	aheadCount, err := strconv.Atoi(strings.TrimSpace(cntOut))
	if err != nil {
		return ReleaseRepo{}, false
	}
	repo.AheadCount = aheadCount

	if repo.AheadCount > 0 {
		if logOut, err := runGit(ctx, ws.Path, "log", "--format=%s", "-n", strconv.Itoa(maxReleaseBumpCommits), "--end-of-options", revRange); err == nil {
			subjects := splitNonEmptyLines(logOut)
			repo.Highlights = truncateHighlights(subjects, maxReleaseHighlights)
			repo.SuggestedBump = suggestSemverBump(subjects)
		} else if ctx.Err() != nil {
			return ReleaseRepo{}, false
		} else {
			repo.SuggestedBump = "patch"
		}
		repo.SuggestedVersion = nextSemverTag(repo.LatestTag, repo.SuggestedBump)
		return repo, true
	}

	if dateOut, err := runGit(ctx, ws.Path, "log", "-1", "--format=%cs", "--end-of-options", repo.LatestTag); err == nil {
		repo.ReleasedAt = strings.TrimSpace(dateOut)
	} else if ctx.Err() != nil {
		return ReleaseRepo{}, false
	}

	return repo, true
}

func runReadOnlyGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func canonicalReleasePath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	cleaned := filepath.Clean(trimmed)
	if expanded, err := domain.ExpandAbsPath(cleaned); err == nil {
		cleaned = expanded
	}
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(resolved)
	}
	return cleaned
}

func buildWorkspaceFilter(raw []string) map[string]struct{} {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(raw)*2)
	for _, item := range raw {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		out[strings.ToLower(trimmed)] = struct{}{}
		canon := canonicalReleasePath(trimmed)
		if canon != "" {
			out[strings.ToLower(canon)] = struct{}{}
		}
	}
	return out
}

func matchesWorkspaceFilter(filter map[string]struct{}, name, path string) bool {
	if len(filter) == 0 {
		return true
	}
	if _, ok := filter[strings.ToLower(strings.TrimSpace(name))]; ok {
		return true
	}
	if path != "" {
		if _, ok := filter[strings.ToLower(path)]; ok {
			return true
		}
	}
	return false
}

func releaseRepoMatchesQuery(repo ReleaseRepo, query string) bool {
	if strings.Contains(strings.ToLower(repo.Name), query) ||
		strings.Contains(strings.ToLower(repo.Path), query) ||
		strings.Contains(strings.ToLower(repo.LatestTag), query) ||
		strings.Contains(strings.ToLower(repo.SuggestedVersion), query) {
		return true
	}
	for _, h := range repo.Highlights {
		if strings.Contains(strings.ToLower(h), query) {
			return true
		}
	}
	return false
}

func inProgressMatchesQuery(item InProgressRelease, query string) bool {
	return strings.Contains(strings.ToLower(item.CardID), query) ||
		strings.Contains(strings.ToLower(item.Title), query) ||
		strings.Contains(strings.ToLower(item.WorkspaceName), query) ||
		strings.Contains(strings.ToLower(item.WorkspacePath), query) ||
		strings.Contains(strings.ToLower(item.TargetVersion), query) ||
		strings.Contains(strings.ToLower(item.ColumnLabel), query)
}

func extractTargetVersion(title, desc string) string {
	if m := targetVersionRE.FindString(title); m != "" {
		return m
	}
	return targetVersionRE.FindString(truncateRunes(desc, 400))
}

func suggestSemverBump(subjects []string) string {
	for _, s := range subjects {
		lower := strings.ToLower(strings.TrimSpace(s))
		if strings.HasPrefix(lower, "feat:") ||
			strings.HasPrefix(lower, "feat!:") ||
			strings.HasPrefix(lower, "feat(") {
			return "minor"
		}
	}
	return "patch"
}

func nextSemverTag(latestTag, bump string) string {
	m := semverTagRE.FindStringSubmatch(strings.TrimSpace(latestTag))
	if len(m) != 5 {
		return ""
	}
	prefix := m[1]
	major, err1 := strconv.Atoi(m[2])
	minor, err2 := strconv.Atoi(m[3])
	patch, err3 := strconv.Atoi(m[4])
	if err1 != nil || err2 != nil || err3 != nil {
		return ""
	}
	if bump == "minor" {
		return fmt.Sprintf("%s%d.%d.0", prefix, major, minor+1)
	}
	return fmt.Sprintf("%s%d.%d.%d", prefix, major, minor, patch+1)
}

func splitNonEmptyLines(raw string) []string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func countNonEmptyLines(raw string) int {
	return len(splitNonEmptyLines(raw))
}

func parseCommitHighlights(raw string, maxItems int) []string {
	return truncateHighlights(splitNonEmptyLines(raw), maxItems)
}

func truncateHighlights(subjects []string, maxItems int) []string {
	if len(subjects) == 0 || maxItems <= 0 {
		return nil
	}
	limit := min(len(subjects), maxItems)
	out := make([]string, 0, limit)
	for _, s := range subjects[:limit] {
		out = append(out, truncateRunes(s, maxReleaseHighlightLen))
	}
	return out
}

func formatReleasesText(out ReleasesOutput) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %d pending, %d in progress, %d released.\n",
		out.Title, len(out.Pending), len(out.InProgress), len(out.Released))
	if out.Prompt != "" {
		fmt.Fprintf(&b, "%s\n", out.Prompt)
	}
	if len(out.Pending) > 0 {
		b.WriteString("\nPending:\n")
		for _, r := range out.Pending {
			tag := r.LatestTag
			if r.Untagged {
				tag = "untagged"
			}
			tree := "clean"
			if r.DirtyCount > 0 {
				tree = fmt.Sprintf("%d dirty", r.DirtyCount)
			}
			fmt.Fprintf(&b, "- %s (%s, %d unreleased, suggest %s", r.Name, tag, r.AheadCount, r.SuggestedBump)
			if r.SuggestedVersion != "" {
				fmt.Fprintf(&b, " -> %s", r.SuggestedVersion)
			}
			fmt.Fprintf(&b, ", %s)\n", tree)
		}
	}
	if len(out.InProgress) > 0 {
		b.WriteString("\nIn Progress:\n")
		for _, r := range out.InProgress {
			fmt.Fprintf(&b, "- %s [%s] %s", r.CardID, r.ColumnLabel, r.Title)
			if r.TargetVersion != "" {
				fmt.Fprintf(&b, " (%s)", r.TargetVersion)
			}
			if len(r.BlockedBy) > 0 {
				fmt.Fprintf(&b, " [blocked by %s]", strings.Join(r.BlockedBy, ", "))
			}
			b.WriteByte('\n')
		}
	}
	if len(out.Released) > 0 {
		b.WriteString("\nReleased:\n")
		for _, r := range out.Released {
			fmt.Fprintf(&b, "- %s (%s", r.Name, r.LatestTag)
			if r.ReleasedAt != "" {
				fmt.Fprintf(&b, ", %s", r.ReleasedAt)
			}
			b.WriteString(")\n")
		}
	}
	b.WriteString("\nWaiting for the user to review and send a release plan in the inline widget.")
	return b.String()
}
