// SPDX-License-Identifier: Apache-2.0

package mcp_test

import (
	"strings"
	"testing"

	"github.com/danicat/tabby/internal/domain"
	tabbymcp "github.com/danicat/tabby/internal/mcp"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestTabbyPlanDefaultsTLDRAndValidation(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	// Seed cards across Backlog, Ready, and Approval with realistic descriptions.
	_, c1 := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":      "create",
		"title":       "Build inline planner",
		"description": "## Goal\nRestore a **compact** inline planning mini-app with `Ready`, `Refine`, and `Discuss` triage.\n\n## Scope\n- Keep height compact",
		"column":      "backlog",
		"tags":        []string{"project:tabby", "feature"},
	})
	_, c2 := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":      "create",
		"title":       "Add standing contacts",
		"description": "Enable persistent Antigravity chat pairing beside Tabby.",
		"column":      "ready",
		"tags":        []string{"project:tabby"},
		"approved":    true,
	})
	_, c3 := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create",
		"title":  "Review release notes",
		"column": "approval",
		"tags":   []string{"docs"},
	})

	// 1. Zero-arg call defaults to first two manual non-done columns (Backlog + Ready)
	// and extracts clean plain-English TL;DR lines.
	res, out := callToolJSON[tabbymcp.PlanOutput](t, sess, "tabby_plan", map[string]any{})
	if res.IsError {
		t.Fatalf("tabby_plan {} returned error: %+v", res)
	}
	if out.Surface != "plan" {
		t.Fatalf("Surface = %q, want plan", out.Surface)
	}
	if out.Title != "Sprint Plan" {
		t.Fatalf("Title = %q, want Sprint Plan", out.Title)
	}
	if len(out.Cards) != 2 || out.TotalMatching != 2 {
		t.Fatalf("got %d cards (total %d), want 2", len(out.Cards), out.TotalMatching)
	}
	if !strings.Contains(out.Cards[0].TLDR, "Restore a compact inline planning mini-app") {
		t.Fatalf("unexpected TLDR for c1: %q", out.Cards[0].TLDR)
	}
	if strings.Contains(out.Cards[0].TLDR, "**") || strings.Contains(out.Cards[0].TLDR, "`") {
		t.Fatalf("TLDR should strip raw markdown markers, got %q", out.Cards[0].TLDR)
	}
	if out.Cards[1].TLDR != "Enable persistent Antigravity chat pairing beside Tabby." {
		t.Fatalf("unexpected TLDR for c2: %q", out.Cards[1].TLDR)
	}

	var sb strings.Builder
	for _, content := range res.Content {
		if tc, ok := content.(*sdkmcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	if !strings.Contains(sb.String(), c1.Card.ID) || !strings.Contains(sb.String(), c2.Card.ID) {
		t.Fatalf("expected card IDs in text summary, got:\n%s", sb.String())
	}

	// 2. Explicit card_ids preserve order and filter recommended_* to visible IDs.
	_, curated := callToolJSON[tabbymcp.PlanOutput](t, sess, "tabby_plan", map[string]any{
		"title":               "Release Triage",
		"prompt":              "Pick which cards to mark Ready, Refine, or Discuss.",
		"card_ids":            []string{c3.Card.ID, c1.Card.ID},
		"recommended_ready":   []string{c1.Card.ID, c2.Card.ID},
		"recommended_discuss": []string{c3.Card.ID, c3.Card.ID},
	})
	if curated.Title != "Release Triage" || curated.Prompt != "Pick which cards to mark Ready, Refine, or Discuss." {
		t.Fatalf("unexpected title/prompt: %+v", curated)
	}
	if len(curated.Cards) != 2 || curated.Cards[0].ID != c3.Card.ID || curated.Cards[1].ID != c1.Card.ID {
		t.Fatalf("card_ids order not preserved: %+v", curated.Cards)
	}
	if len(curated.RecommendedReady) != 1 || curated.RecommendedReady[0] != c1.Card.ID {
		t.Fatalf("RecommendedReady = %v, want [%s]", curated.RecommendedReady, c1.Card.ID)
	}
	if len(curated.RecommendedDiscuss) != 1 || curated.RecommendedDiscuss[0] != c3.Card.ID {
		t.Fatalf("RecommendedDiscuss = %v, want [%s]", curated.RecommendedDiscuss, c3.Card.ID)
	}

	// 3. Tag + limit filtering reports total_matching accurately.
	_, limited := callToolJSON[tabbymcp.PlanOutput](t, sess, "tabby_plan", map[string]any{
		"tag":   "project:tabby",
		"limit": 1,
	})
	if len(limited.Cards) != 1 || limited.TotalMatching != 2 {
		t.Fatalf("limit filtering got %d of %d, want 1 of 2", len(limited.Cards), limited.TotalMatching)
	}

	// 4. Fail-fast validation on unknown columns, unknown card_ids, and negative limits.
	for name, args := range map[string]map[string]any{
		"unknown_source_col": {"columns": []string{"does_not_exist"}},
		"unknown_card_id":    {"card_ids": []string{"T-9999"}},
		"negative_limit":     {"limit": -1},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := callToolJSON[tabbymcp.PlanOutput](t, sess, "tabby_plan", args)
			if !r.IsError {
				t.Fatalf("expected error for %s, got success", name)
			}
		})
	}

	// 5. Custom pipeline with zero hardcoded column IDs works cleanly on an empty board.
	h2 := newTestHarness(t)
	sess2 := connectClient(t, h2.srv, true, nil)
	rUnlock, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess2, "tabby_config", map[string]any{
		"action": "update",
		"locked": false,
	})
	if rUnlock.IsError {
		t.Fatalf("unlock custom board failed: %+v", rUnlock)
	}
	rCols, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess2, "tabby_config", map[string]any{
		"action": "update",
		"columns": []domain.Column{
			{ID: "inbox", Label: "Inbox", Mode: domain.ColumnModeManual},
			{ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic},
			{ID: "shipped", Label: "Shipped", Mode: domain.ColumnModeManual, MarksDone: true},
		},
	})
	if rCols.IsError {
		t.Fatalf("replace custom columns failed: %+v", rCols)
	}
	rCustom, customOut := callToolJSON[tabbymcp.PlanOutput](t, sess2, "tabby_plan", map[string]any{})
	if rCustom.IsError || len(customOut.Columns) != 3 {
		t.Fatalf("custom board plan failed: err=%v cols=%+v", rCustom.IsError, customOut.Columns)
	}
	if customOut.BacklogColumnID != "inbox" || customOut.ReadyColumnID != "inbox" {
		t.Fatalf("custom planning columns = (%q, %q), want (inbox, inbox) without targeting automatic column", customOut.BacklogColumnID, customOut.ReadyColumnID)
	}
}
