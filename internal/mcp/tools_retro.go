// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/danicat/mcp-app-kit/mcpui"
	"github.com/danicat/tabby/internal/domain"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultRetroScanLimit = 30
	maxRetroScanLimit     = 100
	maxRetroSummaryRunes  = 160
)

func (s *Server) handleRetro(ctx context.Context, _ *sdkmcp.CallToolRequest, in RetroInput) (*sdkmcp.CallToolResult, RetroOutput, error) {
	if in.Limit < 0 {
		return mcpui.ErrorResult("limit must be non-negative."), RetroOutput{}, nil
	}
	settings, err := s.repo.GetSettings(ctx)
	if err != nil {
		return toolErr[RetroOutput](err)
	}
	if !settings.IsMiniAppEnabled(domain.MiniAppRetro) {
		return mcpui.ErrorResult("Inline retro mini-app is disabled in Tabby Settings. Present the retrospective as plain-English Markdown tables instead."), RetroOutput{}, nil
	}

	proposals, err := normalizeRetroProposals(in.Proposals)
	if err != nil {
		return mcpui.ErrorResult("%s", err.Error()), RetroOutput{}, nil
	}

	board, err := s.repo.GetBoard(ctx)
	if err != nil {
		return toolErr[RetroOutput](err)
	}
	activeCards, err := s.repo.ListFullCards(ctx)
	if err != nil {
		return toolErr[RetroOutput](err)
	}

	tagFilter := strings.TrimSpace(in.Tag)
	var candidates []domain.Card
	if len(in.CardIDs) > 0 {
		byID := make(map[string]domain.Card, len(activeCards))
		for _, c := range activeCards {
			byID[c.ID] = c
		}
		var archiveLoaded bool
		seen := make(map[string]struct{}, len(in.CardIDs))
		for _, rawID := range in.CardIDs {
			id := strings.ToUpper(strings.TrimSpace(rawID))
			if id == "" {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			c, ok := byID[id]
			if !ok && !archiveLoaded {
				archivedCards, archErr := s.repo.ListArchivedFullCards(ctx)
				if archErr != nil {
					return toolErr[RetroOutput](archErr)
				}
				archiveLoaded = true
				for _, ac := range archivedCards {
					if _, exists := byID[ac.ID]; !exists {
						byID[ac.ID] = ac
					}
				}
				c, ok = byID[id]
			}
			if !ok {
				return mcpui.ErrorResult("Card %q was not found on the board or in the archive.", rawID), RetroOutput{}, nil
			}
			seen[id] = struct{}{}
			if tagFilter != "" && !domain.HasTag(c.Tags, tagFilter) {
				continue
			}
			candidates = append(candidates, c)
		}
	} else {
		archivedCards, err := s.repo.ListArchivedFullCards(ctx)
		if err != nil {
			return toolErr[RetroOutput](err)
		}
		candidates = make([]domain.Card, 0, len(activeCards)+len(archivedCards))
		for _, c := range activeCards {
			if tagFilter != "" && !domain.HasTag(c.Tags, tagFilter) {
				continue
			}
			candidates = append(candidates, c)
		}
		for _, c := range archivedCards {
			if tagFilter != "" && !domain.HasTag(c.Tags, tagFilter) {
				continue
			}
			candidates = append(candidates, c)
		}
		sort.Slice(candidates, func(i, j int) bool {
			ti, tj := retroCardRecency(candidates[i]), retroCardRecency(candidates[j])
			if !ti.Equal(tj) {
				return ti.After(tj)
			}
			return candidates[i].ID > candidates[j].ID
		})
	}

	limit := in.Limit
	if limit <= 0 {
		limit = defaultRetroScanLimit
	}
	if limit > maxRetroScanLimit {
		limit = maxRetroScanLimit
	}
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}

	colByID := make(map[string]domain.Column, len(board.Columns))
	colIdx := make(map[string]int, len(board.Columns))
	qaCols := make(map[string]bool)
	for i, c := range board.Columns {
		colByID[c.ID] = c
		colIdx[c.ID] = i
		if isQAColumnMeta(c) {
			qaCols[c.ID] = true
		}
	}

	type rankedSignal struct {
		sig     RetroSignal
		recency time.Time
	}

	stats := RetroSignalStats{ScannedCards: len(candidates)}
	ranked := make([]rankedSignal, 0)
	for _, c := range candidates {
		sig, ok := computeRetroSignal(c, colByID, colIdx, qaCols)
		if !ok {
			continue
		}
		ranked = append(ranked, rankedSignal{sig: sig, recency: retroCardRecency(c)})
		stats.SignalCards++
		if sig.Bounces > 0 {
			stats.BouncedCards++
		}
		if sig.Escalations > 0 || sig.EnvErrors > 0 {
			stats.EscalatedCards++
		}
		if sig.ZeroMediaQAPass {
			stats.ZeroMediaQACards++
		}
	}

	sort.Slice(ranked, func(i, j int) bool {
		si, sj := retroSignalSeverity(ranked[i].sig), retroSignalSeverity(ranked[j].sig)
		if si != sj {
			return si > sj
		}
		if !ranked[i].recency.Equal(ranked[j].recency) {
			return ranked[i].recency.After(ranked[j].recency)
		}
		return ranked[i].sig.CardID > ranked[j].sig.CardID
	})

	signals := make([]RetroSignal, len(ranked))
	for i, r := range ranked {
		signals[i] = r.sig
	}

	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = "Board Retrospective"
	}

	out := RetroOutput{
		Surface:   "retro",
		Title:     title,
		Prompt:    strings.TrimSpace(in.Prompt),
		Settings:  settings,
		Stats:     stats,
		Signals:   signals,
		Proposals: proposals,
		Revision:  board.Revision,
	}
	return mcpui.StructuredResult(formatRetroText(out), out)
}

func normalizeRetroProposals(raw []RetroProposal) ([]RetroProposal, error) {
	if len(raw) == 0 {
		return []RetroProposal{}, nil
	}
	out := make([]RetroProposal, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for i, p := range raw {
		title := strings.TrimSpace(p.Title)
		if title == "" {
			return nil, fmt.Errorf("proposals[%d].title is required", i)
		}
		id := strings.TrimSpace(p.ID)
		if id == "" {
			id = fmt.Sprintf("P-%d", i+1)
		}
		if _, dup := seen[id]; dup {
			return nil, fmt.Errorf("duplicate proposal id %q", id)
		}
		seen[id] = struct{}{}
		out = append(out, RetroProposal{
			ID:              id,
			Title:           title,
			Target:          strings.TrimSpace(p.Target),
			EvidenceCardIDs: domain.NormalizeCardIDs(p.EvidenceCardIDs),
			Summary:         strings.TrimSpace(p.Summary),
		})
	}
	return out, nil
}

func retroCardRecency(c domain.Card) time.Time {
	t := c.UpdatedAt
	if c.ArchivedAt != nil && c.ArchivedAt.After(t) {
		t = *c.ArchivedAt
	}
	return t
}

func isQAColumnMeta(c domain.Column) bool {
	if strings.EqualFold(c.ID, "qa") || strings.EqualFold(c.Workflow, "qa") {
		return true
	}
	lbl := strings.ToLower(strings.TrimSpace(c.Label))
	return lbl == "qa" || strings.Contains(lbl, "quality")
}

func isQAColumnID(colID string, qaCols map[string]bool) bool {
	if qaCols[colID] {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(colID), "qa")
}

func computeRetroSignal(
	c domain.Card,
	colByID map[string]domain.Column,
	colIdx map[string]int,
	qaCols map[string]bool,
) (RetroSignal, bool) {
	bounces := c.Bounces
	histBounces := 0
	escalations := 0
	envErrors := 0
	passedQA := false
	var lastEscalationMsg, lastEnvErrMsg, lastBounceMsg string

	for _, ev := range c.Events {
		switch ev.Kind {
		case "bounced":
			if ev.Author == domain.AuthorAgent {
				histBounces++
				if msg := strings.TrimSpace(ev.Body); msg != "" {
					lastBounceMsg = msg
				}
			}
		case "rejected":
			if msg := strings.TrimSpace(ev.Body); msg != "" {
				lastBounceMsg = msg
			}
		case "escalated":
			escalations++
			if msg := strings.TrimSpace(ev.Body); msg != "" {
				lastEscalationMsg = msg
			}
		case "env_error":
			envErrors++
			if msg := strings.TrimSpace(ev.Body); msg != "" {
				lastEnvErrMsg = msg
			}
		case "moved":
			if isQAColumnID(ev.FromCol, qaCols) {
				fromI, okFrom := colIdx[ev.FromCol]
				toI, okTo := colIdx[ev.ToCol]
				if okFrom && okTo && toI > fromI {
					passedQA = true
				} else if !okFrom {
					if toCol, ok := colByID[ev.ToCol]; ok && toCol.MarksDone {
						passedQA = true
					}
				}
			}
		case "completed":
			if isQAColumnID(ev.FromCol, qaCols) {
				passedQA = true
			}
		}
	}
	if histBounces > bounces {
		bounces = histBounces
	}
	if c.Escalated && escalations == 0 {
		escalations = 1
	}

	mediaCount := len(collectCardMediaRefs(c))
	zeroMediaQA := passedQA && mediaCount == 0

	var reasons []string
	if bounces > 0 {
		reasons = append(reasons, "bounces")
	}
	if escalations > 0 {
		reasons = append(reasons, "escalation")
	}
	if envErrors > 0 {
		reasons = append(reasons, "env_error")
	}
	if zeroMediaQA {
		reasons = append(reasons, "zero_media_qa")
	}
	if len(reasons) == 0 {
		return RetroSignal{}, false
	}

	var summary string
	switch {
	case lastEnvErrMsg != "":
		summary = cleanMarkdownInline(lastEnvErrMsg)
	case lastEscalationMsg != "":
		summary = cleanMarkdownInline(lastEscalationMsg)
	case lastBounceMsg != "":
		summary = cleanMarkdownInline(lastBounceMsg)
	case zeroMediaQA:
		summary = "Passed QA with 0 media attachments."
	}
	if summary != "" {
		summary = truncateRunes(summary, maxRetroSummaryRunes)
	}

	colLabel := c.Column
	if col, ok := colByID[c.Column]; ok && strings.TrimSpace(col.Label) != "" {
		colLabel = col.Label
	}

	return RetroSignal{
		CardID:          c.ID,
		Title:           c.Title,
		Column:          c.Column,
		ColumnLabel:     colLabel,
		Archived:        c.Archived,
		Reasons:         reasons,
		Bounces:         bounces,
		Escalations:     escalations,
		EnvErrors:       envErrors,
		ZeroMediaQAPass: zeroMediaQA,
		Summary:         summary,
	}, true
}

func retroSignalSeverity(sig RetroSignal) int {
	score := len(sig.Reasons) * 10
	if sig.Escalations > 0 || sig.EnvErrors > 0 {
		score += 30
	}
	score += sig.Bounces * 5
	if sig.ZeroMediaQAPass {
		score += 3
	}
	return score
}

func formatRetroText(out RetroOutput) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (scanned %d card(s): %d with friction, %d bounced, %d escalated/env_error, %d zero-media QA pass; %d proposal(s)).\n",
		out.Title,
		out.Stats.ScannedCards,
		out.Stats.SignalCards,
		out.Stats.BouncedCards,
		out.Stats.EscalatedCards,
		out.Stats.ZeroMediaQACards,
		len(out.Proposals),
	)
	if out.Prompt != "" {
		fmt.Fprintf(&b, "%s\n", out.Prompt)
	}
	if len(out.Signals) > 0 {
		b.WriteString("\nSignals:\n")
		for _, sig := range out.Signals {
			fmt.Fprintf(&b, "- %s [%s] %s (%s)", sig.CardID, sig.ColumnLabel, sig.Title, strings.Join(sig.Reasons, ", "))
			if sig.Summary != "" {
				fmt.Fprintf(&b, " — %s", sig.Summary)
			}
			b.WriteByte('\n')
		}
	}
	if len(out.Proposals) > 0 {
		b.WriteString("\nProposals:\n")
		for _, p := range out.Proposals {
			if p.Target != "" {
				fmt.Fprintf(&b, "- %s [%s] %s", p.ID, p.Target, p.Title)
			} else {
				fmt.Fprintf(&b, "- %s %s", p.ID, p.Title)
			}
			if len(p.EvidenceCardIDs) > 0 {
				fmt.Fprintf(&b, " (evidence: %s)", strings.Join(p.EvidenceCardIDs, ", "))
			}
			b.WriteByte('\n')
		}
		b.WriteString("Waiting for the user to choose Apply, Discuss, or Skip in the inline retro widget.")
	} else {
		b.WriteString("No proposals supplied yet; inspect the friction signals and re-invoke tabby_retro with structured proposals.")
	}
	return capPlainText(strings.TrimRight(b.String(), "\n"), maxPlainTextBytes)
}
