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
	"slices"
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
	semverTagRE      = regexp.MustCompile(`^(v?)(\d+)\.(\d+)\.(\d+)(?:[-+].*)?$`)
	targetVersionRE  = regexp.MustCompile(`(?i)\bv?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?\b`)
	breakingCommitRE = regexp.MustCompile(`^[a-z][a-z0-9_-]*(?:\([^)]+\))?!:`)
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

	reqWorkspaces := collectNonEmptyStrings(in.Workspace, in.Workspaces)
	reqCardIDs := collectNonEmptyStrings(in.CardID, in.CardIDs)
	if len(reqWorkspaces) > 0 || len(reqCardIDs) > 0 {
		return s.handleReleasesWorkbench(ctx, settings, snap, in, reqWorkspaces, reqCardIDs)
	}
	return s.handleReleasesPortfolio(ctx, settings, snap, in)
}

func (s *Server) handleReleasesPortfolio(
	ctx context.Context,
	settings domain.Settings,
	snap boardSnapshot,
	in ReleasesInput,
) (*sdkmcp.CallToolResult, ReleasesOutput, error) {
	query := strings.ToLower(strings.TrimSpace(in.Query))
	excludedFilter := buildWorkspaceFilter(settings.ExcludedReleaseWorkspaces)

	backlogCol, readyCol := resolvePlanningColumns(snap.board.Columns)
	reviewCols := resolveReviewColumnIDs(snap.board.Columns)
	activeCols := make(map[string]domain.Column, len(snap.board.Columns))
	for _, c := range snap.board.Columns {
		if !c.MarksDone && c.ID != backlogCol.ID {
			activeCols[c.ID] = c
		}
	}

	attByCardID := buildAttentionMap(snap.attention)
	liveRunByCard := buildLiveRunMap(snap.liveRuns)
	now := time.Now()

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
		item := buildInProgressRelease(snap.board, full, snap.cards[i], col, readyCol, reviewCols, attByCardID, liveRunByCard, now)
		if item.WorkspacePath != "" {
			activePaths[item.WorkspacePath] = struct{}{}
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
		if len(excludedFilter) > 0 && matchesWorkspaceFilter(excludedFilter, ws.Name, canon) {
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
		if repo.Untagged || repo.NonSemverTag {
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
		Mode:       "portfolio",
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

type workbenchTarget struct {
	key        string
	name       string
	path       string
	activeFull *domain.Card
	activeSum  *domain.CardSummary
}

func (s *Server) handleReleasesWorkbench(
	ctx context.Context,
	settings domain.Settings,
	snap boardSnapshot,
	in ReleasesInput,
	reqWorkspaces []string,
	reqCardIDs []string,
) (*sdkmcp.CallToolResult, ReleasesOutput, error) {
	backlogCol, readyCol := resolvePlanningColumns(snap.board.Columns)
	reviewCols := resolveReviewColumnIDs(snap.board.Columns)
	colByID := make(map[string]domain.Column, len(snap.board.Columns))
	activeCols := make(map[string]domain.Column, len(snap.board.Columns))
	for _, c := range snap.board.Columns {
		colByID[c.ID] = c
		if !c.MarksDone && c.ID != backlogCol.ID {
			activeCols[c.ID] = c
		}
	}

	attByCardID := buildAttentionMap(snap.attention)
	liveRunByCard := buildLiveRunMap(snap.liveRuns)
	now := time.Now()

	// Index cards and active release cards.
	cardIdxByID := make(map[string]int, len(snap.fullCards))
	activeReleaseByPath := make(map[string]int)
	activeReleaseByName := make(map[string]int)
	for i, full := range snap.fullCards {
		cardIdxByID[full.ID] = i
		if !domain.HasTag(full.Tags, "release") {
			continue
		}
		if _, ok := activeCols[full.Column]; !ok {
			continue
		}
		if full.Environment != nil && strings.TrimSpace(full.Environment.Path) != "" {
			canon := canonicalReleasePath(full.Environment.Path)
			if _, exists := activeReleaseByPath[canon]; !exists {
				activeReleaseByPath[canon] = i
			}
			base := strings.ToLower(filepath.Base(canon))
			if _, exists := activeReleaseByName[base]; !exists {
				activeReleaseByName[base] = i
			}
		}
		for _, tag := range full.Tags {
			lower := strings.ToLower(strings.TrimSpace(tag))
			if strings.HasPrefix(lower, "project:") {
				proj := strings.TrimPrefix(lower, "project:")
				if proj != "" {
					if _, exists := activeReleaseByName[proj]; !exists {
						activeReleaseByName[proj] = i
					}
				}
			}
		}
	}

	// Index discovered workspaces.
	wsByPath := make(map[string]domain.DiscoveredWorkspace, len(snap.workspaces))
	wsByName := make(map[string]domain.DiscoveredWorkspace, len(snap.workspaces))
	for _, ws := range snap.workspaces {
		canon := canonicalReleasePath(ws.Path)
		norm := domain.DiscoveredWorkspace{Name: ws.Name, Path: canon}
		wsByPath[strings.ToLower(canon)] = norm
		wsByName[strings.ToLower(strings.TrimSpace(ws.Name))] = norm
		wsByName[strings.ToLower(filepath.Base(canon))] = norm
	}

	targets := make([]workbenchTarget, 0, len(reqCardIDs)+len(reqWorkspaces))
	seenKeys := make(map[string]struct{})

	addTarget := func(t workbenchTarget) {
		key := strings.ToLower(t.key)
		if _, dup := seenKeys[key]; dup {
			return
		}
		seenKeys[key] = struct{}{}
		targets = append(targets, t)
	}

	for _, rawID := range reqCardIDs {
		idx, ok := cardIdxByID[rawID]
		if !ok {
			return mcpui.ErrorResult("Card %q was not found on the active board.", rawID), ReleasesOutput{}, nil
		}
		full := snap.fullCards[idx]
		sum := snap.cards[idx]
		var wsPath, wsName string
		if full.Environment != nil && strings.TrimSpace(full.Environment.Path) != "" {
			wsPath = canonicalReleasePath(full.Environment.Path)
			wsName = filepath.Base(wsPath)
			if disc, found := wsByPath[strings.ToLower(wsPath)]; found {
				wsName = disc.Name
			}
		} else {
			wsName = projectNameFromTags(full.Tags)
			if wsName != "" {
				if disc, found := wsByName[strings.ToLower(wsName)]; found {
					wsPath = disc.Path
					wsName = disc.Name
				}
			}
		}
		if wsName == "" {
			wsName = full.Title
		}
		key := wsPath
		if key == "" {
			key = full.ID
		}
		fullCopy := full
		sumCopy := sum
		addTarget(workbenchTarget{
			key:        key,
			name:       wsName,
			path:       wsPath,
			activeFull: &fullCopy,
			activeSum:  &sumCopy,
		})
	}

	for _, rawWS := range reqWorkspaces {
		lower := strings.ToLower(rawWS)
		canon := canonicalReleasePath(rawWS)
		var wsName, wsPath string
		if disc, ok := wsByName[lower]; ok {
			wsName = disc.Name
			wsPath = disc.Path
		} else if canon != "" {
			if disc, ok := wsByPath[strings.ToLower(canon)]; ok {
				wsName = disc.Name
				wsPath = disc.Path
			}
		}

		var activeFull *domain.Card
		var activeSum *domain.CardSummary
		if wsPath != "" {
			if idx, ok := activeReleaseByPath[wsPath]; ok {
				fc := snap.fullCards[idx]
				sc := snap.cards[idx]
				activeFull = &fc
				activeSum = &sc
			}
		}
		if activeFull == nil {
			if idx, ok := activeReleaseByName[lower]; ok {
				fc := snap.fullCards[idx]
				sc := snap.cards[idx]
				activeFull = &fc
				activeSum = &sc
				if wsPath == "" && fc.Environment != nil && strings.TrimSpace(fc.Environment.Path) != "" {
					wsPath = canonicalReleasePath(fc.Environment.Path)
					wsName = filepath.Base(wsPath)
				}
			}
		}

		if wsPath == "" && activeFull == nil {
			// Check if rawWS is an existing local directory path confined to board.WorkspaceRoots.
			if canon != "" && domain.IsWorkspaceAllowed(canon, snap.board.WorkspaceRoots) {
				if info, statErr := os.Stat(canon); statErr == nil && info.IsDir() {
					wsPath = canon
					wsName = filepath.Base(canon)
				}
			}
		}
		if wsPath == "" && activeFull == nil {
			return mcpui.ErrorResult("Workspace %q was not found among discovered workspaces or active release cards.", rawWS), ReleasesOutput{}, nil
		}
		if wsName == "" {
			if wsPath != "" {
				wsName = filepath.Base(wsPath)
			} else {
				wsName = rawWS
			}
		}
		key := wsPath
		if key == "" && activeFull != nil {
			key = activeFull.ID
		}
		addTarget(workbenchTarget{
			key:        key,
			name:       wsName,
			path:       wsPath,
			activeFull: activeFull,
			activeSum:  activeSum,
		})
	}

	// Inspect Git status for all workbench targets with workspace paths.
	wsToInspect := make([]domain.DiscoveredWorkspace, 0, len(targets))
	inspectIdx := make([]int, 0, len(targets))
	for i, t := range targets {
		if t.path != "" {
			wsToInspect = append(wsToInspect, domain.DiscoveredWorkspace{Name: t.name, Path: t.path})
			inspectIdx = append(inspectIdx, i)
		}
	}
	gitResults := inspectReleaseWorkspaces(ctx, wsToInspect, true)
	repoByTarget := make(map[int]ReleaseRepo, len(inspectIdx))
	for i, res := range gitResults {
		if res.ok {
			repoByTarget[inspectIdx[i]] = res.repo
		}
	}

	items := make([]ReleaseWorkbenchItem, 0, len(targets))
	for i, t := range targets {
		repo := repoByTarget[i]

		var activeCard *InProgressRelease
		if t.activeFull != nil && t.activeSum != nil {
			col := colByID[t.activeFull.Column]
			if col.ID == "" {
				col = domain.Column{ID: t.activeFull.Column, Label: t.activeFull.Column}
			}
			ip := buildInProgressRelease(snap.board, *t.activeFull, *t.activeSum, col, readyCol, reviewCols, attByCardID, liveRunByCard, now)
			activeCard = &ip
		}

		patchVer := computeWorkbenchVersion(repo.LatestTag, "patch", repo.Untagged || repo.NonSemverTag)
		minorVer := computeWorkbenchVersion(repo.LatestTag, "minor", repo.Untagged || repo.NonSemverTag)
		majorVer := computeWorkbenchVersion(repo.LatestTag, "major", repo.Untagged || repo.NonSemverTag)

		suggestedBump := repo.SuggestedBump
		if suggestedBump == "" {
			if repo.Untagged || repo.NonSemverTag {
				suggestedBump = "minor"
			} else {
				suggestedBump = "patch"
			}
		}
		suggestedVer := repo.SuggestedVersion
		if suggestedVer == "" {
			suggestedVer = computeWorkbenchVersion(repo.LatestTag, suggestedBump, repo.Untagged || repo.NonSemverTag)
		}
		targetVer := suggestedVer
		if activeCard != nil && activeCard.TargetVersion != "" {
			targetVer = activeCard.TargetVersion
		}

		composing := gatherComposingCards(snap.fullCards, colByID, backlogCol.ID, t.name, t.path, t.activeFull)
		checklist := buildReleaseChecklist(t.path, repo.DirtyCount, composing, t.activeFull, activeCard)

		items = append(items, ReleaseWorkbenchItem{
			Key:              t.key,
			Name:             t.name,
			Path:             t.path,
			LatestTag:        repo.LatestTag,
			Untagged:         repo.Untagged || repo.LatestTag == "",
			AheadCount:       repo.AheadCount,
			DirtyCount:       repo.DirtyCount,
			SuggestedBump:    suggestedBump,
			SuggestedVersion: suggestedVer,
			PatchVersion:     patchVer,
			MinorVersion:     minorVer,
			MajorVersion:     majorVer,
			TargetVersion:    targetVer,
			ActiveCard:       activeCard,
			ComposingCards:   composing,
			Checklist:        checklist,
		})
	}

	title := strings.TrimSpace(in.Title)
	if title == "" {
		if len(items) == 1 {
			title = items[0].Name + " Release"
		} else {
			title = "Release Wave"
		}
	}

	out := ReleasesOutput{
		Surface:    "releases",
		Mode:       "workbench",
		Title:      title,
		Prompt:     strings.TrimSpace(in.Prompt),
		Settings:   settings,
		Workbench:  items,
		Pending:    []ReleaseRepo{},
		InProgress: []InProgressRelease{},
		Released:   []ReleaseRepo{},
		Revision:   snap.board.Revision,
	}

	return mcpui.StructuredResult(formatReleasesText(out), out)
}

func buildAttentionMap(items []AttentionItem) map[string]AttentionItem {
	out := make(map[string]AttentionItem, len(items))
	for _, item := range items {
		if item.CardID != "" && (item.Kind == "approval" || item.Kind == "escalated") {
			out[item.CardID] = item
		}
	}
	return out
}

func buildLiveRunMap(runs []domain.LiveRun) map[string]domain.LiveRun {
	out := make(map[string]domain.LiveRun, len(runs))
	for _, r := range runs {
		if r.CardID != "" {
			out[r.CardID] = r
		}
	}
	return out
}

func classifyReleaseStage(full domain.Card, col domain.Column, readyCol domain.Column, reviewCols map[string]struct{}) (string, bool) {
	if full.Escalated {
		return "escalated", true
	}
	if col.Mode == domain.ColumnModeAutomatic {
		return "execute", false
	}
	if _, ok := reviewCols[col.ID]; ok {
		return "approval", true
	}
	if col.ID == readyCol.ID {
		return "ready", true
	}
	return "ready", true
}

func collectCardMediaNames(c domain.Card) []string {
	seenBlob := make(map[string]struct{})
	seenName := make(map[string]struct{})
	names := make([]string, 0, len(c.Media))
	add := func(m domain.MediaRef) {
		if m.BlobID != "" {
			if _, ok := seenBlob[m.BlobID]; ok {
				return
			}
			seenBlob[m.BlobID] = struct{}{}
		}
		name := strings.TrimSpace(m.FileName)
		if name == "" {
			return
		}
		lower := strings.ToLower(name)
		if _, ok := seenName[lower]; ok {
			return
		}
		seenName[lower] = struct{}{}
		names = append(names, name)
	}
	for _, m := range c.Media {
		add(m)
	}
	for _, ev := range c.Events {
		for _, m := range ev.Media {
			add(m)
		}
	}
	return names
}

func cardHasVisualProof(c domain.Card) bool {
	isVisual := func(m domain.MediaRef) bool {
		if m.Kind == domain.MediaVideo || m.Kind == domain.MediaImage {
			return true
		}
		lower := strings.ToLower(strings.TrimSpace(m.FileName))
		for _, ext := range []string{".mp4", ".webm", ".mov", ".png", ".jpg", ".jpeg", ".gif", ".webp"} {
			if strings.HasSuffix(lower, ext) {
				return true
			}
		}
		return false
	}
	for _, m := range c.Media {
		if isVisual(m) {
			return true
		}
	}
	for _, ev := range c.Events {
		for _, m := range ev.Media {
			if isVisual(m) {
				return true
			}
		}
	}
	return false
}

func cardHasReleaseNotes(c *domain.Card) bool {
	if c == nil {
		return false
	}
	for _, ev := range c.Events {
		if ev.Kind == "comment" || ev.Kind == "moved" {
			lower := strings.ToLower(ev.Body)
			if strings.Contains(lower, "release notes") || strings.Contains(lower, "changelog") || strings.Contains(lower, "## ") {
				return true
			}
		}
	}
	return false
}

func buildInProgressRelease(
	board domain.Board,
	full domain.Card,
	sum domain.CardSummary,
	col domain.Column,
	readyCol domain.Column,
	reviewCols map[string]struct{},
	attByCardID map[string]AttentionItem,
	liveRunByCard map[string]domain.LiveRun,
	now time.Time,
) InProgressRelease {
	var wsName, wsPath string
	if full.Environment != nil && strings.TrimSpace(full.Environment.Path) != "" {
		wsPath = canonicalReleasePath(full.Environment.Path)
		wsName = filepath.Base(wsPath)
	}
	stage, needsAction := classifyReleaseStage(full, col, readyCol, reviewCols)
	lr, hasLive := liveRunByCard[full.ID]
	isRunning := hasLive || full.ActiveRun.IsActive(now)
	att, hasAtt := attByCardID[full.ID]

	var summary string
	switch stage {
	case "approval", "escalated":
		summary = extractReviewSummary(board, full, col.Label, att, hasAtt)
	case "execute":
		if isRunning && strings.TrimSpace(lr.LastMessage) != "" {
			summary = cleanReviewSummary(lr.LastMessage)
		} else if isRunning {
			summary = fmt.Sprintf("Running in %s.", col.Label)
		} else if len(sum.BlockedBy) > 0 {
			summary = fmt.Sprintf("Blocked by %s.", strings.Join(sum.BlockedBy, ", "))
		} else {
			summary = fmt.Sprintf("Queued in %s.", col.Label)
		}
	default:
		if len(sum.BlockedBy) > 0 {
			summary = fmt.Sprintf("Blocked by %s.", strings.Join(sum.BlockedBy, ", "))
		} else if tldr := extractCardTLDR(full.Description); tldr != "" {
			summary = truncateRunes(tldr, maxReviewSummaryRunes)
		} else {
			summary = fmt.Sprintf("Staged in %s.", col.Label)
		}
	}

	mediaNames := collectCardMediaNames(full)

	return InProgressRelease{
		CardID:        full.ID,
		Title:         full.Title,
		WorkspaceName: wsName,
		WorkspacePath: wsPath,
		TargetVersion: extractTargetVersion(full.Title, full.Description),
		ColumnID:      col.ID,
		ColumnLabel:   col.Label,
		Stage:         stage,
		Escalated:     full.Escalated,
		IsRunning:     isRunning,
		NeedsAction:   needsAction,
		Summary:       summary,
		MediaCount:    sum.MediaCount,
		MediaNames:    mediaNames,
		BlockedBy:     sum.BlockedBy,
	}
}

func gatherComposingCards(
	fullCards []domain.Card,
	colByID map[string]domain.Column,
	backlogColID string,
	wsName string,
	wsPath string,
	activeFull *domain.Card,
) []ReleaseComposingCard {
	dependsOnSet := make(map[string]struct{})
	activeID := ""
	if activeFull != nil {
		activeID = activeFull.ID
		for _, dep := range activeFull.DependsOn {
			dependsOnSet[dep] = struct{}{}
		}
	}
	hasExplicitDeps := len(dependsOnSet) > 0
	projTag := ""
	if strings.TrimSpace(wsName) != "" {
		projTag = "project:" + strings.ToLower(strings.TrimSpace(wsName))
	}

	openCards := make([]ReleaseComposingCard, 0)
	doneCards := make([]ReleaseComposingCard, 0)
	for _, full := range fullCards {
		if full.Archived || full.ID == activeID {
			continue
		}
		_, isDep := dependsOnSet[full.ID]
		if !isDep {
			if full.Column == backlogColID || domain.HasTag(full.Tags, "release") {
				continue
			}
			matched := false
			if wsPath != "" && full.Environment != nil && strings.TrimSpace(full.Environment.Path) != "" {
				if canonicalReleasePath(full.Environment.Path) == wsPath {
					matched = true
				}
			}
			if !matched && projTag != "" && domain.HasTag(full.Tags, projTag) {
				matched = true
			}
			if !matched {
				continue
			}
		}

		col := colByID[full.Column]
		colLabel := col.Label
		if colLabel == "" {
			colLabel = full.Column
		}
		selected := true
		if hasExplicitDeps {
			selected = isDep
		}
		entry := ReleaseComposingCard{
			CardID:      full.ID,
			Title:       full.Title,
			ColumnID:    full.Column,
			ColumnLabel: colLabel,
			Done:        col.MarksDone,
			Selected:    selected,
		}
		if col.MarksDone {
			doneCards = append(doneCards, entry)
		} else {
			openCards = append(openCards, entry)
		}
	}

	out := make([]ReleaseComposingCard, 0, len(openCards)+len(doneCards))
	out = append(out, openCards...)
	out = append(out, doneCards...)
	return out
}

func buildReleaseChecklist(
	wsPath string,
	dirtyCount int,
	composing []ReleaseComposingCard,
	activeFull *domain.Card,
	activeCard *InProgressRelease,
) ReleaseChecklist {
	total := 0
	done := 0
	for _, c := range composing {
		if !c.Selected {
			continue
		}
		total++
		if c.Done {
			done++
		}
	}
	if total == 0 && len(composing) > 0 {
		for _, c := range composing {
			total++
			if c.Done {
				done++
			}
		}
	}
	open := total - done

	hasChangelog := false
	if wsPath != "" {
		if info, err := os.Stat(filepath.Join(wsPath, "CHANGELOG.md")); err == nil && !info.IsDir() {
			hasChangelog = true
		}
	}
	hasReleaseNotes := hasChangelog || cardHasReleaseNotes(activeFull)

	var attachments []string
	hasVisualProof := false
	if activeCard != nil {
		attachments = activeCard.MediaNames
	}
	if activeFull != nil {
		hasVisualProof = cardHasVisualProof(*activeFull)
	}

	missing := 0
	if dirtyCount > 0 {
		missing++
	}
	if open > 0 {
		missing++
	}
	if !hasReleaseNotes {
		missing++
	}
	if activeFull != nil && !hasVisualProof {
		missing++
	}

	return ReleaseChecklist{
		WorkingTreeClean: dirtyCount == 0,
		DirtyCount:       dirtyCount,
		TotalCards:       total,
		DoneCards:        done,
		OpenCards:        open,
		HasChangelog:     hasChangelog,
		HasReleaseNotes:  hasReleaseNotes,
		Attachments:      attachments,
		HasVisualProof:   hasVisualProof,
		MissingCount:     missing,
	}
}

func collectNonEmptyStrings(single string, list []string) []string {
	out := make([]string, 0, len(list)+1)
	if trimmed := strings.TrimSpace(single); trimmed != "" {
		out = append(out, trimmed)
	}
	for _, item := range list {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			if !slices.Contains(out, trimmed) {
				out = append(out, trimmed)
			}
		}
	}
	return out
}

func projectNameFromTags(tags []string) string {
	for _, tag := range tags {
		trimmed := strings.TrimSpace(tag)
		if len(trimmed) > len("project:") && strings.EqualFold(trimmed[:len("project:")], "project:") {
			return strings.TrimSpace(trimmed[len("project:"):])
		}
	}
	return ""
}

func computeWorkbenchVersion(latestTag, bump string, untagged bool) string {
	if untagged || strings.TrimSpace(latestTag) == "" {
		switch bump {
		case "major":
			return "v1.0.0"
		case "minor":
			return "v0.1.0"
		default:
			return "v0.0.1"
		}
	}
	return nextSemverTag(latestTag, bump)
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

	// Check latest reachable tag before git status so excluded untagged/non-semver repos exit early.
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

	// Filter out non-semver tags (such as gceu26 or workshop-...) by default unless includeUntagged is true.
	if !semverTagRE.MatchString(repo.LatestTag) {
		if !includeUntagged {
			return ReleaseRepo{}, false
		}
		repo.NonSemverTag = true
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

	if repo.NonSemverTag {
		if repo.AheadCount > 0 {
			if logOut, err := runGit(ctx, ws.Path, "log", "--format=%s", "-n", strconv.Itoa(maxReleaseHighlights), "--end-of-options", revRange); err == nil {
				repo.Highlights = parseCommitHighlights(logOut, maxReleaseHighlights)
			} else if ctx.Err() != nil {
				return ReleaseRepo{}, false
			}
		}
		repo.SuggestedBump = "minor"
		repo.SuggestedVersion = "v0.1.0"
		return repo, true
	}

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
		if _, ok := filter[strings.ToLower(filepath.Base(path))]; ok {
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
		strings.Contains(strings.ToLower(item.ColumnLabel), query) ||
		strings.Contains(strings.ToLower(item.Summary), query)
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
		if strings.Contains(lower, "breaking change") || breakingCommitRE.MatchString(lower) {
			return "major"
		}
	}
	for _, s := range subjects {
		lower := strings.ToLower(strings.TrimSpace(s))
		if strings.HasPrefix(lower, "feat:") || strings.HasPrefix(lower, "feat(") {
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
	switch bump {
	case "major":
		return fmt.Sprintf("%s%d.0.0", prefix, major+1)
	case "minor":
		return fmt.Sprintf("%s%d.%d.0", prefix, major, minor+1)
	default:
		return fmt.Sprintf("%s%d.%d.%d", prefix, major, minor, patch+1)
	}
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
	if out.Mode == "workbench" {
		fmt.Fprintf(&b, "%s (%d %s).\n", out.Title, len(out.Workbench), pluralizeWord(len(out.Workbench), "project", "projects"))
		if out.Prompt != "" {
			fmt.Fprintf(&b, "%s\n", out.Prompt)
		}
		for _, item := range out.Workbench {
			tag := item.LatestTag
			if item.Untagged || tag == "" {
				tag = "untagged"
			}
			tree := "clean"
			if item.DirtyCount > 0 {
				tree = fmt.Sprintf("%d dirty", item.DirtyCount)
			}
			fmt.Fprintf(&b, "\n- %s (%s -> %s, %d unreleased, %s", item.Name, tag, item.TargetVersion, item.AheadCount, tree)
			if item.ActiveCard != nil {
				fmt.Fprintf(&b, ", %s [%s]", item.ActiveCard.CardID, item.ActiveCard.ColumnLabel)
			}
			if item.Checklist.TotalCards > 0 {
				fmt.Fprintf(&b, ", %d/%d cards done", item.Checklist.DoneCards, item.Checklist.TotalCards)
			}
			b.WriteString(")\n")
		}
		b.WriteString("\nWaiting for the user to review and send a release plan in the inline widget.")
		return b.String()
	}

	fmt.Fprintf(&b, "%s: %d in progress, %d pending, %d released.\n",
		out.Title, len(out.InProgress), len(out.Pending), len(out.Released))
	if out.Prompt != "" {
		fmt.Fprintf(&b, "%s\n", out.Prompt)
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

func pluralizeWord(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}
