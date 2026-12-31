// SPDX-License-Identifier: Apache-2.0

package mcp_test

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danicat/mcp-app-kit/mcpui"
	"github.com/danicat/tabby/internal/domain"
	tabbymcp "github.com/danicat/tabby/internal/mcp"
	localstore "github.com/danicat/tabby/internal/store/local"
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
	if rCustom.IsError {
		t.Fatalf("custom board plan failed: err=%v", rCustom.IsError)
	}
	if customOut.BacklogColumnID != "inbox" || customOut.ReadyColumnID != "inbox" {
		t.Fatalf("custom planning columns = (%q, %q), want (inbox, inbox) without targeting automatic column", customOut.BacklogColumnID, customOut.ReadyColumnID)
	}
}

func TestMiniAppsDynamicToolTogglingAndListChanged(t *testing.T) {
	h := newTestHarness(t)

	var listChangedCount atomic.Int32
	listChangedCh := make(chan struct{}, 8)

	ctx := t.Context()
	st, ct := sdkmcp.NewInMemoryTransports()
	if _, err := h.srv.MCPServer().Connect(ctx, st, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	client := sdkmcp.NewClient(
		&sdkmcp.Implementation{Name: "test-client", Version: "1.0.0"},
		&sdkmcp.ClientOptions{
			Capabilities: &sdkmcp.ClientCapabilities{
				Extensions: map[string]any{
					mcpui.UIExtensionID: map[string]any{"mimeTypes": []string{"text/html;profile=mcp-app"}},
				},
			},
			ToolListChangedHandler: func(_ context.Context, _ *sdkmcp.ToolListChangedRequest) {
				listChangedCount.Add(1)
				select {
				case listChangedCh <- struct{}{}:
				default:
				}
			},
		},
	)
	sess, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	hasTool := func(name string) bool {
		listed, err := sess.ListTools(ctx, nil)
		if err != nil {
			t.Fatalf("ListTools: %v", err)
		}
		for _, tool := range listed.Tools {
			if tool.Name == name {
				return true
			}
		}
		return false
	}

	waitListChanged := func(step string) {
		t.Helper()
		select {
		case <-listChangedCh:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for notifications/tools/list_changed during %s", step)
		}
	}

	// 1. Fresh board defaults to tabby_plan enabled and registered.
	if !hasTool(domain.MiniAppPlan) {
		t.Fatal("expected tabby_plan to be registered by default")
	}
	resGet, cfgGet := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{"action": "get"})
	if resGet.IsError || cfgGet.Settings == nil || !cfgGet.Settings.IsMiniAppsEnabled() || !cfgGet.Settings.IsMiniAppEnabled(domain.MiniAppPlan) {
		t.Fatalf("tabby_config get did not return default enabled mini_apps: %+v", cfgGet.Settings)
	}

	// 2. Disabling tabby_plan via per-app flag unregisters the tool and emits tools/list_changed.
	resDisable, cfgDisable := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update",
		"mini_apps": map[string]any{
			"apps": map[string]any{domain.MiniAppPlan: false},
		},
	})
	if resDisable.IsError {
		t.Fatalf("disable tabby_plan failed: %+v", resDisable)
	}
	if cfgDisable.Settings == nil || !cfgDisable.Settings.IsMiniAppsEnabled() || cfgDisable.Settings.IsMiniAppEnabled(domain.MiniAppPlan) {
		t.Fatalf("unexpected settings after per-app disable: %+v", cfgDisable.Settings)
	}
	waitListChanged("per-app disable")
	if hasTool(domain.MiniAppPlan) {
		t.Fatal("expected tabby_plan to be unregistered after disabling")
	}

	// 3. Updating an unrelated setting (theme) does NOT emit spurious tools/list_changed.
	before := listChangedCount.Load()
	resTheme, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update",
		"theme":  "dark",
	})
	if resTheme.IsError {
		t.Fatalf("theme update failed: %+v", resTheme)
	}
	time.Sleep(50 * time.Millisecond)
	if got := listChangedCount.Load(); got != before {
		t.Fatalf("expected no tools/list_changed on theme update, count went %d -> %d", before, got)
	}

	// 4. Re-enabling tabby_plan registers the tool immediately and emits tools/list_changed.
	resEnable, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update",
		"mini_apps": map[string]any{
			"apps": map[string]any{domain.MiniAppPlan: true},
		},
	})
	if resEnable.IsError {
		t.Fatalf("re-enable tabby_plan failed: %+v", resEnable)
	}
	waitListChanged("per-app re-enable")
	if !hasTool(domain.MiniAppPlan) {
		t.Fatal("expected tabby_plan to be re-registered after re-enabling")
	}
	resPlan, _ := callToolJSON[tabbymcp.PlanOutput](t, sess, domain.MiniAppPlan, map[string]any{})
	if resPlan.IsError {
		t.Fatalf("calling re-enabled tabby_plan failed: %+v", resPlan)
	}

	// 5. Master toggle off unregisters tabby_plan while preserving per-app preference;
	// turning master toggle back on restores tabby_plan immediately.
	resMasterOff, cfgMasterOff := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":    "update",
		"mini_apps": map[string]any{"enabled": false},
	})
	if resMasterOff.IsError {
		t.Fatalf("master toggle off failed: %+v", resMasterOff)
	}
	if cfgMasterOff.Settings == nil || cfgMasterOff.Settings.IsMiniAppsEnabled() || !cfgMasterOff.Settings.MiniApps.Apps[domain.MiniAppPlan] {
		t.Fatalf("master toggle off should preserve per-app true: %+v", cfgMasterOff.Settings)
	}
	waitListChanged("master toggle off")
	if hasTool(domain.MiniAppPlan) {
		t.Fatal("expected tabby_plan to be unregistered when master toggle is off")
	}

	resMasterOn, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":    "update",
		"mini_apps": map[string]any{"enabled": true},
	})
	if resMasterOn.IsError {
		t.Fatalf("master toggle on failed: %+v", resMasterOn)
	}
	waitListChanged("master toggle on")
	if !hasTool(domain.MiniAppPlan) {
		t.Fatal("expected tabby_plan to be restored when master toggle is re-enabled")
	}

	// 6. Unknown mini-app ID fails cleanly without altering settings.
	resBad, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update",
		"mini_apps": map[string]any{
			"apps": map[string]any{"tabby_nonexistent": false},
		},
	})
	if !resBad.IsError {
		t.Fatal("expected error for unknown mini-app ID")
	}

	// 7. Server startup honors persisted disabled mini-apps without registering them.
	dir2 := t.TempDir()
	repo2, err := localstore.New(dir2, filepath.Join(dir2, "settings.json"))
	if err != nil {
		t.Fatalf("localstore.New: %v", err)
	}
	disabled := false
	if err := repo2.SaveSettings(ctx, domain.Settings{
		Theme:    "system",
		MiniApps: &domain.MiniAppsSettings{Enabled: &disabled},
	}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	srv2, err := tabbymcp.New(tabbymcp.Config{
		Repo:         repo2,
		Backend:      &stubBackend{},
		Orchestrator: &stubOrch{logs: make(map[string]string)},
		AppHTML:      []byte("<!doctype html><html><body>Tabby Test UI</body></html>"),
		UploadDir:    filepath.Join(dir2, "uploads"),
		Version:      "0.1.0-test",
	})
	if err != nil {
		t.Fatalf("tabbymcp.New: %v", err)
	}
	t.Cleanup(func() { _ = srv2.Close() })
	sess2 := connectClient(t, srv2, true, nil)
	listed2, err := sess2.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools srv2: %v", err)
	}
	for _, tool := range listed2.Tools {
		if tool.Name == domain.MiniAppPlan {
			t.Fatal("expected tabby_plan to remain unregistered when disabled on startup")
		}
	}
}
