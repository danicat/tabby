// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/danicat/mcp-app-kit/mcpui"
	"github.com/danicat/tabby/internal/domain"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultReviewCardLimit = 30
	maxReviewCardLimit     = 60
	maxReviewSummaryRunes  = 220
)

func (s *Server) handleReview(ctx context.Context, _ *sdkmcp.CallToolRequest, in ReviewInput) (*sdkmcp.CallToolResult, ReviewOutput, error) {
	if in.Limit < 0 {
		return mcpui.ErrorResult("limit must be non-negative."), ReviewOutput{}, nil
	}
	settings, err := s.repo.GetSettings(ctx)
	if err != nil {
		return toolErr[ReviewOutput](err)
	}
	snap, err := s.loadBoardSnapshot(ctx)
	if err != nil {
		return toolErr[ReviewOutput](err)
	}

	colByID := make(map[string]domain.Column, len(snap.board.Columns))
	for _, c := range snap.board.Columns {
		colByID[c.ID] = c
	}

	// Identify manual review columns generically: manual, non-done columns
	// positioned after at least one automatic column in the pipeline.
	reviewColSet := resolveReviewColumnIDs(snap.board.Columns)

	attByCardID := make(map[string]AttentionItem, len(snap.attention))
	for _, item := range snap.attention {
		if item.CardID != "" && (item.Kind == "approval" || item.Kind == "escalated") {
			attByCardID[item.CardID] = item
		}
	}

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
				return mcpui.ErrorResult("Card %q was not found on the active board.", id), ReviewOutput{}, nil
			}
			seen[id] = struct{}{}
			candidateIdx = append(candidateIdx, idx)
		}
	} else {
		candidateIdx = make([]int, 0, len(snap.fullCards))
		for i, full := range snap.fullCards {
			if full.Escalated {
				candidateIdx = append(candidateIdx, i)
				continue
			}
			if _, ok := attByCardID[full.ID]; ok {
				candidateIdx = append(candidateIdx, i)
				continue
			}
			if _, ok := reviewColSet[full.Column]; ok {
				candidateIdx = append(candidateIdx, i)
			}
		}
	}

	tagFilter := strings.TrimSpace(in.Tag)
	queryFilter := strings.ToLower(strings.TrimSpace(in.Query))
	matched := make([]ReviewCard, 0, len(candidateIdx))
	for _, idx := range candidateIdx {
		full := snap.fullCards[idx]
		if (tagFilter != "" && !domain.HasTag(full.Tags, tagFilter)) || !cardMatchesQuery(full, queryFilter) {
			continue
		}
		colLabel := full.Column
		if col, ok := colByID[full.Column]; ok && col.Label != "" {
			colLabel = col.Label
		}
		att, hasAtt := attByCardID[full.ID]
		kind := "approval"
		if full.Escalated || (hasAtt && att.Kind == "escalated") {
			kind = "escalated"
		}
		summary := extractReviewSummary(snap.board, full, colLabel, att, hasAtt)
		diffStat := ""
		if hasAtt && att.DiffStat != "" {
			diffStat = att.DiffStat
		} else if full.FactStrip != nil {
			diffStat = summarizeDiffStat(full.FactStrip.DiffStat)
		}
		matched = append(matched, ReviewCard{
			CardSummary:   snap.cards[idx],
			ColumnLabel:   colLabel,
			AttentionKind: kind,
			Summary:       summary,
			DiffStat:      diffStat,
		})
	}

	limit := in.Limit
	if limit <= 0 {
		limit = defaultReviewCardLimit
	}
	if limit > maxReviewCardLimit {
		limit = maxReviewCardLimit
	}
	totalMatching := len(matched)
	visible := matched
	if len(visible) > limit {
		visible = visible[:limit]
	}

	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = "Pending Decisions"
	}

	out := ReviewOutput{
		Surface:       "review",
		Title:         title,
		Prompt:        strings.TrimSpace(in.Prompt),
		Settings:      settings,
		Tags:          snap.tags,
		Cards:         visible,
		TotalMatching: totalMatching,
		Revision:      snap.board.Revision,
	}

	return mcpui.StructuredResult(formatReviewText(out), out)
}

func resolveReviewColumnIDs(cols []domain.Column) map[string]struct{} {
	out := make(map[string]struct{})
	seenAuto := false
	for _, c := range cols {
		if c.Mode == domain.ColumnModeAutomatic {
			seenAuto = true
			continue
		}
		if seenAuto && c.Mode == domain.ColumnModeManual && !c.MarksDone {
			out[c.ID] = struct{}{}
		}
	}
	return out
}

func extractReviewSummary(board domain.Board, c domain.Card, colLabel string, att AttentionItem, hasAtt bool) string {
	if hasAtt && strings.TrimSpace(att.Detail) != "" {
		return cleanReviewSummary(att.Detail)
	}
	if c.Escalated {
		if _, reason, _ := domain.CardStageStatus(c, c.Column); strings.TrimSpace(reason) != "" {
			return cleanReviewSummary(reason)
		}
		return "Automated stage escalated this card for human review."
	}
	if autoSum := latestAutomationSummary(board, c, c.Column); autoSum != "" {
		return cleanReviewSummary(autoSum)
	}
	for _, ev := range slices.Backward(c.Events) {
		if (ev.Kind == "moved" && ev.ToCol == c.Column) || ev.Kind == "comment" {
			if body := strings.TrimSpace(ev.Body); body != "" {
				return cleanReviewSummary(body)
			}
		}
	}
	if tldr := extractCardTLDR(c.Description); tldr != "" {
		return truncateRunes(tldr, maxReviewSummaryRunes)
	}
	return fmt.Sprintf("Waiting for manual review in %s.", colLabel)
}

func cleanReviewSummary(raw string) string {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		cleaned := cleanMarkdownInline(line)
		if cleaned != "" {
			parts = append(parts, cleaned)
		}
	}
	return truncateRunes(strings.Join(parts, " "), maxReviewSummaryRunes)
}

func formatReviewText(out ReviewOutput) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%d of %d pending decision card(s) included).\n", out.Title, len(out.Cards), out.TotalMatching)
	if out.Prompt != "" {
		fmt.Fprintf(&b, "%s\n", out.Prompt)
	}
	if len(out.Cards) == 0 {
		b.WriteString("No cards currently need a human decision.\n")
		return b.String()
	}
	for _, c := range out.Cards {
		badge := "Approval"
		if c.AttentionKind == "escalated" {
			badge = "Escalated"
		}
		fmt.Fprintf(&b, "- %s [%s · %s] %s", c.ID, badge, c.ColumnLabel, c.Title)
		if c.Summary != "" {
			fmt.Fprintf(&b, " — %s", c.Summary)
		}
		b.WriteByte('\n')
	}
	b.WriteString("Waiting for the user to choose Approve, Reject, Discuss, or Hold in the inline review card.")
	return b.String()
}
