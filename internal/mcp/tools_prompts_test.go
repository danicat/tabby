// SPDX-License-Identifier: Apache-2.0

package mcp_test

import (
	"strings"
	"testing"

	"github.com/danicat/tabby/internal/domain"
	tabbymcp "github.com/danicat/tabby/internal/mcp"
)

func TestPromptsAndPairedCardsCRUD(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	// ShowPrompts defaults to false and toggles cleanly via tabby_config update.
	res, cfg := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{"action": "get"})
	if res.IsError || cfg.Settings == nil || cfg.Settings.ShowPrompts {
		t.Fatalf("expected show_prompts=false by default: res=%+v cfg=%+v", res, cfg)
	}
	res, cfgOn := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":       "update",
		"show_prompts": true,
	})
	if res.IsError || cfgOn.Settings == nil || !cfgOn.Settings.ShowPrompts {
		t.Fatalf("expected show_prompts=true after update: res=%+v cfg=%+v", res, cfgOn)
	}

	// Save a reusable prompt.
	res, saved := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":      "save_prompt",
		"prompt_name": "PO: Game Studio",
		"prompt_body": "Prioritize Game Studio backlog items and open tabby_plan during planning sessions.",
	})
	if res.IsError || saved.Prompt == nil || saved.Prompt.Name != "PO: Game Studio" {
		t.Fatalf("save_prompt failed: res=%+v out=%+v", res, saved)
	}

	// List prompts returns the saved prompt.
	res, listed := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "list_prompts",
	})
	if res.IsError || listed.Prompts == nil || len(*listed.Prompts) != 1 {
		t.Fatalf("list_prompts failed: res=%+v out=%+v", res, listed)
	}

	// Rename prompt cleanly.
	res, renamed := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":               "save_prompt",
		"prompt_previous_name": "PO: Game Studio",
		"prompt_name":          "Game Studio Planning",
		"prompt_body":          "Prioritize backlog items and open tabby_plan.",
	})
	if res.IsError || renamed.Prompt == nil || renamed.Prompt.Name != "Game Studio Planning" {
		t.Fatalf("rename prompt failed: res=%+v out=%+v", res, renamed)
	}

	// Create and toggle a paired card.
	res, created := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create",
		"title":  "Design Q3 roadmap",
		"paired": true,
	})
	if res.IsError || created.Card == nil || !created.Card.Paired {
		t.Fatalf("create paired card failed: res=%+v out=%+v", res, created)
	}
	res, updated := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":  "update",
		"card_id": created.Card.ID,
		"paired":  false,
	})
	if res.IsError || updated.Card == nil || updated.Card.Paired {
		t.Fatalf("update paired card failed: res=%+v out=%+v", res, updated)
	}

	// Delete prompt.
	res, deleted := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":      "delete_prompt",
		"prompt_name": "game studio planning",
	})
	if res.IsError || deleted.Prompts == nil || len(*deleted.Prompts) != 0 {
		t.Fatalf("delete_prompt failed: res=%+v out=%+v", res, deleted)
	}
}

func TestRemoveCardMediaDeletesEventAttachments(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	res, created := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create",
		"title":  "Showcase video cleanup",
	})
	if res.IsError || created.Card == nil {
		t.Fatalf("create card failed: %+v", res)
	}

	res, noteOut := callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":      created.Card.ID,
		"body":         "Attached test clip",
		"media_name":   "clip.txt",
		"media_base64": "aGVsbG8=",
	})
	if res.IsError || len(noteOut.Event.Media) != 1 {
		t.Fatalf("attach note failed: res=%+v out=%+v", res, noteOut)
	}
	blobID := noteOut.Event.Media[0].BlobID

	res, removed := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":         "remove_media",
		"card_id":        created.Card.ID,
		"media_blob_ids": []string{blobID},
		"author":         "human",
	})
	if res.IsError || removed.Card == nil || removed.Card.MediaCount != 0 {
		t.Fatalf("remove_media failed: res=%+v out=%+v", res, removed)
	}

	res, qCard := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{
		"view":    "card",
		"card_id": created.Card.ID,
	})
	if res.IsError || qCard.Card == nil || len(qCard.Card.Media) != 0 {
		t.Fatalf("card should have 0 attachments after remove_media: %+v", qCard.Card)
	}
	for _, ev := range qCard.Card.Events {
		if len(ev.Media) != 0 {
			t.Fatalf("event %s still has media after remove_media: %+v", ev.ID, ev.Media)
		}
	}
}

func TestAttentionOnlyTriggersForAutoRunnerMoves(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	// Paired chat agent moves Backlog -> Ready on the user's behalf: must NOT trigger Focus approval.
	res, cPaired := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create",
		"title":  "Release tracking card",
		"column": "backlog",
		"paired": true,
	})
	if res.IsError || cPaired.Card == nil {
		t.Fatalf("create card failed: %+v", res)
	}
	res, _ = callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":   "move",
		"card_id":  cPaired.Card.ID,
		"column":   "ready",
		"approved": true,
		"reason":   "Moved on human request",
	})
	if res.IsError {
		t.Fatalf("paired agent move failed: %+v", res)
	}

	// Paired chat agent moves Execute -> Approval without RunURI/FactStrip: must NOT trigger Focus approval.
	cManualRescue, _ := h.repo.CreateCard(t.Context(), domain.CreateCard{Title: "Manual rescue", Column: "in_progress"})
	res, _ = callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":  "move",
		"card_id": cManualRescue.ID,
		"column":  "approval",
		"reason":  "Moved manually in chat",
	})
	if res.IsError {
		t.Fatalf("manual rescue move failed: %+v", res)
	}

	// Automatic orchestrator advances QA -> Approval with RunURI: MUST trigger Focus approval.
	cAuto, _ := h.repo.CreateCard(t.Context(), domain.CreateCard{Title: "Auto QA pass", Column: "qa"})
	if _, err := h.repo.MoveCards(t.Context(), domain.MoveCards{
		CardIDs:  []string{cAuto.ID},
		ToColumn: "approval",
		Author:   domain.AuthorAgent,
		RunURI:   "lease-auto-123",
		Reason:   "QA passed cleanly",
	}); err != nil {
		t.Fatalf("auto move failed: %v", err)
	}

	res, qBoard := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{"view": "board"})
	if res.IsError || qBoard.Attention == nil {
		t.Fatalf("query board failed: %+v", res)
	}
	var approvalIDs []string
	for _, a := range *qBoard.Attention {
		if a.Kind == "approval" {
			approvalIDs = append(approvalIDs, a.CardID)
		}
	}
	if len(approvalIDs) != 1 || approvalIDs[0] != cAuto.ID {
		t.Fatalf("expected only auto-runner move %s in approval attention, got %v", cAuto.ID, approvalIDs)
	}
}

func TestSavePromptMissingPreviousCaseOnlyAndRemoveMediaAudit(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	// 1. Renaming a non-existent prompt with a case-only previous_name must fail with not found.
	res, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":               "save_prompt",
		"prompt_name":          "foo",
		"prompt_previous_name": "Foo",
		"prompt_body":          "Should not silently create.",
	})
	if !res.IsError {
		t.Fatalf("expected not-found error when prompt_previous_name does not exist, got success")
	}

	// 2. remove_media requires approved: true for agent calls, reports exact removed count, and records media_removed event.
	cRes, cOut := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create",
		"title":  "Card with attachment",
	})
	if cRes.IsError || cOut.Card == nil {
		t.Fatalf("create card failed: %+v", cRes)
	}
	nRes, nOut := callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":      cOut.Card.ID,
		"body":         "Attaching report",
		"media_name":   "report.txt",
		"media_base64": "aGVsbG8=",
	})
	if nRes.IsError || len(nOut.Event.Media) != 1 {
		t.Fatalf("note with media failed: %+v", nRes)
	}
	blobID := nOut.Event.Media[0].BlobID

	// Unapproved agent removal must be rejected.
	rmUnapproved, _ := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":         "remove_media",
		"card_id":        cOut.Card.ID,
		"media_blob_ids": []string{blobID},
	})
	if !rmUnapproved.IsError {
		t.Fatalf("expected unapproved agent remove_media to fail")
	}

	// Approved removal passing 1 existing + 1 missing blob reports exactly 1 removed and logs media_removed.
	rmApproved, _ := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":         "remove_media",
		"card_id":        cOut.Card.ID,
		"media_blob_ids": []string{blobID, "nonexistent.txt"},
		"approved":       true,
	})
	if rmApproved.IsError {
		t.Fatalf("approved remove_media failed: %+v", rmApproved)
	}
	if txt := resultText(t, rmApproved); !strings.Contains(txt, "Removed 1 attachment(s)") {
		t.Fatalf("expected exact removed count 1 in response text, got %q", txt)
	}
	cardAfter, err := h.repo.GetCard(t.Context(), cOut.Card.ID)
	if err != nil {
		t.Fatalf("get card after remove_media failed: %v", err)
	}
	foundAudit := false
	for _, ev := range cardAfter.Events {
		if ev.Kind == "media_removed" && ev.Author == domain.AuthorAgent && strings.Contains(ev.Body, "report.txt") {
			foundAudit = true
			break
		}
	}
	if !foundAudit {
		t.Fatalf("expected media_removed audit event on card, got events: %+v", cardAfter.Events)
	}
}
