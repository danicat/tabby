// SPDX-License-Identifier: Apache-2.0

package mcp_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/danicat/tabby/internal/domain"
	tabbymcp "github.com/danicat/tabby/internal/mcp"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestTabbyReviewDefaultsSummariesFiltersAndValidation(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	// Non-decision cards: Backlog, Ready, active Execute, Done.
	_, cBacklog := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create",
		"title":  "Backlog idea",
		"column": "backlog",
	})
	_, _ = callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":   "create",
		"title":    "Ready item",
		"column":   "ready",
		"approved": true,
	})
	_, _ = callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create",
		"title":  "Completed item",
		"column": "done",
	})

	// 1. Card moved into Approval by automated QA with verdict summary, diffstat, and attachment.
	cApprove, err := h.repo.CreateCard(t.Context(), domain.CreateCard{
		Title:  "Ship inline review mini-app",
		Column: "qa",
		Tags:   []string{"project:tabby", "feature"},
	})
	if err != nil {
		t.Fatalf("CreateCard approval: %v", err)
	}
	_, err = h.repo.MoveCards(t.Context(), domain.MoveCards{
		CardIDs:  []string{cApprove.ID},
		ToColumn: "approval",
		Author:   domain.AuthorAgent,
		Reason:   "QA passed: **all 42 tests** and `golangci-lint` are green.",
		RunURI:   "tabby://runs/run-qa-1",
		FactStrip: &domain.FactStrip{
			HeadSHA:  "abc1234",
			DiffStat: " 5 files changed, 210 insertions(+), 12 deletions(-)",
		},
	})
	if err != nil {
		t.Fatalf("MoveCards approval: %v", err)
	}
	resNote, _ := callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":      cApprove.ID,
		"body":         "Attached QA report",
		"media_name":   "qa-report.txt",
		"media_base64": base64.StdEncoding.EncodeToString([]byte("all green")),
	})
	if resNote.IsError {
		t.Fatalf("tabby_note attachment failed: %+v", resNote)
	}

	// 2. Escalated card in Execute.
	cEscalated, err := h.repo.CreateCard(t.Context(), domain.CreateCard{
		Title:  "Fix flaky deploy hook",
		Column: "in_progress",
		Tags:   []string{"project:tabby", "bug"},
	})
	if err != nil {
		t.Fatalf("CreateCard escalated: %v", err)
	}
	_, err = h.repo.AppendEvent(t.Context(), cEscalated.ID, domain.Event{
		Author:  domain.AuthorAgent,
		Kind:    "escalated",
		FromCol: "in_progress",
		Body:    "Reached max retries after staging auth expired.",
	})
	if err != nil {
		t.Fatalf("AppendEvent escalated: %v", err)
	}

	// 3. Card placed directly in Approval without an automated run (e.g., paired review).
	_, cManualApproval := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":      "create",
		"title":       "Sign off release notes",
		"description": "## Summary\nFinal release notes for v0.9 ready for review.",
		"column":      "approval",
		"tags":        []string{"docs"},
	})

	// Zero-arg tabby_review loads all 3 decision cards and skips Backlog/Ready/Done.
	res, out := callToolJSON[tabbymcp.ReviewOutput](t, sess, "tabby_review", map[string]any{})
	if res.IsError {
		t.Fatalf("tabby_review {} returned error: %+v", res)
	}
	if out.Surface != "review" {
		t.Fatalf("Surface = %q, want review", out.Surface)
	}
	if out.Title != "Pending Decisions" {
		t.Fatalf("Title = %q, want Pending Decisions", out.Title)
	}
	if len(out.Cards) != 3 || out.TotalMatching != 3 {
		t.Fatalf("got %d cards (total %d), want 3: %+v", len(out.Cards), out.TotalMatching, out.Cards)
	}

	byID := make(map[string]tabbymcp.ReviewCard, len(out.Cards))
	for _, c := range out.Cards {
		byID[c.ID] = c
	}
	gotApp, ok := byID[cApprove.ID]
	if !ok {
		t.Fatalf("missing approval card %s in %+v", cApprove.ID, out.Cards)
	}
	if gotApp.AttentionKind != "approval" || gotApp.ColumnLabel != "Approval" {
		t.Fatalf("approval card metadata = (%q, %q), want (approval, Approval)", gotApp.AttentionKind, gotApp.ColumnLabel)
	}
	if !strings.Contains(gotApp.Summary, "QA passed: all 42 tests and golangci-lint are green.") {
		t.Fatalf("unexpected approval summary: %q", gotApp.Summary)
	}
	if strings.Contains(gotApp.Summary, "**") || strings.Contains(gotApp.Summary, "`") {
		t.Fatalf("summary should strip raw markdown markers, got %q", gotApp.Summary)
	}
	if gotApp.DiffStat != "5 files changed, 210 insertions(+), 12 deletions(-)" {
		t.Fatalf("unexpected diff_stat: %q", gotApp.DiffStat)
	}
	if gotApp.MediaCount != 1 {
		t.Fatalf("expected media_count=1, got %d", gotApp.MediaCount)
	}

	gotEsc, ok := byID[cEscalated.ID]
	if !ok {
		t.Fatalf("missing escalated card %s in %+v", cEscalated.ID, out.Cards)
	}
	if gotEsc.AttentionKind != "escalated" || gotEsc.ColumnLabel != "Execute" {
		t.Fatalf("escalated card metadata = (%q, %q), want (escalated, Execute)", gotEsc.AttentionKind, gotEsc.ColumnLabel)
	}
	if !strings.Contains(gotEsc.Summary, "Reached max retries after staging auth expired.") {
		t.Fatalf("unexpected escalated summary: %q", gotEsc.Summary)
	}

	gotMan, ok := byID[cManualApproval.Card.ID]
	if !ok {
		t.Fatalf("missing manual approval card %s in %+v", cManualApproval.Card.ID, out.Cards)
	}
	if gotMan.AttentionKind != "approval" || !strings.Contains(gotMan.Summary, "Final release notes for v0.9") {
		t.Fatalf("unexpected manual approval card: %+v", gotMan)
	}

	var sb strings.Builder
	for _, content := range res.Content {
		if tc, ok := content.(*sdkmcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	if !strings.Contains(sb.String(), cApprove.ID) || !strings.Contains(sb.String(), cEscalated.ID) {
		t.Fatalf("expected decision card IDs in text summary, got:\n%s", sb.String())
	}

	// Tag, query, prompt, and limit filters.
	_, filtered := callToolJSON[tabbymcp.ReviewOutput](t, sess, "tabby_review", map[string]any{
		"title":  "Release Signoff",
		"prompt": "Approve or reject pending Tabby changes.",
		"tag":    "project:tabby",
		"limit":  1,
	})
	if filtered.Title != "Release Signoff" || filtered.Prompt != "Approve or reject pending Tabby changes." {
		t.Fatalf("unexpected title/prompt: %+v", filtered)
	}
	if len(filtered.Cards) != 1 || filtered.TotalMatching != 2 {
		t.Fatalf("tag+limit filtering got %d of %d, want 1 of 2", len(filtered.Cards), filtered.TotalMatching)
	}

	_, queried := callToolJSON[tabbymcp.ReviewOutput](t, sess, "tabby_review", map[string]any{
		"query": "flaky deploy",
	})
	if len(queried.Cards) != 1 || queried.Cards[0].ID != cEscalated.ID {
		t.Fatalf("query filter got %+v, want [%s]", queried.Cards, cEscalated.ID)
	}

	// Explicit card_ids preserve order and allow reviewing any active card.
	_, explicit := callToolJSON[tabbymcp.ReviewOutput](t, sess, "tabby_review", map[string]any{
		"card_ids": []string{cEscalated.ID, cBacklog.Card.ID, cEscalated.ID},
	})
	if len(explicit.Cards) != 2 || explicit.Cards[0].ID != cEscalated.ID || explicit.Cards[1].ID != cBacklog.Card.ID {
		t.Fatalf("explicit card_ids order not preserved: %+v", explicit.Cards)
	}

	// Fail-fast validation on unknown card_id and negative limit.
	for name, args := range map[string]map[string]any{
		"unknown_card_id": {"card_ids": []string{"T-9999"}},
		"negative_limit":  {"limit": -1},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := callToolJSON[tabbymcp.ReviewOutput](t, sess, "tabby_review", args)
			if !r.IsError {
				t.Fatalf("expected error for %s, got success", name)
			}
		})
	}
}

func TestTabbyReviewCustomPipelineColumns(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	_, err := h.repo.SaveBoard(t.Context(), domain.Board{
		Columns: []domain.Column{
			{ID: "intake", Label: "Intake", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
			{ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay},
			{ID: "signoff", Label: "Signoff", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
			{ID: "shipped", Label: "Shipped", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
		},
	})
	if err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}

	_, _ = h.repo.CreateCard(t.Context(), domain.CreateCard{Title: "Intake draft", Column: "intake"})
	cSignoff, _ := h.repo.CreateCard(t.Context(), domain.CreateCard{Title: "Ready for signoff", Column: "signoff"})
	_, _ = h.repo.CreateCard(t.Context(), domain.CreateCard{Title: "Already shipped", Column: "shipped"})

	res, out := callToolJSON[tabbymcp.ReviewOutput](t, sess, "tabby_review", map[string]any{})
	if res.IsError {
		t.Fatalf("custom board review failed: %+v", res)
	}
	if len(out.Cards) != 1 || out.Cards[0].ID != cSignoff.ID || out.Cards[0].ColumnLabel != "Signoff" {
		t.Fatalf("custom board review cards = %+v, want [%s in Signoff]", out.Cards, cSignoff.ID)
	}
}
