// SPDX-License-Identifier: Apache-2.0

package mcp_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/danicat/tabby/internal/domain"
	tabbymcp "github.com/danicat/tabby/internal/mcp"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestTabbyRetroFrictionSignalsAndProposals(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)
	ctx := t.Context()

	// 1. Bounced card (active) with project:tabby tag.
	cBounce, err := h.repo.CreateCard(ctx, domain.CreateCard{
		Title:  "Flaky QA bounce",
		Column: "qa",
		Tags:   []string{"project:tabby", "feature"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.MoveCards(ctx, domain.MoveCards{
		CardIDs:  []string{cBounce.ID},
		ToColumn: "in_progress",
		Author:   domain.AuthorAgent,
		Reason:   "Missing unit test for pagination edge case",
		Approved: true,
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Escalated + env_error timeout card (active).
	cEsc, err := h.repo.CreateCard(ctx, domain.CreateCard{
		Title:  "Runner timeout card",
		Column: "in_progress",
		Tags:   []string{"project:tabby"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.AppendEvent(ctx, cEsc.ID, domain.Event{
		Author:  domain.AuthorAgent,
		Kind:    "env_error",
		FromCol: "in_progress",
		Body:    "Worker idle timeout after 300s waiting for npm install",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.AppendEvent(ctx, cEsc.ID, domain.Event{
		Author:  domain.AuthorAgent,
		Kind:    "escalated",
		FromCol: "in_progress",
		Body:    "Exceeded retry limit",
	}); err != nil {
		t.Fatal(err)
	}

	// 3. Zero-media QA-passed card (archived!) — must be detected across archive too.
	cZeroMedia, err := h.repo.CreateCard(ctx, domain.CreateCard{
		Title:  "UI polish without screenshot",
		Column: "qa",
		Tags:   []string{"project:tabby", "ui"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.MoveCards(ctx, domain.MoveCards{
		CardIDs:  []string{cZeroMedia.ID},
		ToColumn: "approval",
		Author:   domain.AuthorAgent,
		Reason:   "QA passed",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.ArchiveCard(ctx, cZeroMedia.ID, domain.ArchiveCompleted, "Shipped", domain.AuthorHuman); err != nil {
		t.Fatal(err)
	}

	// 4. Clean QA-passed card WITH media attachment — must NOT appear in Signals.
	cClean, err := h.repo.CreateCard(ctx, domain.CreateCard{
		Title:  "Clean QA pass with screenshot",
		Column: "qa",
		Tags:   []string{"project:tabby"},
	})
	if err != nil {
		t.Fatal(err)
	}
	blob, err := h.repo.PutBlob(ctx, "proof.png", bytes.NewReader([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.MoveCards(ctx, domain.MoveCards{
		CardIDs:  []string{cClean.ID},
		ToColumn: "approval",
		Author:   domain.AuthorAgent,
		Reason:   "QA passed with screenshot",
		Media:    []domain.MediaRef{blob},
	}); err != nil {
		t.Fatal(err)
	}

	// 5. Card with another tag (filtered out when tag="project:tabby").
	cOther, err := h.repo.CreateCard(ctx, domain.CreateCard{
		Title:  "Unrelated escalated card",
		Column: "in_progress",
		Tags:   []string{"project:other"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.AppendEvent(ctx, cOther.ID, domain.Event{
		Author:  domain.AuthorAgent,
		Kind:    "escalated",
		FromCol: "in_progress",
		Body:    "Other project issue",
	}); err != nil {
		t.Fatal(err)
	}

	// Call tabby_retro with tag filter and structured proposals.
	res, out := callToolJSON[tabbymcp.RetroOutput](t, sess, "tabby_retro", map[string]any{
		"title":  "Tabby v0.3.0 Retro",
		"prompt": "Review recent friction signals and mark each proposal Apply, Discuss, or Skip.",
		"tag":    "project:tabby",
		"proposals": []map[string]any{
			{
				"id":                "P-1",
				"title":             "Require screenshot proof on UI cards in QA",
				"target":            "Workflow: qa",
				"evidence_card_ids": []string{strings.ToLower(cZeroMedia.ID)},
				"summary":           "Reject UI cards that pass QA without visual media attached.",
			},
			{
				"title":             "Raise Execute idle timeout to 600s",
				"target":            "Column: in_progress",
				"evidence_card_ids": []string{cEsc.ID, cEsc.ID},
				"summary":           "Prevent false idle timeouts during clean npm installs.",
			},
		},
	})
	if res.IsError {
		t.Fatalf("tabby_retro returned error: %+v", res)
	}
	if out.Surface != "retro" {
		t.Fatalf("Surface = %q, want retro", out.Surface)
	}
	if out.Title != "Tabby v0.3.0 Retro" {
		t.Fatalf("Title = %q", out.Title)
	}
	if out.Stats.ScannedCards != 4 || out.Stats.SignalCards != 3 {
		t.Fatalf("unexpected stats: %+v", out.Stats)
	}
	if out.Stats.BouncedCards != 1 || out.Stats.EscalatedCards != 1 || out.Stats.ZeroMediaQACards != 1 {
		t.Fatalf("unexpected signal breakdown: %+v", out.Stats)
	}

	sigByID := make(map[string]tabbymcp.RetroSignal, len(out.Signals))
	for _, s := range out.Signals {
		sigByID[s.CardID] = s
	}
	if _, ok := sigByID[cClean.ID]; ok {
		t.Fatalf("clean card %s with media must not appear in signals", cClean.ID)
	}
	if _, ok := sigByID[cOther.ID]; ok {
		t.Fatalf("card %s outside tag filter must not appear in signals", cOther.ID)
	}

	sBounce, ok := sigByID[cBounce.ID]
	if !ok || sBounce.Bounces != 1 || !slices.Contains(sBounce.Reasons, "bounces") {
		t.Fatalf("unexpected bounce signal: %+v", sBounce)
	}
	sEsc, ok := sigByID[cEsc.ID]
	if !ok || sEsc.Escalations != 1 || sEsc.EnvErrors != 1 || !slices.Contains(sEsc.Reasons, "escalation") || !slices.Contains(sEsc.Reasons, "env_error") {
		t.Fatalf("unexpected escalation/env_error signal: %+v", sEsc)
	}
	sZero, ok := sigByID[cZeroMedia.ID]
	if !ok || !sZero.Archived || !sZero.ZeroMediaQAPass || !slices.Contains(sZero.Reasons, "zero_media_qa") {
		t.Fatalf("unexpected zero-media QA signal: %+v", sZero)
	}

	// Verify proposals normalization (auto-assigned ID + uppercased deduped evidence IDs).
	if len(out.Proposals) != 2 {
		t.Fatalf("expected 2 proposals, got %d", len(out.Proposals))
	}
	if out.Proposals[0].ID != "P-1" || !slices.Equal(out.Proposals[0].EvidenceCardIDs, []string{cZeroMedia.ID}) {
		t.Fatalf("unexpected proposal[0]: %+v", out.Proposals[0])
	}
	if out.Proposals[1].ID != "P-2" || !slices.Equal(out.Proposals[1].EvidenceCardIDs, []string{cEsc.ID}) {
		t.Fatalf("unexpected proposal[1]: %+v", out.Proposals[1])
	}

	// Verify plain-text summary mentions key counts and card IDs.
	var text strings.Builder
	for _, content := range res.Content {
		if tc, ok := content.(*sdkmcp.TextContent); ok {
			text.WriteString(tc.Text)
		}
	}
	if !strings.Contains(text.String(), cZeroMedia.ID) || !strings.Contains(text.String(), "P-1") {
		t.Fatalf("expected signal card ID and proposal ID in text output:\n%s", text.String())
	}

	// Explicit card_ids filter accepts both active and archived IDs.
	resIDs, outIDs := callToolJSON[tabbymcp.RetroOutput](t, sess, "tabby_retro", map[string]any{
		"card_ids": []string{cZeroMedia.ID, cClean.ID},
	})
	if resIDs.IsError || outIDs.Stats.ScannedCards != 2 || len(outIDs.Signals) != 1 || outIDs.Signals[0].CardID != cZeroMedia.ID {
		t.Fatalf("explicit card_ids scan unexpected: res=%+v out=%+v", resIDs, outIDs)
	}

	// Explicit active-only card_ids filter succeeds without needing archived cards.
	resActiveIDs, outActiveIDs := callToolJSON[tabbymcp.RetroOutput](t, sess, "tabby_retro", map[string]any{
		"card_ids": []string{cBounce.ID, cClean.ID},
	})
	if resActiveIDs.IsError || outActiveIDs.Stats.ScannedCards != 2 || len(outActiveIDs.Signals) != 1 || outActiveIDs.Signals[0].CardID != cBounce.ID {
		t.Fatalf("explicit active card_ids scan unexpected: res=%+v out=%+v", resActiveIDs, outActiveIDs)
	}
}

func TestTabbyRetroDeletedQAColumnMoveDoesNotFalselyPassQA(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)
	ctx := t.Context()

	// Card moved backward out of "qa" to "in_progress" (human move -> "moved" event, no bounce).
	cBackward, err := h.repo.CreateCard(ctx, domain.CreateCard{
		Title:  "Manual move back from legacy QA",
		Column: "in_progress",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.AppendEvent(ctx, cBackward.ID, domain.Event{
		Author:  domain.AuthorHuman,
		Kind:    "moved",
		FromCol: "qa",
		ToCol:   "in_progress",
		Body:    "Sent back for polish",
	}); err != nil {
		t.Fatal(err)
	}

	// Card moved forward out of legacy "qa" to "done" (marks_done=true).
	cForward, err := h.repo.CreateCard(ctx, domain.CreateCard{
		Title:  "Forward pass from legacy QA",
		Column: "done",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.AppendEvent(ctx, cForward.ID, domain.Event{
		Author:  domain.AuthorAgent,
		Kind:    "moved",
		FromCol: "qa",
		ToCol:   "done",
		Body:    "QA passed",
	}); err != nil {
		t.Fatal(err)
	}

	// Rename/remove the "qa" column so FromCol ("qa") is no longer in board.Columns (!okFrom).
	board, err := h.repo.GetBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	filteredCols := make([]domain.Column, 0, len(board.Columns))
	for _, col := range board.Columns {
		if col.ID == "qa" {
			continue
		}
		filteredCols = append(filteredCols, col)
	}
	board.Columns = filteredCols
	if _, err := h.repo.SaveBoard(ctx, board); err != nil {
		t.Fatal(err)
	}

	res, out := callToolJSON[tabbymcp.RetroOutput](t, sess, "tabby_retro", map[string]any{
		"card_ids": []string{cBackward.ID, cForward.ID},
	})
	if res.IsError {
		t.Fatalf("tabby_retro returned error: %+v", res)
	}
	if len(out.Signals) != 1 || out.Signals[0].CardID != cForward.ID || !out.Signals[0].ZeroMediaQAPass {
		t.Fatalf("expected only forward move to trigger zero_media_qa, got signals: %+v", out.Signals)
	}
}

func TestTabbyRetroValidationAndSettingsFeatureFlags(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	// Fail-fast input validation.
	for name, args := range map[string]map[string]any{
		"negative_limit": {"limit": -1},
		"unknown_card":   {"card_ids": []string{"T-9999"}},
		"missing_title": {
			"proposals": []map[string]any{{"id": "P-1", "title": "   "}},
		},
		"duplicate_proposal_id": {
			"proposals": []map[string]any{
				{"id": "P-1", "title": "First"},
				{"id": "P-1", "title": "Second"},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := callToolJSON[tabbymcp.RetroOutput](t, sess, "tabby_retro", args)
			if !r.IsError {
				t.Fatalf("expected error for %s, got success", name)
			}
		})
	}

	// Disable retro specifically via Settings -> tabby_retro is unregistered, tabby_plan still works.
	resCfg, cfgOut := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update",
		"mini_apps": map[string]any{
			"apps": map[string]any{
				domain.MiniAppRetro: false,
			},
		},
	})
	if resCfg.IsError || cfgOut.Settings == nil || cfgOut.Settings.IsMiniAppEnabled(domain.MiniAppRetro) || !cfgOut.Settings.IsMiniAppEnabled(domain.MiniAppPlan) {
		t.Fatalf("expected retro disabled and plan enabled: res=%+v cfg=%+v", resCfg, cfgOut)
	}
	listedOff, err := sess.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools after disabling retro: %v", err)
	}
	for _, tool := range listedOff.Tools {
		if tool.Name == domain.MiniAppRetro {
			t.Fatal("expected tabby_retro to be unregistered when mini_apps.apps.tabby_retro=false")
		}
	}
	rPlanStillOn, _ := callToolJSON[tabbymcp.PlanOutput](t, sess, "tabby_plan", map[string]any{})
	if rPlanStillOn.IsError {
		t.Fatalf("expected tabby_plan to remain enabled when only retro=false: %+v", rPlanStillOn)
	}

	// Disable master mini_apps.enabled=false -> both tabby_retro and tabby_plan are unregistered.
	resMasterOff, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update",
		"mini_apps": map[string]any{
			"enabled": false,
			"apps": map[string]any{
				domain.MiniAppRetro: true,
			},
		},
	})
	if resMasterOff.IsError {
		t.Fatalf("master disable failed: %+v", resMasterOff)
	}
	listedMasterOff, err := sess.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools after master disable: %v", err)
	}
	for _, tool := range listedMasterOff.Tools {
		if tool.Name == domain.MiniAppRetro || tool.Name == domain.MiniAppPlan {
			t.Fatalf("expected %s to be unregistered when mini_apps.enabled=false", tool.Name)
		}
	}

	// Re-enable master -> tabby_retro succeeds again.
	resOn, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update",
		"mini_apps": map[string]any{
			"enabled": true,
		},
	})
	if resOn.IsError {
		t.Fatalf("re-enable failed: %+v", resOn)
	}
	rRetroOn, _ := callToolJSON[tabbymcp.RetroOutput](t, sess, "tabby_retro", map[string]any{})
	if rRetroOn.IsError {
		t.Fatalf("expected tabby_retro to succeed after re-enabling: %+v", rRetroOn)
	}
}
