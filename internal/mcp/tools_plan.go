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
	snap, err := s.loadBoardSnapshot(ctx)
	if err != nil {
		return toolErr[PlanOutput](err)
	}

	colByID := make(map[string]domain.Column, len(snap.board.Columns))
	counts := make(map[string]int, len(snap.board.Columns))
	for _, c := range snap.board.Columns {
		colByID[c.ID] = c
	}
	for _, c := range snap.cards {
		counts[c.Column]++
	}

	colSummaries := make([]PlanColumnSummary, len(snap.board.Columns))
	for i, c := range snap.board.Columns {
		colSummaries[i] = PlanColumnSummary{
			ID:               c.ID,
			Label:            c.Label,
			Mode:             c.Mode,
			Count:            counts[c.ID],
			RequiresApproval: c.RequiresApproval,
			MarksDone:        c.MarksDone,
		}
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

	// Resolve candidate cards with extracted TL;DR summaries.
	tagFilter := strings.TrimSpace(in.Tag)
	queryFilter := strings.ToLower(strings.TrimSpace(in.Query))

	var matched []PlanCard
	if len(in.CardIDs) > 0 {
		sumByID := make(map[string]domain.CardSummary, len(snap.cards))
		fullByID := make(map[string]domain.Card, len(snap.fullCards))
		for i, sum := range snap.cards {
			sumByID[sum.ID] = sum
			fullByID[sum.ID] = snap.fullCards[i]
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
			sum, ok := sumByID[id]
			if !ok {
				return mcpui.ErrorResult("Card %q was not found on the active board.", id), PlanOutput{}, nil
			}
			full := fullByID[id]
			if (tagFilter != "" && !domain.HasTag(full.Tags, tagFilter)) || !cardMatchesQuery(full, queryFilter) {
				continue
			}
			seen[id] = struct{}{}
			matched = append(matched, PlanCard{
				CardSummary: sum,
				TLDR:        extractCardTLDR(full.Description),
			})
		}
	} else {
		matched = make([]PlanCard, 0, len(snap.cards))
		for i, full := range snap.fullCards {
			if len(sourceColSet) > 0 {
				if _, ok := sourceColSet[full.Column]; !ok {
					continue
				}
			}
			if (tagFilter != "" && !domain.HasTag(full.Tags, tagFilter)) || !cardMatchesQuery(full, queryFilter) {
				continue
			}
			matched = append(matched, PlanCard{
				CardSummary: snap.cards[i],
				TLDR:        extractCardTLDR(full.Description),
			})
		}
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
		Columns:            colSummaries,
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
	var nonDone []domain.Column
	for _, c := range cols {
		if !c.MarksDone {
			nonDone = append(nonDone, c)
		}
	}
	if len(nonDone) >= 2 {
		return nonDone[0], nonDone[1]
	}
	if len(cols) >= 2 {
		return cols[0], cols[1]
	}
	if len(cols) == 1 {
		return cols[0], cols[0]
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

	// Try to collect prose right under a Goal / Summary / Context heading first.
	if goal := extractSectionProse(lines, "goal", "summary", "tl;dr", "tldr", "overview"); goal != "" {
		return truncateRunes(goal, maxPlanTLDRRunes)
	}
	// Otherwise fall back to the first non-heading, non-fence prose paragraph.
	if first := extractFirstProse(lines); first != "" {
		return truncateRunes(first, maxPlanTLDRRunes)
	}
	return ""
}

func extractSectionProse(lines []string, headings ...string) string {
	inSection := false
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
			if inSection && len(parts) > 0 {
				break
			}
			h := strings.ToLower(strings.TrimSpace(strings.TrimLeft(trimmed, "#")))
			inSection = false
			for _, want := range headings {
				if h == want || strings.HasPrefix(h, want+":") {
					inSection = true
					break
				}
			}
			continue
		}
		if !inSection {
			continue
		}
		if trimmed == "" {
			if len(parts) > 0 {
				break
			}
			continue
		}
		cleaned := cleanMarkdownInline(trimmed)
		if cleaned != "" {
			parts = append(parts, cleaned)
			if utf8.RuneCountInString(strings.Join(parts, " ")) >= maxPlanTLDRRunes {
				break
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

func extractFirstProse(lines []string) string {
	inFence := false
	var parts []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if inFence || strings.HasPrefix(trimmed, "#") || trimmed == "---" || trimmed == "***" {
			if len(parts) > 0 {
				break
			}
			continue
		}
		if trimmed == "" {
			if len(parts) > 0 {
				break
			}
			continue
		}
		cleaned := cleanMarkdownInline(trimmed)
		if cleaned != "" {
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
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	cut := string(runes[:maxRunes-1])
	if sp := strings.LastIndexByte(cut, ' '); sp > maxRunes/2 {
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
