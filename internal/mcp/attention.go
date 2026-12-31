// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/danicat/mcp-app-kit/mcpui"
	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type boardSnapshot struct {
	board         domain.Board
	fullCards     []domain.Card
	cards         []domain.CardSummary
	archivedCount int
	workspaces    []domain.DiscoveredWorkspace
	workflows     []domain.Workflow
	tags          []domain.TagDef
	prompts       []domain.Prompt
	attention     []AttentionItem
	liveRuns      []domain.LiveRun
	mediaCounts   map[string]int
}

func (s *Server) loadBoardSnapshot(ctx context.Context) (boardSnapshot, error) {
	b, err := s.repo.GetBoard(ctx)
	if err != nil {
		return boardSnapshot{}, err
	}
	return s.loadBoardDetails(ctx, b)
}

func (s *Server) loadBoardDetails(ctx context.Context, b domain.Board) (boardSnapshot, error) {
	fullCards, err := s.repo.ListFullCards(ctx)
	if err != nil {
		return boardSnapshot{}, err
	}
	if fullCards == nil {
		fullCards = []domain.Card{}
	}
	summaries := make([]domain.CardSummary, len(fullCards))
	mediaCounts := make(map[string]int, len(fullCards))
	for i, c := range fullCards {
		sum := cardSummary(c)
		summaries[i] = sum
		mediaCounts[c.ID] = sum.MediaCount
	}
	workspaces, err := s.repo.DiscoverWorkspaces(ctx)
	if err != nil {
		return boardSnapshot{}, err
	}
	if workspaces == nil {
		workspaces = []domain.DiscoveredWorkspace{}
	}
	workflows, err := s.repo.ListWorkflows(ctx)
	if err != nil {
		return boardSnapshot{}, err
	}
	if workflows == nil {
		workflows = []domain.Workflow{}
	}
	tags, err := s.repo.ListTags(ctx)
	if err != nil {
		return boardSnapshot{}, err
	}
	if tags == nil {
		tags = []domain.TagDef{}
	}
	prompts, err := s.repo.ListPrompts(ctx)
	if err != nil {
		return boardSnapshot{}, err
	}
	if prompts == nil {
		prompts = []domain.Prompt{}
	}
	archivedCards, err := s.repo.ListArchivedFullCards(ctx)
	if err != nil {
		return boardSnapshot{}, err
	}
	return boardSnapshot{
		board:         b,
		fullCards:     fullCards,
		cards:         summaries,
		archivedCount: len(archivedCards),
		workspaces:    workspaces,
		workflows:     workflows,
		tags:          tags,
		prompts:       prompts,
		attention:     computeAttention(b, fullCards),
		liveRuns:      s.liveRuns(),
		mediaCounts:   mediaCounts,
	}, nil
}

func (s *Server) liveRuns() []domain.LiveRun {
	if s.orch == nil {
		return []domain.LiveRun{}
	}
	runs := s.orch.LiveRuns()
	if runs == nil {
		return []domain.LiveRun{}
	}
	return runs
}

func countCardMedia(c domain.Card) int {
	seen := make(map[string]struct{}, len(c.Media))
	for _, m := range c.Media {
		if m.BlobID != "" {
			seen[m.BlobID] = struct{}{}
		}
	}
	for _, ev := range c.Events {
		for _, m := range ev.Media {
			if m.BlobID != "" {
				seen[m.BlobID] = struct{}{}
			}
		}
	}
	return len(seen)
}

func cardSummary(c domain.Card) domain.CardSummary {
	sum := c.Summary()
	sum.MediaCount = countCardMedia(c)
	return sum
}

// computeAttention derives actionable items generically from column modes,
// states, fact strips, and card events without assuming any column names.
func computeAttention(board domain.Board, cards []domain.Card) []AttentionItem {
	items := []AttentionItem{}

	for _, col := range board.Columns {
		if col.Mode != domain.ColumnModeAutomatic || col.State != domain.ColumnStatePaused {
			continue
		}
		detail := "Automatic column is paused. Fix any environment issue and resume when ready."
		ts := board.UpdatedAt
		var latestPaused domain.Event
		var latestActiveAfterPause time.Time
		for _, c := range cards {
			for _, ev := range c.Events {
				switch ev.Kind {
				case "column_paused":
					if ev.FromCol == col.ID && ev.Timestamp.After(latestPaused.Timestamp) {
						latestPaused = ev
					}
				case "column_resumed":
					if (ev.FromCol == col.ID || ev.ToCol == col.ID) && ev.Timestamp.After(latestActiveAfterPause) {
						latestActiveAfterPause = ev.Timestamp
					}
				case "claimed":
					if ev.ToCol == col.ID && ev.Timestamp.After(latestActiveAfterPause) {
						latestActiveAfterPause = ev.Timestamp
					}
				}
			}
		}
		if !latestPaused.Timestamp.IsZero() && !latestActiveAfterPause.After(latestPaused.Timestamp) {
			if strings.TrimSpace(latestPaused.Body) != "" {
				detail = strings.TrimSpace(latestPaused.Body)
			}
			ts = latestPaused.Timestamp
		}
		items = append(items, AttentionItem{
			Kind:      "paused_column",
			ColumnID:  col.ID,
			Title:     col.Label + " is paused",
			Detail:    detail,
			UpdatedAt: ts,
		})
	}

	for _, c := range cards {
		col := board.FindColumn(c.Column)
		colIdx := board.ColumnIndex(c.Column)

		if c.Escalated {
			_, reason, ts := domain.CardStageStatus(c, c.Column)
			if reason == "" {
				reason = "Automated stage escalated this card for human review."
			}
			if ts.IsZero() {
				ts = c.UpdatedAt
			}
			var retryToID, retryToLabel string
			if target := domain.EscalatedRetryTarget(board, c); target != nil {
				retryToID = target.ID
				retryToLabel = target.Label
			}
			items = append(items, AttentionItem{
				Kind:               "escalated",
				CardID:             c.ID,
				ColumnID:           c.Column,
				RetryToColumnID:    retryToID,
				RetryToColumnLabel: retryToLabel,
				Title:              c.Title,
				Detail:             reason,
				UpdatedAt:          ts,
			})
			continue
		}

		if col != nil && col.Mode == domain.ColumnModeManual && colIdx > 0 && !col.MarksDone {
			if hasRecentAutomationMoveInto(board, c, c.Column) {
				summary := latestAutomationSummary(board, c, c.Column)
				diffShort := ""
				if c.FactStrip != nil {
					diffShort = summarizeDiffStat(c.FactStrip.DiffStat)
				}
				detail := summary
				if detail == "" {
					detail = fmt.Sprintf("Waiting for manual review in %s.", col.Label)
				}
				items = append(items, AttentionItem{
					Kind:      "approval",
					CardID:    c.ID,
					ColumnID:  c.Column,
					Title:     c.Title,
					Detail:    detail,
					DiffStat:  diffShort,
					UpdatedAt: c.UpdatedAt,
				})
			}
		}
	}

	return items
}

func latestAutomationSummary(board domain.Board, c domain.Card, colID string) string {
	for _, ev := range slices.Backward(c.Events) {
		if ev.Kind == "moved" && ev.ToCol == colID && isAutomationMoveEvent(board, ev) {
			return strings.TrimSpace(ev.Body)
		}
		if ev.Kind == "bounced" && ev.ToCol == colID {
			return ""
		}
	}
	return ""
}

var diffStatSummaryRe = regexp.MustCompile(`\d+\s+files?\s+changed(?:,\s+\d+\s+insertions?\(\+\))?(?:,\s+\d+\s+deletions?\(-\))?`)

// summarizeDiffStat extracts only the final git diffstat summary line (such as
// "28 files changed, 1331 insertions(+), 123 deletions(-)") so focus cards never
// dump multi-line ASCII file lists into human decision banners.
func summarizeDiffStat(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if matches := diffStatSummaryRe.FindAllString(trimmed, -1); len(matches) > 0 {
		return matches[len(matches)-1]
	}
	if len(trimmed) > 120 {
		return trimmed[:117] + "..."
	}
	return trimmed
}

func isAutomationMoveEvent(board domain.Board, ev domain.Event) bool {
	if ev.Author != domain.AuthorAgent {
		return false
	}
	fromCol := board.FindColumn(ev.FromCol)
	if fromCol == nil || fromCol.Mode != domain.ColumnModeAutomatic {
		return false
	}
	return strings.TrimSpace(ev.RunURI) != "" || ev.FactStrip != nil
}

func hasRecentAutomationMoveInto(board domain.Board, c domain.Card, colID string) bool {
	for _, ev := range slices.Backward(c.Events) {
		switch ev.Kind {
		case "moved":
			if ev.ToCol == colID {
				return isAutomationMoveEvent(board, ev)
			}
		case "bounced", "created":
			if ev.ToCol == colID {
				return false
			}
		}
	}
	return false
}

func slicePage[T any](items []T, offset, limit int) []T {
	if offset < 0 {
		offset = 0
	}
	if offset >= len(items) {
		return []T{}
	}
	end := len(items)
	if limit > 0 && limit < end-offset {
		end = offset + limit
	}
	return items[offset:end]
}

func parseAuthor(raw domain.Author, fallback domain.Author) (domain.Author, error) {
	trimmed := domain.Author(strings.ToLower(strings.TrimSpace(string(raw))))
	if trimmed == "" {
		return fallback, nil
	}
	if !domain.IsValidAuthor(trimmed) {
		return "", fmt.Errorf("%w: invalid author %q (use human or agent)", store.ErrInvalidInput, raw)
	}
	return trimmed, nil
}

func toolErr[Out any](err error) (*sdkmcp.CallToolResult, Out, error) {
	var zero Out
	switch {
	case errors.Is(err, store.ErrRevisionConflict):
		return mcpui.ErrorResult("Revision conflict: %v. Refresh the card or board to get the latest revision and retry.", err), zero, nil
	case errors.Is(err, store.ErrApprovalRequired):
		return mcpui.ErrorResult("Approval required: %v. Ask the human to confirm and re-run with approved: true.", err), zero, nil
	case errors.Is(err, store.ErrLeaseActive):
		return mcpui.ErrorResult("Card has an active automated run (%v). Stop the run or override the active lease to change it.", err), zero, nil
	case errors.Is(err, store.ErrNotFound):
		return mcpui.ErrorResult("Not found: %v.", err), zero, nil
	case errors.Is(err, store.ErrAlreadyExists):
		return mcpui.ErrorResult("Already exists: %v.", err), zero, nil
	case errors.Is(err, store.ErrInvalidInput):
		return mcpui.ErrorResult("Invalid input: %v.", err), zero, nil
	default:
		return mcpui.ErrorResult("Operation failed: %v.", err), zero, nil
	}
}
