// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/danicat/mcp-app-kit/mcpui"
	"github.com/danicat/tabby/internal/domain"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultPlanCardLimit = 30
	maxPlanCardLimit     = 60
	maxPlanTLDRRunes     = 140
)

func (s *Server) handlePlan(ctx context.Context, _ *sdkmcp.CallToolRequest, in PlanInput) (*sdkmcp.CallToolResult, PlanOutput, error) {
	if in.Limit < 0 {
		return mcpui.ErrorResult("limit must be non-negative."), PlanOutput{}, nil
	}
	settings, err := s.repo.GetSettings(ctx)
	if err != nil {
		return toolErr[PlanOutput](err)
	}
	if !settings.IsMiniAppEnabled(domain.MiniAppPlan) {
		return mcpui.ErrorResult("Inline planning mini-app is disabled in Tabby Settings. Present the sprint plan in plain-English Markdown instead."), PlanOutput{}, nil
	}
	snap, err := s.loadBoardSnapshot(ctx)
	if err != nil {
		return toolErr[PlanOutput](err)
	}

	colByID := make(map[string]domain.Column, len(snap.board.Columns))
	for _, c := range snap.board.Columns {
		colByID[c.ID] = c
	}

	// Validate explicit source columns when provided.
	sourceColSet := make(map[string]struct{})
	sourceCols := make([]string, 0, len(in.Columns))
	for _, raw := range in.Columns {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := colByID[id]; !ok {
			return mcpui.ErrorResult("Unknown source column %q.", id), PlanOutput{}, nil
		}
		if _, dup := sourceColSet[id]; !dup {
			sourceColSet[id] = struct{}{}
			sourceCols = append(sourceCols, id)
		}
	}

	// Resolve default source columns when neither card_ids nor columns were passed.
	if len(in.CardIDs) == 0 && len(sourceCols) == 0 {
		for _, c := range snap.board.Columns {
			if c.Mode == domain.ColumnModeManual && !c.MarksDone {
				sourceCols = append(sourceCols, c.ID)
				sourceColSet[c.ID] = struct{}{}
				if len(sourceCols) == 2 {
					break
				}
			}
		}
		if len(sourceCols) == 0 {
			for _, c := range snap.board.Columns {
				if !c.MarksDone {
					sourceCols = append(sourceCols, c.ID)
					sourceColSet[c.ID] = struct{}{}
					if len(sourceCols) == 2 {
						break
					}
				}
			}
		}
	}

	// Resolve candidate card indices first, then apply shared filters and TL;DR extraction once.
	var candidateIdx []int
	if len(in.CardIDs) > 0 {
		idxByID := make(map[string]int, len(snap.cards))
		for i, sum := range snap.cards {
			idxByID[sum.ID] = i
		}
		seen := make(map[string]struct{}, len(in.CardIDs))
		for _, rawID := range in.CardIDs {
			id := strings.TrimSpace(rawID)
			if id == "" {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			idx, ok := idxByID[id]
			if !ok {
				return mcpui.ErrorResult("Card %q was not found on the active board.", id), PlanOutput{}, nil
			}
			seen[id] = struct{}{}
			candidateIdx = append(candidateIdx, idx)
		}
	} else {
		candidateIdx = make([]int, 0, len(snap.fullCards))
		for i, full := range snap.fullCards {
			if len(sourceColSet) > 0 {
				if _, ok := sourceColSet[full.Column]; !ok {
					continue
				}
			}
			candidateIdx = append(candidateIdx, i)
		}
	}

	tagFilter := strings.TrimSpace(in.Tag)
	queryFilter := strings.ToLower(strings.TrimSpace(in.Query))
	matched := make([]PlanCard, 0, len(candidateIdx))
	for _, idx := range candidateIdx {
		full := snap.fullCards[idx]
		if (tagFilter != "" && !domain.HasTag(full.Tags, tagFilter)) || !cardMatchesQuery(full, queryFilter) {
			continue
		}
		matched = append(matched, PlanCard{
			CardSummary: snap.cards[idx],
			TLDR:        extractCardTLDR(full.Description),
		})
	}

	limit := in.Limit
	if limit <= 0 {
		limit = defaultPlanCardLimit
	}
	if limit > maxPlanCardLimit {
		limit = maxPlanCardLimit
	}
	totalMatching := len(matched)
	visible := matched
	if len(visible) > limit {
		visible = visible[:limit]
	}

	visibleIDs := make(map[string]struct{}, len(visible))
	for _, c := range visible {
		visibleIDs[c.ID] = struct{}{}
	}
	recReady := filterVisibleIDs(in.RecommendedReady, visibleIDs)
	recDiscuss := filterVisibleIDs(in.RecommendedDiscuss, visibleIDs)

	// Resolve the two planning columns dynamically (zero hardcoded column names).
	backlogCol, readyCol := resolvePlanningColumns(snap.board.Columns)

	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = "Sprint Plan"
	}

	out := PlanOutput{
		Surface:            "plan",
		Title:              title,
		Prompt:             strings.TrimSpace(in.Prompt),
		Settings:           settings,
		BacklogColumnID:    backlogCol.ID,
		BacklogColumnLabel: backlogCol.Label,
		ReadyColumnID:      readyCol.ID,
		ReadyColumnLabel:   readyCol.Label,
		Cards:              visible,
		TotalMatching:      totalMatching,
		RecommendedReady:   recReady,
		RecommendedDiscuss: recDiscuss,
		Revision:           snap.board.Revision,
	}

	return mcpui.StructuredResult(formatPlanText(out, colByID), out)
}

func resolvePlanningColumns(cols []domain.Column) (backlog, ready domain.Column) {
	var manual []domain.Column
	for _, c := range cols {
		if c.Mode == domain.ColumnModeManual && !c.MarksDone {
			manual = append(manual, c)
		}
	}
	if len(manual) >= 2 {
		return manual[0], manual[1]
	}
	// Never target an automatic column as the planning "Ready" destination.
	if len(manual) == 1 {
		return manual[0], manual[0]
	}
	return domain.Column{ID: "backlog", Label: "Backlog"}, domain.Column{ID: "ready", Label: "Ready"}
}

func filterVisibleIDs(raw []string, visible map[string]struct{}) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		id := strings.TrimSpace(item)
		if _, ok := visible[id]; !ok {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// extractCardTLDR pulls a concise plain-English one-liner from a card's Markdown
// description, preferring the "## Goal" / "## Summary" section when present.
func extractCardTLDR(desc string) string {
	raw := strings.ReplaceAll(desc, "\r\n", "\n")
	lines := strings.Split(raw, "\n")

	if goal := extractProse(lines, "goal", "summary", "tl;dr", "tldr", "overview"); goal != "" {
		return truncateRunes(goal, maxPlanTLDRRunes)
	}
	if first := extractProse(lines); first != "" {
		return truncateRunes(first, maxPlanTLDRRunes)
	}
	return ""
}

// extractProse returns the first prose paragraph under any of headings, or the
// first non-heading prose paragraph in lines when headings is empty.
func extractProse(lines []string, headings ...string) string {
	inSection := len(headings) == 0
	inFence := false
	var parts []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			if len(parts) > 0 {
				break
			}
			if len(headings) > 0 {
				h := strings.ToLower(strings.TrimSpace(strings.TrimLeft(trimmed, "#")))
				inSection = false
				for _, want := range headings {
					if h == want || strings.HasPrefix(h, want+":") {
						inSection = true
						break
					}
				}
			}
			continue
		}
		if !inSection {
			continue
		}
		if trimmed == "" || (len(headings) == 0 && (trimmed == "---" || trimmed == "***")) {
			if len(parts) > 0 {
				break
			}
			continue
		}
		if cleaned := cleanMarkdownInline(trimmed); cleaned != "" {
			parts = append(parts, cleaned)
			if utf8.RuneCountInString(strings.Join(parts, " ")) >= maxPlanTLDRRunes {
				break
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

func cleanMarkdownInline(s string) string {
	// Strip leading list markers or task checkboxes.
	s = strings.TrimSpace(s)
	for _, pfx := range []string{"- [ ] ", "- [x] ", "- [X] ", "* [ ] ", "* [x] ", "- ", "* ", "> "} {
		if strings.HasPrefix(s, pfx) {
			s = strings.TrimSpace(strings.TrimPrefix(s, pfx))
			break
		}
	}
	// Strip simple emphasis/backtick markers while keeping text readable.
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = strings.ReplaceAll(s, "`", "")
	return strings.Join(strings.Fields(s), " ")
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	runes := []rune(s)
	cut := string(runes[:maxRunes-1])
	if sp := strings.LastIndexByte(cut, ' '); sp > 0 && utf8.RuneCountInString(cut[:sp]) > maxRunes/2 {
		cut = cut[:sp]
	}
	return strings.TrimRight(cut, " .,;:") + "…"
}

func formatPlanText(out PlanOutput, colByID map[string]domain.Column) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%d of %d matching card(s) included).\n", out.Title, len(out.Cards), out.TotalMatching)
	if out.Prompt != "" {
		fmt.Fprintf(&b, "%s\n", out.Prompt)
	}
	if len(out.Cards) == 0 {
		b.WriteString("No matching cards found.\n")
		return b.String()
	}
	for _, c := range out.Cards {
		colLabel := c.Column
		if col, ok := colByID[c.Column]; ok {
			colLabel = col.Label
		}
		fmt.Fprintf(&b, "- %s [%s] %s", c.ID, colLabel, c.Title)
		if c.TLDR != "" {
			fmt.Fprintf(&b, " — %s", c.TLDR)
		}
		b.WriteByte('\n')
	}
	b.WriteString("Waiting for the user to organize Backlog, Ready, and Discuss in the inline planner.")
	return b.String()
}
