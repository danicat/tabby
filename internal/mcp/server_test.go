// SPDX-License-Identifier: Apache-2.0

package mcp_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danicat/mcp-app-kit/mcpui"
	"github.com/danicat/tabby/internal/backend"
	"github.com/danicat/tabby/internal/domain"
	tabbymcp "github.com/danicat/tabby/internal/mcp"
	localstore "github.com/danicat/tabby/internal/store/local"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type stubBackend struct {
	mu           sync.Mutex
	healthErr    error
	lastHealthWS string
}

func (b *stubBackend) Name() string { return "stub-backend" }
func (b *stubBackend) HealthCheck(_ context.Context, workspace string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lastHealthWS = workspace
	return b.healthErr
}
func (b *stubBackend) Start(context.Context, backend.RunSpec) (backend.RunHandle, error) {
	return nil, errors.New("not used in mcp unit test")
}
func (b *stubBackend) Cancel(context.Context, string) error        { return nil }
func (b *stubBackend) Probe(context.Context, string) (bool, error) { return false, nil }

type stubOrch struct {
	mu       sync.Mutex
	notifies int
	canceled []string
	liveRuns []domain.LiveRun
	logs     map[string]string
}

func (o *stubOrch) Notify() {
	o.mu.Lock()
	o.notifies++
	o.mu.Unlock()
}

func (o *stubOrch) LiveRuns() []domain.LiveRun {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]domain.LiveRun, len(o.liveRuns))
	copy(out, o.liveRuns)
	return out
}

func (o *stubOrch) RunLog(runID string) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.logs[runID]
}

func (o *stubOrch) RunDetail(runID, _ string) (domain.RunDetail, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	log, ok := o.logs[runID]
	if !ok {
		return domain.RunDetail{}, false
	}
	return domain.RunDetail{RunID: runID, Log: log}, true
}

func (o *stubOrch) CancelRun(_ context.Context, cardID string) error {
	o.mu.Lock()
	o.canceled = append(o.canceled, cardID)
	o.mu.Unlock()
	return nil
}

type testHarness struct {
	dir  string
	repo *localstore.Store
	be   *stubBackend
	orch *stubOrch
	srv  *tabbymcp.Server
}

func newTestHarness(t *testing.T) *testHarness {
	t.Helper()
	dir := t.TempDir()
	repo, err := localstore.New(dir, filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatalf("localstore.New: %v", err)
	}
	be := &stubBackend{}
	orch := &stubOrch{logs: make(map[string]string)}
	srv, err := tabbymcp.New(tabbymcp.Config{
		Repo:         repo,
		Backend:      be,
		Orchestrator: orch,
		AppHTML:      []byte("<!doctype html><html><body>Tabby Test UI</body></html>"),
		UploadDir:    filepath.Join(dir, "uploads"),
		Version:      "0.1.0-test",
	})
	if err != nil {
		t.Fatalf("tabbymcp.New: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return &testHarness{dir: dir, repo: repo, be: be, orch: orch, srv: srv}
}

func connectClient(t *testing.T, srv *tabbymcp.Server, withUI bool, onUpdated func(string)) *sdkmcp.ClientSession {
	t.Helper()
	ctx := t.Context()
	st, ct := sdkmcp.NewInMemoryTransports()
	if _, err := srv.MCPServer().Connect(ctx, st, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	opts := &sdkmcp.ClientOptions{}
	if withUI {
		opts.Capabilities = &sdkmcp.ClientCapabilities{
			Extensions: map[string]any{
				mcpui.UIExtensionID: map[string]any{"mimeTypes": []string{"text/html;profile=mcp-app"}},
			},
		}
	}
	if onUpdated != nil {
		opts.ResourceUpdatedHandler = func(_ context.Context, req *sdkmcp.ResourceUpdatedNotificationRequest) {
			onUpdated(req.Params.URI)
		}
	}
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test-client", Version: "1.0.0"}, opts)
	sess, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

func callToolJSON[Out any](t *testing.T, sess *sdkmcp.ClientSession, name string, args map[string]any) (*sdkmcp.CallToolResult, Out) {
	t.Helper()
	res, err := sess.CallTool(t.Context(), &sdkmcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%s) RPC error: %v", name, err)
	}
	var out Out
	if !res.IsError && res.StructuredContent != nil {
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatalf("marshal StructuredContent(%s): %v", name, err)
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal StructuredContent(%s): %v\nraw: %s", name, err, raw)
		}
	}
	return res, out
}

func TestToolResourceAndPromptSurface(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	// Verify deprecated logging capability is NOT advertised (SEP-2577).
	if initRes := sess.InitializeResult(); initRes != nil && initRes.Capabilities != nil {
		rawCaps, err := json.Marshal(initRes.Capabilities)
		if err != nil {
			t.Fatalf("marshal server capabilities: %v", err)
		}
		if strings.Contains(string(rawCaps), `"logging"`) {
			t.Fatalf("expected deprecated logging capability to be disabled, got %s", rawCaps)
		}
		if strings.Contains(string(rawCaps), `"prompts"`) {
			t.Fatalf("expected zero prompts capability, got %s", rawCaps)
		}
	}

	listed, err := sess.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	byName := make(map[string]*sdkmcp.Tool, len(listed.Tools))
	for _, tool := range listed.Tools {
		byName[tool.Name] = tool
	}
	wantTools := []string{
		"open_tabby", "tabby_plan", "tabby_review", "tabby_retro", "tabby_releases", "tabby_canvas", "tabby_query", "tabby_card", "tabby_note", "tabby_config",
		"app_sync", "app_fetch_media", "app_upload_media", "app_save_media", "app_list_dirs",
	}
	if len(byName) != len(wantTools) {
		t.Fatalf("expected %d tools, got %d", len(wantTools), len(byName))
	}
	for _, name := range wantTools {
		if byName[name] == nil {
			t.Fatalf("missing tool %q", name)
		}
		// Ensure zero "board" input property on any tool schema.
		rawSchema, _ := json.Marshal(byName[name].InputSchema)
		if strings.Contains(string(rawSchema), `"board"`) {
			t.Fatalf("tool %q must not expose a board parameter: %s", name, rawSchema)
		}
	}

	// Verify open_tabby global + aux_pane entrypoints & resourceUri.
	openMeta := byName["open_tabby"].Meta
	uiMeta, _ := openMeta["ui"].(map[string]any)
	if uiMeta["resourceUri"] != tabbymcp.AppResourceURI {
		t.Fatalf("open_tabby resourceUri = %v, want %q", uiMeta["resourceUri"], tabbymcp.AppResourceURI)
	}
	agyMeta, _ := openMeta[mcpui.AntigravityUIKey].(map[string]any)
	eps, _ := agyMeta["entrypoints"].([]any)
	if len(eps) != 2 {
		t.Fatalf("expected 2 entrypoints (global + aux_pane) on open_tabby, got %+v", agyMeta)
	}
	ep0, _ := eps[0].(map[string]any)
	ep1, _ := eps[1].(map[string]any)
	if ep0["type"] != "global" || ep0["title"] != "Tabby" || ep1["type"] != "aux_pane" || ep1["title"] != "Tabby" {
		t.Fatalf("unexpected entrypoints: %+v %+v", ep0, ep1)
	}

	// Verify tabby_plan and tabby_releases are inline MCP App tools (dedicated URI, zero entrypoints).
	for _, tc := range []struct {
		name string
		uri  string
	}{
		{name: "tabby_plan", uri: tabbymcp.PlanResourceURI},
		{name: "tabby_releases", uri: tabbymcp.ReleasesResourceURI},
		{name: "tabby_canvas", uri: tabbymcp.CanvasResourceURI},
	} {
		meta := byName[tc.name].Meta
		ui, _ := meta["ui"].(map[string]any)
		if ui["resourceUri"] != tc.uri {
			t.Fatalf("%s resourceUri = %v, want %q", tc.name, ui["resourceUri"], tc.uri)
		}
		if agy, _ := meta[mcpui.AntigravityUIKey].(map[string]any); agy != nil {
			if eps, _ := agy["entrypoints"].([]any); len(eps) != 0 {
				t.Fatalf("%s must not declare entrypoints so it renders inline, got %+v", tc.name, eps)
			}
		}
	}

	// Verify tabby_review is an inline MCP App tool (ReviewResourceURI set, zero entrypoints).
	reviewMeta := byName["tabby_review"].Meta
	reviewUI, _ := reviewMeta["ui"].(map[string]any)
	if reviewUI["resourceUri"] != tabbymcp.ReviewResourceURI {
		t.Fatalf("tabby_review resourceUri = %v, want %q", reviewUI["resourceUri"], tabbymcp.ReviewResourceURI)
	}
	if reviewAgy, _ := reviewMeta[mcpui.AntigravityUIKey].(map[string]any); reviewAgy != nil {
		if reviewEps, _ := reviewAgy["entrypoints"].([]any); len(reviewEps) != 0 {
			t.Fatalf("tabby_review must not declare entrypoints so it renders inline, got %+v", reviewEps)
		}
	}

	// Verify tabby_retro is an inline MCP App tool (RetroResourceURI set, zero entrypoints).
	retroMeta := byName["tabby_retro"].Meta
	retroUI, _ := retroMeta["ui"].(map[string]any)
	if retroUI["resourceUri"] != tabbymcp.RetroResourceURI {
		t.Fatalf("tabby_retro resourceUri = %v, want %q", retroUI["resourceUri"], tabbymcp.RetroResourceURI)
	}
	if retroAgy, _ := retroMeta[mcpui.AntigravityUIKey].(map[string]any); retroAgy != nil {
		if retroEps, _ := retroAgy["entrypoints"].([]any); len(retroEps) != 0 {
			t.Fatalf("tabby_retro must not declare entrypoints so it renders inline, got %+v", retroEps)
		}
	}

	// Verify app-only tools declare visibility: ["app"].
	for _, appTool := range []string{"app_sync", "app_fetch_media", "app_upload_media"} {
		m, _ := byName[appTool].Meta["ui"].(map[string]any)
		vis, _ := m["visibility"].([]any)
		if len(vis) != 1 || vis[0] != "app" {
			t.Fatalf("%s visibility = %v, want [app]", appTool, vis)
		}
	}

	// Verify resources: ui://tabby/app.html + ui://tabby/plan.html + ui://tabby/review.html + ui://tabby/retro.html + ui://tabby/releases.html + tabby://board + template tabby://cards/{card_id}.
	resList, err := sess.ListResources(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListResources: %v", err)
	}
	var foundUI, foundPlanUI, foundReviewUI, foundRetroUI, foundReleasesUI, foundCanvasUI, foundCanvasCatalog, foundBoard bool
	for _, r := range resList.Resources {
		switch r.URI {
		case tabbymcp.CanvasResourceURI:
			foundCanvasUI = true
			if r.MIMEType != "text/html;profile=mcp-app" {
				t.Fatalf("Canvas UI resource MIME = %q", r.MIMEType)
			}
			rm, _ := r.Meta["ui"].(map[string]any)
			if rm["prefersBorder"] != false {
				t.Fatalf("expected canvas prefersBorder=false, got %+v", rm)
			}
			canvasAgyMeta, _ := r.Meta[mcpui.AntigravityUIKey].(map[string]any)
			if canvasAgyMeta["scrollable"] != false {
				t.Fatalf("expected canvas scrollable=false under %s, got %+v", mcpui.AntigravityUIKey, r.Meta)
			}
		case tabbymcp.CanvasCatalogResourceURI:
			foundCanvasCatalog = true
			if r.MIMEType != "application/json" {
				t.Fatalf("Canvas catalog MIME = %q", r.MIMEType)
			}
		case tabbymcp.AppResourceURI:
			foundUI = true
			if r.MIMEType != "text/html;profile=mcp-app" {
				t.Fatalf("UI resource MIME = %q", r.MIMEType)
			}
			rm, _ := r.Meta["ui"].(map[string]any)
			if rm["prefersBorder"] != false {
				t.Fatalf("expected prefersBorder=false, got %+v", rm)
			}
			if rm["csp"] != nil {
				t.Fatalf("expected strict default CSP with zero loopback domains, got %+v", rm["csp"])
			}
		case tabbymcp.PlanResourceURI:
			foundPlanUI = true
			if r.MIMEType != "text/html;profile=mcp-app" {
				t.Fatalf("Plan UI resource MIME = %q", r.MIMEType)
			}
			rm, _ := r.Meta["ui"].(map[string]any)
			if rm["prefersBorder"] != false {
				t.Fatalf("expected plan prefersBorder=false, got %+v", rm)
			}
			planAgyMeta, _ := r.Meta[mcpui.AntigravityUIKey].(map[string]any)
			if planAgyMeta["scrollable"] != false {
				t.Fatalf("expected plan scrollable=false under %s, got %+v", mcpui.AntigravityUIKey, r.Meta)
			}
			if rm["csp"] != nil {
				t.Fatalf("expected strict default CSP on plan resource, got %+v", rm["csp"])
			}
		case tabbymcp.ReviewResourceURI:
			foundReviewUI = true
			if r.MIMEType != "text/html;profile=mcp-app" {
				t.Fatalf("Review UI resource MIME = %q", r.MIMEType)
			}
			rm, _ := r.Meta["ui"].(map[string]any)
			if rm["prefersBorder"] != false {
				t.Fatalf("expected review prefersBorder=false, got %+v", rm)
			}
			reviewAgyMeta, _ := r.Meta[mcpui.AntigravityUIKey].(map[string]any)
			if reviewAgyMeta["scrollable"] != false {
				t.Fatalf("expected review scrollable=false under %s, got %+v", mcpui.AntigravityUIKey, r.Meta)
			}
			if rm["csp"] != nil {
				t.Fatalf("expected strict default CSP on review resource, got %+v", rm["csp"])
			}
		case tabbymcp.RetroResourceURI:
			foundRetroUI = true
			if r.MIMEType != "text/html;profile=mcp-app" {
				t.Fatalf("Retro UI resource MIME = %q", r.MIMEType)
			}
			rm, _ := r.Meta["ui"].(map[string]any)
			if rm["prefersBorder"] != false {
				t.Fatalf("expected retro prefersBorder=false, got %+v", rm)
			}
			retroAgyMeta, _ := r.Meta[mcpui.AntigravityUIKey].(map[string]any)
			if retroAgyMeta["scrollable"] != false {
				t.Fatalf("expected retro scrollable=false under %s, got %+v", mcpui.AntigravityUIKey, r.Meta)
			}
			if rm["csp"] != nil {
				t.Fatalf("expected strict default CSP on retro resource, got %+v", rm["csp"])
			}
		case tabbymcp.ReleasesResourceURI:
			foundReleasesUI = true
			if r.MIMEType != "text/html;profile=mcp-app" {
				t.Fatalf("Releases UI resource MIME = %q", r.MIMEType)
			}
			rm, _ := r.Meta["ui"].(map[string]any)
			if rm["prefersBorder"] != false {
				t.Fatalf("expected releases prefersBorder=false, got %+v", rm)
			}
			relAgyMeta, _ := r.Meta[mcpui.AntigravityUIKey].(map[string]any)
			if relAgyMeta["scrollable"] != false {
				t.Fatalf("expected releases scrollable=false under %s, got %+v", mcpui.AntigravityUIKey, r.Meta)
			}
			if rm["csp"] != nil {
				t.Fatalf("expected strict default CSP on releases resource, got %+v", rm["csp"])
			}
		case "tabby://board":
			foundBoard = true
		}
	}
	if !foundUI || !foundPlanUI || !foundReviewUI || !foundRetroUI || !foundReleasesUI || !foundCanvasUI || !foundCanvasCatalog || !foundBoard {
		t.Fatalf("missing resources: foundUI=%v foundPlanUI=%v foundReviewUI=%v foundRetroUI=%v foundReleasesUI=%v foundCanvasUI=%v foundCanvasCatalog=%v foundBoard=%v", foundUI, foundPlanUI, foundReviewUI, foundRetroUI, foundReleasesUI, foundCanvasUI, foundCanvasCatalog, foundBoard)
	}

	tplList, err := sess.ListResourceTemplates(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListResourceTemplates: %v", err)
	}
	if len(tplList.ResourceTemplates) != 1 || tplList.ResourceTemplates[0].URITemplate != "tabby://cards/{card_id}" {
		t.Fatalf("unexpected resource templates: %+v", tplList.ResourceTemplates)
	}

	readUI, err := sess.ReadResource(t.Context(), &sdkmcp.ReadResourceParams{URI: tabbymcp.AppResourceURI})
	if err != nil {
		t.Fatalf("ReadResource(ui): %v", err)
	}
	if len(readUI.Contents) != 1 || !strings.Contains(readUI.Contents[0].Text, "Tabby Test UI") {
		t.Fatalf("unexpected UI HTML content: %+v", readUI.Contents)
	}
}

func TestOpenTabbyZeroWall(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	res, openOut := callToolJSON[tabbymcp.OpenTabbyOutput](t, sess, "open_tabby", map[string]any{})
	if res.IsError {
		t.Fatalf("open_tabby failed: %+v", res.Content)
	}
	if openOut.Backend != "stub-backend" || len(openOut.Board.Columns) == 0 || openOut.Revision == 0 {
		t.Fatalf("unexpected open_tabby output: %+v", openOut)
	}
	if openOut.SettingsRevision != 1 || openOut.Cards == nil || openOut.Workspaces == nil || openOut.Tags == nil || openOut.Attention == nil || openOut.LiveRuns == nil {
		t.Fatalf("expected initialized slices and settings_revision=1: %+v", openOut)
	}
}

func TestCardLifecycleApprovalAndClearColumn(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	// Configure a workspace root with a fake git repo so per-card workspace assignment works.
	wsRoot := t.TempDir()
	repoDir := filepath.Join(wsRoot, "demo-repo")
	if err := os.MkdirAll(filepath.Join(repoDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	res, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":          "update",
		"workspace_roots": []string{wsRoot},
	})
	if res.IsError {
		t.Fatalf("configure workspace_roots failed: %+v", res)
	}

	// Create two cards (one with environment + tags, one informational without environment).
	res, c1 := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":      "create",
		"title":       "First task",
		"description": "- [ ] step 1",
		"environment": map[string]any{"path": repoDir, "mode": "worktree"},
		"tags":        []string{"project:demo", "backend"},
	})
	if res.IsError || c1.Card == nil || c1.Card.ID != "T-0001" || c1.Card.EnvPath() != repoDir || c1.Card.EnvMode() != domain.EnvModeWorktree {
		t.Fatalf("create c1 failed: %+v %+v", res, c1)
	}
	res, c2 := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create",
		"title":  "Shower thought",
		"tags":   []string{"shower-thought"},
	})
	if res.IsError || c2.Card == nil || c2.Card.ID != "T-0002" {
		t.Fatalf("create c2 failed: %+v %+v", res, c2)
	}

	// Update with matching base_revision succeeds; stale base_revision fails fast!
	rev1 := c1.Card.Revision
	res, upd := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "update", "card_id": c1.Card.ID,
		"base_revision": rev1, "title": "First task updated",
	})
	if res.IsError || upd.Card.Revision <= rev1 {
		t.Fatalf("matching base_revision update failed: %+v", res)
	}
	res, _ = callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "update", "card_id": c1.Card.ID,
		"base_revision": rev1, "title": "Stale edit",
	})
	if !res.IsError {
		t.Fatal("expected stale base_revision update to fail with revision conflict")
	}

	// Reorder column.
	res, _ = callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "reorder", "column": "backlog", "card_ids": []string{c2.Card.ID, c1.Card.ID},
	})
	if res.IsError {
		t.Fatalf("reorder failed: %+v", res)
	}

	// Approval rule:
	// 1. Default author (AuthorAgent) moving into RequiresApproval column ("ready") fails without approved: true.
	res, _ = callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "move", "card_id": c1.Card.ID, "column": "ready",
	})
	if !res.IsError {
		t.Fatal("expected default agent move to requires_approval column without approved=true to fail")
	}
	// 2. AuthorAgent with approved: true succeeds.
	res, movedAgent := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "move", "card_id": c1.Card.ID, "column": "ready", "approved": true, "reason": "Sprint approved",
	})
	if res.IsError || movedAgent.Card == nil || movedAgent.Card.Column != "ready" {
		t.Fatalf("approved agent move failed: %+v %+v", res, movedAgent)
	}
	// 3. Explicit author: "human" passes RequiresApproval immediately WITHOUT approved: true!
	res, movedHuman := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "move", "card_id": c2.Card.ID, "column": "ready", "author": "human",
	})
	if res.IsError || movedHuman.Card == nil || movedHuman.Card.Column != "ready" {
		t.Fatalf("human move should pass requires_approval immediately: %+v %+v", res, movedHuman)
	}

	// Delete: agent requires approved: true; human passes immediately.
	res, _ = callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "delete", "card_id": c1.Card.ID,
	})
	if !res.IsError {
		t.Fatal("expected agent delete without approved=true to fail")
	}
	res, _ = callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "delete", "card_id": c1.Card.ID, "approved": true,
	})
	if res.IsError {
		t.Fatalf("approved agent delete failed: %+v", res)
	}

	// ClearColumn: fails on non-MarksDone column, succeeds on MarksDone ("done").
	res, _ = callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "clear_column", "column": "ready",
	})
	if !res.IsError {
		t.Fatal("expected clear_column on non-MarksDone column to fail")
	}
	res, cDone := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create", "title": "Finished item", "column": "done",
	})
	if res.IsError || cDone.Card == nil {
		t.Fatalf("create done card failed: %+v", res)
	}
	res, _ = callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "clear_column", "column": "done",
	})
	if !res.IsError {
		t.Fatal("expected unapproved agent clear_column on done to fail")
	}
	res, cleared := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "clear_column", "column": "done", "approved": true,
	})
	if res.IsError || cleared.Cleared == nil || *cleared.Cleared != 1 {
		t.Fatalf("approved clear_column on done failed: %+v %+v", res, cleared)
	}

	// Cancel run & retry run.
	_, _ = h.repo.AppendEvent(t.Context(), c2.Card.ID, domain.Event{
		Author: domain.AuthorAgent, Kind: "escalated", FromCol: "ready", Body: "Exceeded retries",
	})
	res, _ = callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "cancel_run", "card_id": c2.Card.ID,
	})
	if res.IsError {
		t.Fatalf("cancel_run failed: %+v", res)
	}
	res, retried := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "retry_run", "card_id": c2.Card.ID, "reason": "Fixed test",
	})
	if res.IsError || retried.Card.Escalated {
		t.Fatalf("retry_run should clear escalation: %+v %+v", res, retried)
	}

	// Human delete works without approved=true.
	res, _ = callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "delete", "card_id": c2.Card.ID, "author": "human",
	})
	if res.IsError {
		t.Fatalf("human delete failed: %+v", res)
	}
}

func TestConfigGetUpdateAndHealth(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	wsRoot := t.TempDir()
	repoA := filepath.Join(wsRoot, "alpha")
	if err := os.MkdirAll(filepath.Join(repoA, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Get initial config.
	res, got := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{"action": "get"})
	if res.IsError || !got.OK || got.Settings == nil || got.Board == nil || got.Workspaces == nil || got.SettingsRevision != 1 {
		t.Fatalf("config get unexpected: %+v %+v", res, got)
	}

	// Update theme + default_model + workspace_roots atomically.
	res, upd := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":          "update",
		"theme":           "dark",
		"default_model":   "gemini-4-neon",
		"workspace_roots": []string{wsRoot},
	})
	if res.IsError || !upd.OK || upd.Settings.Theme != "dark" || upd.SettingsRevision != 2 || upd.Board.DefaultModel != "gemini-4-neon" {
		t.Fatalf("config update unexpected: %+v %+v", res, upd)
	}
	if upd.Workspaces == nil || len(*upd.Workspaces) != 1 || (*upd.Workspaces)[0].Name != "alpha" {
		t.Fatalf("expected discovered workspace alpha, got %+v", upd.Workspaces)
	}

	// Invalid columns must NOT mutate settings.json!
	res, _ = callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":  "update",
		"theme":   "light",
		"columns": []map[string]any{{"id": "BAD ID!", "label": "Broken", "mode": "manual"}},
	})
	if !res.IsError {
		t.Fatal("expected invalid columns to fail")
	}
	res, afterFail := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{"action": "get"})
	if res.IsError || afterFail.Settings.Theme != "dark" || afterFail.SettingsRevision != 2 {
		t.Fatalf("settings should remain unchanged after failed atomic update: %+v", afterFail)
	}

	// Health check passes discovered workspace path to backend.HealthCheck.
	res, hOK := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{"action": "health"})
	if res.IsError || hOK.Health == nil || !hOK.Health.Healthy {
		t.Fatalf("expected healthy backend, got %+v", hOK)
	}
	h.be.mu.Lock()
	h.be.healthErr = errors.New("agy binary missing")
	h.be.mu.Unlock()
	res, hBad := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{"action": "health"})
	if res.IsError || hBad.Health == nil || hBad.Health.Healthy || !strings.Contains(hBad.Health.Message, "agy binary missing") {
		t.Fatalf("expected unhealthy status with error message, got %+v", hBad)
	}
}

func TestGenericAttentionAndQueryViews(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	// Custom non-default column names prove zero hardcoded stage assumptions.
	_, err := h.repo.SaveBoard(t.Context(), domain.Board{
		Columns: []domain.Column{
			{ID: "intake", Label: "Intake", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
			{ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePaused, RejectTo: "intake"},
			{ID: "signoff", Label: "Signoff", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
			{ID: "shipped", Label: "Shipped", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
		},
	})
	if err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}

	// Card in index 0 (intake) with FactStrip -> MUST NOT trigger approval.
	cIntake, _ := h.repo.CreateCard(t.Context(), domain.CreateCard{Title: "Intake item", Column: "intake"})
	_, _ = h.repo.UpdateCard(t.Context(), domain.UpdateCard{
		ID: cIntake.ID, FactStrip: &domain.FactStrip{HeadSHA: "abc"},
	})
	// Card in MarksDone (shipped) with FactStrip -> MUST NOT trigger approval.
	cDone, _ := h.repo.CreateCard(t.Context(), domain.CreateCard{Title: "Done item", Column: "shipped"})
	_, _ = h.repo.UpdateCard(t.Context(), domain.UpdateCard{
		ID: cDone.ID, FactStrip: &domain.FactStrip{HeadSHA: "def"},
	})
	// Card moved forward into signoff (manual, index > 0, !MarksDone) by AuthorAgent -> approval!
	cApproval, _ := h.repo.CreateCard(t.Context(), domain.CreateCard{Title: "Needs signoff", Column: "build", Tags: []string{"release"}})
	_, _ = h.repo.MoveCards(t.Context(), domain.MoveCards{
		CardIDs:   []string{cApproval.ID},
		ToColumn:  "signoff",
		Author:    domain.AuthorAgent,
		FactStrip: &domain.FactStrip{HeadSHA: "123456", DiffStat: "2 files changed"},
	})
	// Card moved into signoff by AuthorHuman -> MUST NOT trigger approval.
	cHuman, _ := h.repo.CreateCard(t.Context(), domain.CreateCard{Title: "Human placed", Column: "build"})
	_, _ = h.repo.MoveCards(t.Context(), domain.MoveCards{
		CardIDs:  []string{cHuman.ID},
		ToColumn: "signoff",
		Author:   domain.AuthorHuman,
	})
	// Escalated card + column_paused event on build.
	cEsc, _ := h.repo.CreateCard(t.Context(), domain.CreateCard{Title: "Flaky build", Column: "build"})
	_, _ = h.repo.AppendEvent(t.Context(), cEsc.ID, domain.Event{
		Author: domain.AuthorAgent, Kind: "escalated", FromCol: "build", Body: "Retry limit reached",
	})
	_, _ = h.repo.AppendEvent(t.Context(), cEsc.ID, domain.Event{
		Author: domain.AuthorAgent, Kind: "column_paused", FromCol: "build",
		Body: "Paused Build after 2 consecutive infrastructure errors.",
	})

	// Seed a live run + log for view="runs".
	now := time.Now().UTC()
	h.orch.liveRuns = []domain.LiveRun{{
		RunID: "run-1", CardID: cApproval.ID, ColumnID: "build",
		StartedAt: now, LastActivityAt: now, LastMessage: "running tests",
	}}
	h.orch.logs["run-1"] = "2026-12-28T22:00:00Z [heartbeat] go test ./...\n"

	// Query view="board".
	res, qBoard := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{"view": "board"})
	if res.IsError || qBoard.Changed == nil || !*qBoard.Changed || qBoard.Attention == nil {
		t.Fatalf("query board failed: %+v %+v", res, qBoard)
	}
	kinds := map[string]int{}
	var pausedDetail string
	for _, a := range *qBoard.Attention {
		kinds[a.Kind]++
		if a.Kind == "paused_column" {
			pausedDetail = a.Detail
		}
	}
	if kinds["paused_column"] != 1 || kinds["approval"] != 1 || kinds["escalated"] != 1 {
		t.Fatalf("unexpected attention kinds %+v (items: %+v)", kinds, *qBoard.Attention)
	}
	if !strings.Contains(pausedDetail, "2 consecutive infrastructure errors") {
		t.Fatalf("expected column_paused event detail, got %q", pausedDetail)
	}

	// Query view="board" with matching since_revision -> changed=false.
	res, qSame := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{
		"view": "board", "since_revision": qBoard.Revision,
	})
	if res.IsError || qSame.Changed == nil || *qSame.Changed {
		t.Fatalf("expected changed=false on matching since_revision, got %+v", qSame)
	}

	// Query search + tag + pagination.
	res, qSearch := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{
		"view": "board", "query": "signoff", "tag": "release", "limit": 1,
	})
	if res.IsError || qSearch.Cards == nil || len(*qSearch.Cards) != 1 || (*qSearch.Cards)[0].ID != cApproval.ID {
		t.Fatalf("search query unexpected: %+v", qSearch)
	}

	// Query view="card" and view="runs".
	res, qCard := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{
		"view": "card", "card_id": cApproval.ID,
	})
	if res.IsError || qCard.Card == nil || qCard.Card.ID != cApproval.ID {
		t.Fatalf("query card failed: %+v", qCard)
	}
	res, qRuns := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{
		"view": "runs", "run_id": "run-1",
	})
	if res.IsError || qRuns.LiveRuns == nil || len(*qRuns.LiveRuns) != 1 || !strings.Contains(qRuns.Log, "go test ./...") {
		t.Fatalf("query runs failed: %+v", qRuns)
	}
	res, qRunsByCard := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{
		"view": "runs", "card_id": cApproval.ID,
	})
	if res.IsError || !strings.Contains(qRunsByCard.Log, "go test ./...") {
		t.Fatalf("query runs by card_id failed: %+v", qRunsByCard)
	}
}

func TestBouncedCardInManualColumnNotMislabeledApproval(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	_, err := h.repo.SaveBoard(t.Context(), domain.Board{
		Columns: []domain.Column{
			{ID: "intake", Label: "Intake", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
			{ID: "ready", Label: "Ready", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
			{ID: "qa", Label: "QA", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, RejectTo: "ready"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := h.repo.CreateCard(t.Context(), domain.CreateCard{Title: "Bounced back", Column: "qa"})
	_, _ = h.repo.MoveCards(t.Context(), domain.MoveCards{
		CardIDs:   []string{c.ID},
		ToColumn:  "ready",
		Author:    domain.AuthorAgent,
		Reason:    "unit tests failed",
		FactStrip: &domain.FactStrip{HeadSHA: "abc123", DiffStat: "3 files changed"},
	})
	res, q := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{"view": "board"})
	if res.IsError || q.Attention == nil {
		t.Fatalf("query failed: %+v", res)
	}
	for _, item := range *q.Attention {
		if item.Kind == "approval" && item.CardID == c.ID {
			t.Fatalf("bounced card in manual column must NOT be labeled approval: %+v", item)
		}
	}
}

func TestChunkedMediaUploadNoteAndStreaming(t *testing.T) {
	dir := t.TempDir()
	uploadDir := filepath.Join(dir, "uploads")
	repo, err := localstore.New(dir, filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	srv, err := tabbymcp.New(tabbymcp.Config{
		Repo: repo, Backend: &stubBackend{}, UploadDir: uploadDir,
		AppHTML: []byte("<!doctype html><html></html>"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close() }()

	// Client WITHOUT io.modelcontextprotocol/ui MUST fail fast on all app_* tools.
	noUI := connectClient(t, srv, false, nil)
	resSyncGate, _ := callToolJSON[tabbymcp.AppSyncOutput](t, noUI, "app_sync", map[string]any{})
	if !resSyncGate.IsError {
		t.Fatal("expected app_sync to fail fast without UI capability")
	}
	resFetchGate, _ := callToolJSON[tabbymcp.AppFetchMediaOutput](t, noUI, "app_fetch_media", map[string]any{"blob_id": "x.mp4"})
	if !resFetchGate.IsError {
		t.Fatal("expected app_fetch_media to fail fast without UI capability")
	}
	resUpGate, _ := callToolJSON[tabbymcp.AppUploadMediaOutput](t, noUI, "app_upload_media", map[string]any{
		"file_name": "demo.mp4", "chunk_index": 0, "total_chunks": 1,
		"chunk_base64": base64.StdEncoding.EncodeToString([]byte("test")),
	})
	if !resUpGate.IsError {
		t.Fatal("expected app_upload_media to fail fast without UI capability")
	}

	uiSess := connectClient(t, srv, true, nil)

	// app_sync initial & unchanged poll.
	res, sync1 := callToolJSON[tabbymcp.AppSyncOutput](t, uiSess, "app_sync", map[string]any{})
	if res.IsError || !sync1.Changed || !sync1.SettingsChanged || sync1.Board == nil || sync1.Workspaces == nil {
		t.Fatalf("initial app_sync failed: %+v %+v", res, sync1)
	}
	res, sync2 := callToolJSON[tabbymcp.AppSyncOutput](t, uiSess, "app_sync", map[string]any{
		"since_revision": sync1.Revision, "since_settings_revision": sync1.SettingsRevision,
	})
	if res.IsError || sync2.Changed || sync2.SettingsChanged {
		t.Fatalf("expected unchanged poll, got %+v", sync2)
	}

	_, created := callToolJSON[tabbymcp.CardOutput](t, uiSess, "tabby_card", map[string]any{
		"action": "create", "title": "Chunked video card",
	})

	// Build a 640 KiB synthetic MP4 and upload in 3 chunks of 256 KiB.
	videoPayload := make([]byte, 640*1024)
	copy(videoPayload, []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'})
	for i := 12; i < len(videoPayload); i++ {
		videoPayload[i] = byte(i % 251)
	}
	const chunkSize = 256 * 1024
	totalChunks := 3
	var uploadID string
	var mediaRef *domain.MediaRef
	for i := range totalChunks {
		start := i * chunkSize
		end := min(start+chunkSize, len(videoPayload))
		args := map[string]any{
			"file_name":    "walkthrough.mp4",
			"chunk_index":  i,
			"total_chunks": totalChunks,
			"chunk_base64": base64.StdEncoding.EncodeToString(videoPayload[start:end]),
		}
		if i > 0 {
			args["upload_id"] = uploadID
		}
		res, out := callToolJSON[tabbymcp.AppUploadMediaOutput](t, uiSess, "app_upload_media", args)
		if res.IsError {
			t.Fatalf("chunk %d failed: %+v", i, res)
		}
		if i == 0 {
			uploadID = out.UploadID
			if uploadID == "" || out.Done {
				t.Fatalf("chunk 0 unexpected output: %+v", out)
			}
		} else if i < totalChunks-1 {
			if out.Done {
				t.Fatalf("chunk %d should not be done", i)
			}
		} else {
			if !out.Done || out.Media == nil || out.Media.MimeType != "video/mp4" || out.Media.SizeBytes != int64(len(videoPayload)) {
				t.Fatalf("final chunk unexpected output: %+v", out)
			}
			mediaRef = out.Media
		}
	}

	// Staging directory must have zero leftover temp files after completion.
	if entries, _ := os.ReadDir(uploadDir); len(entries) != 0 {
		t.Fatalf("expected clean upload staging dir, found %d file(s)", len(entries))
	}

	// Attach uploaded blob via tabby_note.media_blob_ids and verify card summary media_count == 1.
	res, noteOut := callToolJSON[tabbymcp.NoteOutput](t, uiSess, "tabby_note", map[string]any{
		"card_id":        created.Card.ID,
		"body":           "Attached chunked video",
		"media_blob_ids": []string{mediaRef.BlobID},
	})
	if res.IsError || len(noteOut.Event.Media) != 1 || noteOut.Event.Media[0].BlobID != mediaRef.BlobID {
		t.Fatalf("tabby_note media_blob_ids failed: %+v %+v", res, noteOut)
	}
	res, qAfterNote := callToolJSON[tabbymcp.QueryOutput](t, uiSess, "tabby_query", map[string]any{"view": "board"})
	if res.IsError || qAfterNote.Cards == nil || len(*qAfterNote.Cards) != 1 || (*qAfterNote.Cards)[0].MediaCount != 1 {
		t.Fatalf("expected media_count=1 after note attachment, got %+v", qAfterNote.Cards)
	}

	// Stream back across 3 chunks via app_fetch_media and verify exact byte reconstruction.
	res, _ = callToolJSON[tabbymcp.AppFetchMediaOutput](t, uiSess, "app_fetch_media", map[string]any{
		"blob_id": mediaRef.BlobID, "length": 2 * 1024 * 1024,
	})
	if !res.IsError {
		t.Fatal("expected length > 1 MiB to fail fast")
	}
	var reassembled bytes.Buffer
	var offset int64
	chunks := 0
	for {
		res, chunk := callToolJSON[tabbymcp.AppFetchMediaOutput](t, uiSess, "app_fetch_media", map[string]any{
			"blob_id": mediaRef.BlobID, "offset": offset, "length": 262144,
		})
		if res.IsError {
			t.Fatalf("app_fetch_media offset=%d failed: %+v", offset, res)
		}
		raw, err := base64.StdEncoding.DecodeString(chunk.ChunkBase64)
		if err != nil {
			t.Fatalf("decode chunk base64: %v", err)
		}
		reassembled.Write(raw)
		offset += int64(len(raw))
		chunks++
		if chunk.Done {
			break
		}
	}
	if chunks != 3 || !bytes.Equal(reassembled.Bytes(), videoPayload) {
		t.Fatalf("chunked fetch mismatch: chunks=%d equal=%v", chunks, bytes.Equal(reassembled.Bytes(), videoPayload))
	}

	// Nonexistent card_id must fail BEFORE writing any blob (zero orphan blobs!).
	blobsDir := filepath.Join(dir, "blobs")
	beforeBlobs, _ := os.ReadDir(blobsDir)
	pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("01234567")...)
	res, _ = callToolJSON[tabbymcp.NoteOutput](t, uiSess, "tabby_note", map[string]any{
		"card_id": "T-9999", "body": "missing card",
		"media_name": "shot.png", "media_base64": base64.StdEncoding.EncodeToString(pngBytes),
	})
	if !res.IsError {
		t.Fatal("expected missing card to fail")
	}
	afterBlobs, _ := os.ReadDir(blobsDir)
	if len(afterBlobs) != len(beforeBlobs) {
		t.Fatalf("orphan blob leaked on missing card: before=%d after=%d", len(beforeBlobs), len(afterBlobs))
	}

	// Abandoned in-progress upload must be cleaned up by srv.Close().
	res, partial := callToolJSON[tabbymcp.AppUploadMediaOutput](t, uiSess, "app_upload_media", map[string]any{
		"file_name": "abandoned.mp4", "chunk_index": 0, "total_chunks": 2,
		"chunk_base64": base64.StdEncoding.EncodeToString([]byte("partial")),
	})
	if res.IsError || partial.UploadID == "" {
		t.Fatalf("expected partial upload to stage: %+v", res)
	}
	_ = srv.Close()
	if entries, _ := os.ReadDir(uploadDir); len(entries) != 0 {
		t.Fatalf("expected srv.Close() to clean up abandoned temp files, found %d", len(entries))
	}
}

func TestResourcesAndSubscriptions(t *testing.T) {
	h := newTestHarness(t)
	updates := make(chan string, 32)
	sess := connectClient(t, h.srv, true, func(uri string) {
		updates <- uri
	})

	_, created := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create", "title": "Watch me",
	})
	cardURI := "tabby://cards/" + created.Card.ID

	// Read both core resources.
	for _, uri := range []string{"tabby://board", cardURI} {
		res, err := sess.ReadResource(t.Context(), &sdkmcp.ReadResourceParams{URI: uri})
		if err != nil {
			t.Fatalf("ReadResource(%s): %v", uri, err)
		}
		if len(res.Contents) != 1 || !json.Valid([]byte(res.Contents[0].Text)) {
			t.Fatalf("ReadResource(%s) invalid JSON: %+v", uri, res.Contents)
		}
	}

	// Reading an unknown resource URI fails fast.
	if _, err := sess.ReadResource(t.Context(), &sdkmcp.ReadResourceParams{URI: "tabby://unknown"}); err == nil {
		t.Fatal("expected unknown resource read to fail")
	}

	// Subscribe to board and card URIs.
	if err := sess.Subscribe(t.Context(), &sdkmcp.SubscribeParams{URI: "tabby://board"}); err != nil {
		t.Fatalf("Subscribe(board): %v", err)
	}
	if err := sess.Subscribe(t.Context(), &sdkmcp.SubscribeParams{URI: cardURI}); err != nil {
		t.Fatalf("Subscribe(card): %v", err)
	}

	waitUpdates := func(trigger func()) {
		t.Helper()
		seen := map[string]bool{}
		deadline := time.After(3 * time.Second)
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		trigger()
		for len(seen) < 2 {
			select {
			case u := <-updates:
				if u == "tabby://board" || u == cardURI {
					seen[u] = true
				}
			case <-ticker.C:
				trigger()
			case <-deadline:
				t.Fatalf("timed out waiting for resource updates; got %+v", seen)
			}
		}
	}

	// Mutation fires notifications/resources/updated for both.
	waitUpdates(func() {
		callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
			"card_id": created.Card.ID, "body": "Trigger update",
		})
	})

	// Orchestrator OnChange also notifies subscribed board & card URIs!
	waitUpdates(func() {
		h.srv.OnOrchestratorChange()
	})

	if err := sess.Unsubscribe(t.Context(), &sdkmcp.UnsubscribeParams{URI: cardURI}); err != nil {
		t.Fatalf("Unsubscribe: %v", err)
	}
}

func TestStreamableHTTPTransport(t *testing.T) {
	h := newTestHarness(t)
	ts := httptest.NewServer(h.srv.StreamableHTTPHandler())
	defer ts.Close()

	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "http-client", Version: "1.0.0"}, nil)
	sess, err := client.Connect(t.Context(), &sdkmcp.StreamableClientTransport{Endpoint: ts.URL}, nil)
	if err != nil {
		t.Fatalf("HTTP client connect: %v", err)
	}
	defer func() { _ = sess.Close() }()

	res, openOut := callToolJSON[tabbymcp.OpenTabbyOutput](t, sess, "open_tabby", map[string]any{})
	if res.IsError || len(openOut.Board.Columns) == 0 {
		t.Fatalf("HTTP open_tabby failed: %+v %+v", res, openOut)
	}
	res, cardOut := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create", "title": "Created over Streamable HTTP",
	})
	if res.IsError || cardOut.Card == nil || cardOut.Card.ID != "T-0001" {
		t.Fatalf("HTTP tabby_card failed: %+v %+v", res, cardOut)
	}
}

func TestStreamableHTTPHandlerCrossOriginProtection(t *testing.T) {
	h := newTestHarness(t)
	handler := h.srv.StreamableHTTPHandler()

	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`

	// Cross-origin browser request must be rejected with 403 Forbidden.
	evilReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/", strings.NewReader(initBody))
	evilReq.Header.Set("Content-Type", "application/json")
	evilReq.Header.Set("Accept", "application/json, text/event-stream")
	evilReq.Header.Set("Origin", "https://evil.example")
	evilRec := httptest.NewRecorder()
	handler.ServeHTTP(evilRec, evilReq)
	if evilRec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin initialize status = %d, want %d (body: %s)", evilRec.Code, http.StatusForbidden, evilRec.Body.String())
	}

	// Legitimate non-browser request without Origin must succeed.
	okReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/", strings.NewReader(initBody))
	okReq.Header.Set("Content-Type", "application/json")
	okReq.Header.Set("Accept", "application/json, text/event-stream")
	okRec := httptest.NewRecorder()
	handler.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("legitimate initialize status = %d, want %d (body: %s)", okRec.Code, http.StatusOK, okRec.Body.String())
	}
	if okRec.Header().Get("Mcp-Session-Id") == "" {
		t.Fatal("expected Mcp-Session-Id header on legitimate initialize response")
	}
}

func TestWorkflowsMCPConfigSyncAndNotifications(t *testing.T) {
	h := newTestHarness(t)
	updates := make(chan string, 16)
	sess := connectClient(t, h.srv, true, func(uri string) {
		updates <- uri
	})
	if err := sess.Subscribe(t.Context(), &sdkmcp.SubscribeParams{URI: "tabby://board"}); err != nil {
		t.Fatalf("Subscribe(board): %v", err)
	}

	// open_tabby returns the 6 default workflows.
	res, openOut := callToolJSON[tabbymcp.OpenTabbyOutput](t, sess, "open_tabby", map[string]any{})
	if res.IsError || len(openOut.Workflows) != 6 {
		t.Fatalf("expected 6 workflows from open_tabby, got %d err=%+v", len(openOut.Workflows), res)
	}

	// tabby_query(view="board") returns workflows.
	res, qOut := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{"view": "board"})
	if res.IsError || qOut.Workflows == nil || len(*qOut.Workflows) != 6 {
		t.Fatalf("expected 6 workflows from tabby_query, got %+v", qOut.Workflows)
	}

	// tabby_config(action="list_workflows") returns workflows.
	res, listOut := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{"action": "list_workflows"})
	if res.IsError || !listOut.OK || listOut.Workflows == nil || len(*listOut.Workflows) != 6 {
		t.Fatalf("list_workflows failed: %+v %+v", res, listOut)
	}

	// Initial app_sync records revision.
	res, sync0 := callToolJSON[tabbymcp.AppSyncOutput](t, sess, "app_sync", map[string]any{})
	if res.IsError || !sync0.Changed || sync0.Workflows == nil || len(*sync0.Workflows) != 6 {
		t.Fatalf("initial app_sync workflows mismatch: %+v", sync0)
	}

	// save_workflow creates a workflow, bumps board revision, and notifies subscribers.
	res, saveOut := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":         "save_workflow",
		"workflow_name":  "release_check",
		"workflow_title": "Release Check",
		"workflow_body":  "1. Verify changelog and tests.",
	})
	if res.IsError || !saveOut.OK || saveOut.Workflow == nil || saveOut.Workflow.Name != "release_check" || saveOut.Workflows == nil || len(*saveOut.Workflows) != 7 {
		t.Fatalf("save_workflow failed: %+v %+v", res, saveOut)
	}
	if saveOut.Board == nil || saveOut.Board.Revision <= sync0.Revision {
		t.Fatalf("save_workflow should bump revision: %d -> %+v", sync0.Revision, saveOut.Board)
	}

	// app_sync sees Changed=true with updated workflows list!
	res, sync1 := callToolJSON[tabbymcp.AppSyncOutput](t, sess, "app_sync", map[string]any{
		"since_revision":          sync0.Revision,
		"since_settings_revision": sync0.SettingsRevision,
	})
	if res.IsError || !sync1.Changed || sync1.Workflows == nil || len(*sync1.Workflows) != 7 {
		t.Fatalf("app_sync after save_workflow mismatch: %+v", sync1)
	}

	// delete_workflow removes it, bumps board revision again, and app_sync pushes the removal.
	res, delOut := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":        "delete_workflow",
		"workflow_name": "release_check",
	})
	if res.IsError || !delOut.OK || delOut.Workflows == nil || len(*delOut.Workflows) != 6 {
		t.Fatalf("delete_workflow failed: %+v %+v", res, delOut)
	}
	res, sync2 := callToolJSON[tabbymcp.AppSyncOutput](t, sess, "app_sync", map[string]any{
		"since_revision":          sync1.Revision,
		"since_settings_revision": sync1.SettingsRevision,
	})
	if res.IsError || !sync2.Changed || sync2.Workflows == nil || len(*sync2.Workflows) != 6 {
		t.Fatalf("app_sync after delete_workflow mismatch: %+v", sync2)
	}

	// tabby://board resource includes workflows.
	boardRes, err := sess.ReadResource(t.Context(), &sdkmcp.ReadResourceParams{URI: "tabby://board"})
	if err != nil {
		t.Fatalf("ReadResource(tabby://board): %v", err)
	}
	var resPayload map[string]any
	if err := json.Unmarshal([]byte(boardRes.Contents[0].Text), &resPayload); err != nil {
		t.Fatalf("unmarshal board resource: %v", err)
	}
	if wfs, ok := resPayload["workflows"].([]any); !ok || len(wfs) != 6 {
		t.Fatalf("expected 6 workflows in tabby://board resource, got %+v", resPayload["workflows"])
	}

	// Resource update notification was delivered.
	select {
	case uri := <-updates:
		if uri != "tabby://board" {
			t.Fatalf("unexpected notified URI: %q", uri)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("expected tabby://board notification after workflow mutation")
	}
}

func TestTagsMCPConfigSyncAndNotifications(t *testing.T) {
	h := newTestHarness(t)
	updates := make(chan string, 16)
	sess := connectClient(t, h.srv, true, func(uri string) {
		updates <- uri
	})
	if err := sess.Subscribe(t.Context(), &sdkmcp.SubscribeParams{URI: "tabby://board"}); err != nil {
		t.Fatalf("Subscribe(board): %v", err)
	}

	defaultTagCount := len(domain.DefaultTags())
	// open_tabby, tabby_query, tabby_config(list_tags/get), and app_sync start with DefaultTags.
	res, openOut := callToolJSON[tabbymcp.OpenTabbyOutput](t, sess, "open_tabby", map[string]any{})
	if res.IsError || len(openOut.Tags) != defaultTagCount {
		t.Fatalf("expected %d default tags from open_tabby, got %+v err=%+v", defaultTagCount, openOut.Tags, res)
	}
	res, qOut := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{"view": "board"})
	if res.IsError || qOut.Tags == nil || len(*qOut.Tags) != defaultTagCount {
		t.Fatalf("expected %d default tags from tabby_query, got %+v", defaultTagCount, qOut.Tags)
	}
	res, listOut := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{"action": "list_tags"})
	if res.IsError || !listOut.OK || listOut.Tags == nil || len(*listOut.Tags) != defaultTagCount {
		t.Fatalf("list_tags failed: %+v %+v", res, listOut)
	}
	res, sync0 := callToolJSON[tabbymcp.AppSyncOutput](t, sess, "app_sync", map[string]any{})
	if res.IsError || !sync0.Changed || sync0.Tags == nil || len(*sync0.Tags) != defaultTagCount {
		t.Fatalf("initial app_sync tags mismatch: %+v", sync0)
	}

	// Create a card carrying a freeform tag before any tag definitions exist.
	res, cardOut := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create",
		"title":  "Tagged card",
		"tags":   []string{"area/ui"},
	})
	if res.IsError || cardOut.Card == nil {
		t.Fatalf("create card failed: %+v", res)
	}
	// Drain card-creation notification.
	select {
	case <-updates:
	case <-time.After(time.Second):
	}
	res, syncPreTag := callToolJSON[tabbymcp.AppSyncOutput](t, sess, "app_sync", map[string]any{
		"since_revision":          sync0.Revision,
		"since_settings_revision": sync0.SettingsRevision,
	})
	if res.IsError || !syncPreTag.Changed {
		t.Fatalf("app_sync after card create failed: %+v", syncPreTag)
	}

	// save_tag stores normalized metadata including tag_skip_git_gates, bumps revision, returns tag + tags, and notifies subscribers.
	res, saveOut := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":             "save_tag",
		"tag_name":           "Area/UI",
		"tag_color":          "#FFFFFF",
		"tag_background":     "#2563EB",
		"tag_description":    "User interface work",
		"tag_skip_git_gates": true,
	})
	if res.IsError || !saveOut.OK || saveOut.Tag == nil || saveOut.Tags == nil || len(*saveOut.Tags) != defaultTagCount+1 {
		t.Fatalf("save_tag failed: %+v %+v", res, saveOut)
	}
	if saveOut.Tag.Name != "Area/UI" || saveOut.Tag.Color != "#ffffff" || saveOut.Tag.Background != "#2563eb" || saveOut.Tag.Description != "User interface work" || !saveOut.Tag.SkipGitGates {
		t.Fatalf("unexpected saved tag: %+v", saveOut.Tag)
	}
	if saveOut.Board == nil || saveOut.Board.Revision <= syncPreTag.Revision {
		t.Fatalf("save_tag should bump revision: %d -> %+v", syncPreTag.Revision, saveOut.Board)
	}

	// Invalid save_tag fails fast.
	res, _ = callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":    "save_tag",
		"tag_name":  "area/ui",
		"tag_color": "#fff",
	})
	if !res.IsError {
		t.Fatal("expected invalid hex color to fail fast")
	}

	// app_sync sees Changed=true with updated tags.
	res, sync1 := callToolJSON[tabbymcp.AppSyncOutput](t, sess, "app_sync", map[string]any{
		"since_revision":          syncPreTag.Revision,
		"since_settings_revision": syncPreTag.SettingsRevision,
	})
	if res.IsError || !sync1.Changed || sync1.Tags == nil || len(*sync1.Tags) != defaultTagCount+1 || (*sync1.Tags)[0].Name != "Area/UI" {
		t.Fatalf("app_sync after save_tag mismatch: %+v", sync1)
	}

	// tabby://board resource includes tags.
	boardRes, err := sess.ReadResource(t.Context(), &sdkmcp.ReadResourceParams{URI: "tabby://board"})
	if err != nil {
		t.Fatalf("ReadResource(tabby://board): %v", err)
	}
	var resPayload map[string]any
	if err := json.Unmarshal([]byte(boardRes.Contents[0].Text), &resPayload); err != nil {
		t.Fatalf("unmarshal board resource: %v", err)
	}
	if tagsArr, ok := resPayload["tags"].([]any); !ok || len(tagsArr) != defaultTagCount+1 {
		t.Fatalf("expected %d tags in tabby://board resource, got %+v", defaultTagCount+1, resPayload["tags"])
	}

	// delete_tag removes definition, bumps revision, leaves card tag untouched, and app_sync pushes removal.
	res, delOut := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":   "delete_tag",
		"tag_name": "area/ui",
	})
	if res.IsError || !delOut.OK || delOut.Tags == nil || len(*delOut.Tags) != defaultTagCount {
		t.Fatalf("delete_tag failed: %+v %+v", res, delOut)
	}
	res, sync2 := callToolJSON[tabbymcp.AppSyncOutput](t, sess, "app_sync", map[string]any{
		"since_revision":          sync1.Revision,
		"since_settings_revision": sync1.SettingsRevision,
	})
	if res.IsError || !sync2.Changed || sync2.Tags == nil || len(*sync2.Tags) != defaultTagCount {
		t.Fatalf("app_sync after delete_tag mismatch: %+v", sync2)
	}

	// Card still carries its tag untouched.
	res, qCard := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{
		"view":    "card",
		"card_id": cardOut.Card.ID,
	})
	if res.IsError || qCard.Card == nil || len(qCard.Card.Tags) != 1 || qCard.Card.Tags[0] != "area/ui" {
		t.Fatalf("card tag should remain untouched after delete_tag: %+v", qCard.Card)
	}

	// Resource update notification was delivered.
	select {
	case uri := <-updates:
		if uri != "tabby://board" {
			t.Fatalf("unexpected notified URI: %q", uri)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("expected tabby://board notification after tag mutation")
	}
}

func resultText(t *testing.T, res *sdkmcp.CallToolResult) string {
	t.Helper()
	if len(res.Content) == 0 {
		t.Fatalf("expected non-empty Content in tool result: %+v", res)
	}
	tc, ok := res.Content[0].(*sdkmcp.TextContent)
	if !ok {
		t.Fatalf("expected TextContent at Content[0], got %T", res.Content[0])
	}
	if len(tc.Text) >= mcpui.MaxToolResultBytes {
		t.Fatalf("plainText size %d exceeds MaxToolResultBytes (%d)", len(tc.Text), mcpui.MaxToolResultBytes)
	}
	return tc.Text
}

func TestReadablePlainTextForAllReadTools(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	wsRoot := t.TempDir()
	wsPaint := filepath.Join(wsRoot, "paint-studio")
	wsDemo := filepath.Join(wsRoot, "tabby-demo")
	for _, dir := range []string{wsPaint, wsDemo} {
		if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cols := domain.DefaultColumns()
	for i := range cols {
		if cols[i].ID == "in_progress" {
			cols[i].Model = "gemini-4-neon"
			cols[i].Gates = []domain.GateCmd{{Name: "unit-tests", Command: "go test ./..."}}
		}
	}
	res, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":          "update",
		"theme":           "dark",
		"default_model":   "gemini-4-neon",
		"workspace_roots": []string{wsRoot},
		"columns":         cols,
	})
	if res.IsError {
		t.Fatalf("config update failed: %+v", res)
	}

	res, _ = callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":          "save_tag",
		"tag_name":        "bug",
		"tag_color":       "#ffffff",
		"tag_background":  "#dc2626",
		"tag_description": "Defect report",
	})
	if res.IsError {
		t.Fatalf("save_tag failed: %+v", res)
	}

	res, _ = callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":         "save_workflow",
		"workflow_name":  "custom_check",
		"workflow_title": "Custom Check",
		"workflow_body":  "1. Run smoke checks before shipping.",
	})
	if res.IsError {
		t.Fatalf("save_workflow failed: %+v", res)
	}

	card, err := h.repo.CreateCard(t.Context(), domain.CreateCard{
		Title:       "Fix canvas zoom",
		Description: "- [x] Reproduce zoom glitch\n- [ ] Add regression test",
		Column:      "in_progress",
		Environment: &domain.Environment{Path: wsPaint, Mode: domain.EnvModeWorktree},
		Tags:        []string{"bug", "project:paint-studio"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Attach FactStrip, active claim, media note, and 27 comment events to verify 25-event window.
	_, err = h.repo.UpdateCard(t.Context(), domain.UpdateCard{
		ID: card.ID,
		FactStrip: &domain.FactStrip{
			HeadSHA:  "abc1234",
			DiffStat: "3 files changed, 42 insertions(+)",
			GateResults: []domain.GateResult{
				{Name: "unit-tests", Passed: true, ExitCode: 0},
				{Name: "lint", Passed: false, ExitCode: 1, OutputTail: "unused variable foo"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("01234567")...)
	res, _ = callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":      card.ID,
		"body":         "Attached proof screenshot",
		"media_name":   "zoom-proof.png",
		"media_base64": base64.StdEncoding.EncodeToString(pngBytes),
	})
	if res.IsError {
		t.Fatalf("tabby_note failed: %+v", res)
	}

	for i := 1; i <= 27; i++ {
		_, err := h.repo.AppendEvent(t.Context(), card.ID, domain.Event{
			Author: domain.AuthorAgent,
			Kind:   "commented",
			Body:   "Progress note #" + string(rune('A'+(i-1)%26)) + " " + strings.Repeat("x", 4),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = h.repo.AppendEvent(t.Context(), card.ID, domain.Event{
		Author: domain.AuthorAgent,
		Kind:   "commented",
		Body:   "LATEST_MARKER_EVENT",
	})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	_, err = h.repo.ClaimCard(t.Context(), card.ID, domain.RunLease{
		RunID:     "run-42",
		ColumnID:  "in_progress",
		Backend:   "stub-backend",
		ClaimedAt: now,
		ExpiresAt: now.Add(5 * time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Escalated second card so attention queue is non-empty.
	escCard, err := h.repo.CreateCard(t.Context(), domain.CreateCard{
		Title:  "Flaky worker",
		Column: "qa",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.repo.AppendEvent(t.Context(), escCard.ID, domain.Event{
		Author: domain.AuthorAgent, Kind: "escalated", FromCol: "qa", Body: "Exceeded max retries",
	})
	if err != nil {
		t.Fatal(err)
	}

	h.orch.liveRuns = []domain.LiveRun{{
		RunID:          "run-42",
		CardID:         card.ID,
		ColumnID:       "in_progress",
		StartedAt:      now,
		LastActivityAt: now,
		LastMessage:    "running go test ./...",
	}}
	bigLog := "OLD_PREFIX_LINE\n" + strings.Repeat("log line padding 0123456789abcdef\n", 400) + "TAIL_END_MARKER\n"
	h.orch.logs["run-42"] = bigLog

	// 1. tabby_query(view="board")
	res, _ = callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{"view": "board"})
	if res.IsError {
		t.Fatalf("query board failed: %+v", res)
	}
	boardText := resultText(t, res)
	for _, want := range []string{
		"Board revision ",
		"2 card(s) matched (showing 2 of 2)",
		"1 attention item(s), 1 active run(s)",
		"## Columns",
		"in_progress | Execute | automatic/play | 1 | in_progress | ready",
		"## Attention",
		"[escalated]",
		"Exceeded max retries",
		"## Live Runs",
		"run=run-42: running go test ./...",
		"## Cards",
		card.ID + " [in_progress] Fix canvas zoom (env: paint-studio (worktree); tags: bug, project:paint-studio; status: running",
	} {
		if !strings.Contains(boardText, want) {
			t.Errorf("board text missing %q\ngot:\n%s", want, boardText)
		}
	}

	// 2. tabby_query(view="card")
	res, _ = callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{"view": "card", "card_id": card.ID})
	if res.IsError {
		t.Fatalf("query card failed: %+v", res)
	}
	cardText := resultText(t, res)
	for _, want := range []string{
		"# " + card.ID + ": Fix canvas zoom",
		"Environment: " + wsPaint + " (worktree)",
		"Tags: bug, project:paint-studio",
		"Active Run: run-42",
		"Fact Strip: head_sha=abc1234 | diff_stat=3 files changed, 42 insertions(+)",
		"- unit-tests: pass (exit 0)",
		"- lint: fail (exit 1): unused variable foo",
		"zoom-proof.png",
		"## Description",
		"- [x] Reproduce zoom glitch",
		"## Events",
		"Showing most recent 25 of ",
		"LATEST_MARKER_EVENT",
	} {
		if !strings.Contains(cardText, want) {
			t.Errorf("card text missing %q\ngot:\n%s", want, cardText)
		}
	}
	if strings.Contains(cardText, "Attached proof screenshot") {
		t.Errorf("expected oldest events outside most recent 25 to be omitted from card text:\n%s", cardText)
	}

	// 3. tabby_query(view="runs") with >8 KiB log tailing
	res, _ = callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{"view": "runs", "run_id": "run-42"})
	if res.IsError {
		t.Fatalf("query runs failed: %+v", res)
	}
	runsText := resultText(t, res)
	for _, want := range []string{
		"1 active run(s):",
		"run_id=run-42",
		"card=" + card.ID,
		"column=in_progress",
		"last_message=running go test ./...",
		"## Run Log",
		"[... log truncated to last 8 KiB ...]",
		"TAIL_END_MARKER",
	} {
		if !strings.Contains(runsText, want) {
			t.Errorf("runs text missing %q\ngot:\n%s", want, runsText)
		}
	}
	if strings.Contains(runsText, "OLD_PREFIX_LINE") {
		t.Errorf("expected log prefix older than 8 KiB tail to be truncated")
	}

	// 4. tabby_config(action="get")
	res, _ = callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{"action": "get"})
	if res.IsError {
		t.Fatalf("config get failed: %+v", res)
	}
	cfgText := resultText(t, res)
	for _, want := range []string{
		"Theme: dark",
		"Locked: true",
		"Default model: gemini-4-neon",
		"Excluded release workspaces: (none)",
		"Workspace roots: " + wsRoot,
		"Discovered workspaces (2):",
		"paint-studio",
		"tabby-demo",
		"## Columns (7)",
		"### in_progress",
		"- id: in_progress | label: Execute | mode: automatic | state: play",
		"- marks_done: false | requires_approval: false",
		"- workflow: in_progress | model: gemini-4-neon | reject_to: ready",
		"- max_retries: 5 | max_parallel: 0 | idle_timeout_sec: 0 | hard_timeout_sec: 0",
		"- require_diff: true | require_clean_git: true | auto_merge: false",
		"  - name: unit-tests",
		"    command: go test ./...",
		"    timeout: 0",
		"- prompt: (none)",
		"## Workflows (",
		"- custom_check: Custom Check",
		"## Tags (",
		"- bug: #ffffff/#dc2626 - Defect report",
	} {
		if !strings.Contains(cfgText, want) {
			t.Errorf("config get text missing %q\ngot:\n%s", want, cfgText)
		}
	}

	// 5. tabby_config(action="list_workflows")
	res, _ = callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{"action": "list_workflows"})
	if res.IsError {
		t.Fatalf("list_workflows failed: %+v", res)
	}
	wfText := resultText(t, res)
	for _, want := range []string{
		"## custom_check: Custom Check",
		"1. Run smoke checks before shipping.",
		"## in_progress: Implementation",
	} {
		if !strings.Contains(wfText, want) {
			t.Errorf("list_workflows text missing %q\ngot:\n%s", want, wfText)
		}
	}

	// 6. tabby_config(action="list_tags")
	res, _ = callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{"action": "list_tags"})
	if res.IsError {
		t.Fatalf("list_tags failed: %+v", res)
	}
	tagText := resultText(t, res)
	if !strings.Contains(tagText, "- bug | color: #ffffff | background: #dc2626 | description: Defect report") {
		t.Errorf("list_tags text unexpected:\n%s", tagText)
	}
	if !strings.Contains(tagText, "- no-code |") || !strings.Contains(tagText, "skip_git_gates: true") {
		t.Errorf("expected no-code to report skip_git_gates: true in list_tags text:\n%s", tagText)
	}

	// 7. Board query >50 cards cap & truncation hint
	t.Run("board_50_card_cap", func(t *testing.T) {
		h2 := newTestHarness(t)
		s2 := connectClient(t, h2.srv, true, nil)
		for i := range 55 {
			if _, err := h2.repo.CreateCard(t.Context(), domain.CreateCard{
				Title: "Card item",
			}); err != nil {
				t.Fatalf("create card %d: %v", i, err)
			}
		}
		res, out := callToolJSON[tabbymcp.QueryOutput](t, s2, "tabby_query", map[string]any{"view": "board"})
		if res.IsError || out.Cards == nil || len(*out.Cards) != 55 {
			t.Fatalf("expected structuredContent to keep all 55 cards, got %+v", out.Cards)
		}
		txt := resultText(t, res)
		if !strings.Contains(txt, "55 card(s) matched (showing 50 of 55)") {
			t.Errorf("missing 50-of-55 header:\n%s", txt)
		}
		if !strings.Contains(txt, "Showing first 50 of 55 cards; filter by column, tag, query, or pass limit/offset to page.") {
			t.Errorf("missing truncation guidance:\n%s", txt)
		}

		resPaged, outPaged := callToolJSON[tabbymcp.QueryOutput](t, s2, "tabby_query", map[string]any{
			"view": "board", "limit": 10, "offset": 5,
		})
		if resPaged.IsError || outPaged.Cards == nil || len(*outPaged.Cards) != 10 {
			t.Fatalf("expected 10 paged cards, got %+v", outPaged.Cards)
		}
		pagedTxt := resultText(t, resPaged)
		if !strings.Contains(pagedTxt, "55 card(s) matched (showing 10 of 55)") {
			t.Errorf("missing 10-of-55 header:\n%s", pagedTxt)
		}
		if strings.Contains(pagedTxt, "Showing first 50 of") {
			t.Errorf("unexpected 50-card truncation hint when limit was passed:\n%s", pagedTxt)
		}

		resOverflow, outOverflow := callToolJSON[tabbymcp.QueryOutput](t, s2, "tabby_query", map[string]any{
			"view": "board", "limit": math.MaxInt, "offset": 1,
		})
		if resOverflow.IsError || outOverflow.Cards == nil || len(*outOverflow.Cards) != 54 {
			t.Fatalf("expected 54 paged cards on overflow limit, got error=%v cards=%+v", resOverflow.IsError, outOverflow.Cards)
		}
	})
}

func TestNoteMediaPath(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	wsDir := t.TempDir()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("sensitive-data"), 0o600); err != nil {
		t.Fatal(err)
	}

	mp4Path := filepath.Join(wsDir, "demo-clip.mp4")
	mp4Data := make([]byte, 4096)
	copy(mp4Data, []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'})
	if err := os.WriteFile(mp4Path, mp4Data, 0o600); err != nil {
		t.Fatal(err)
	}

	// Regression security tests (before workspace_roots is configured):
	// 1. Card creation with any environment path fails closed when workspace_roots is empty.
	emptyRootsRes, _ := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create", "title": "Premature env card",
		"environment": map[string]any{"path": wsDir, "mode": "worktree"},
	})
	if !emptyRootsRes.IsError {
		t.Fatalf("expected creating card with environment while workspace_roots is empty to fail closed, got %+v", emptyRootsRes)
	}
	rootCreateRes, _ := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create", "title": "Root workspace card",
		"environment": map[string]any{"path": string(filepath.Separator), "mode": "folder"},
	})
	if !rootCreateRes.IsError {
		t.Fatalf("expected creating card with filesystem root environment to fail, got %+v", rootCreateRes)
	}

	_, unboundCard := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create", "title": "Unbound card without workspace",
	})

	// 2. media_path fails when board workspace_roots is empty.
	res, _ := callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":    unboundCard.Card.ID,
		"body":       "empty board workspace_roots",
		"media_path": mp4Path,
	})
	if !res.IsError || !strings.Contains(resultText(t, res), "no valid workspace_roots are configured") {
		t.Fatalf("expected missing workspace_roots error, got %+v", res)
	}

	// 3. Board workspace_roots containing only filesystem root "/" is rejected.
	cfgRootRes, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update", "workspace_roots": []string{string(filepath.Separator)},
	})
	if !cfgRootRes.IsError {
		t.Fatalf("expected tabby_config to reject filesystem root in workspace_roots, got %+v", cfgRootRes)
	}
	res, _ = callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":    unboundCard.Card.ID,
		"body":       "root in workspace_roots",
		"media_path": outsideFile,
	})
	if !res.IsError || !strings.Contains(resultText(t, res), "no valid workspace_roots are configured") {
		t.Fatalf("expected root workspace_roots to be rejected, got %+v", res)
	}

	// 4. Board workspace_roots containing a symlink to "/" is rejected.
	rootSymlink := filepath.Join(t.TempDir(), "root-link")
	if err := os.Symlink(string(filepath.Separator), rootSymlink); err != nil {
		t.Fatal(err)
	}
	callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update", "workspace_roots": []string{rootSymlink},
	})
	res, _ = callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":    unboundCard.Card.ID,
		"body":       "symlink to root in workspace_roots",
		"media_path": outsideFile,
	})
	if !res.IsError || !strings.Contains(resultText(t, res), "no valid workspace_roots are configured") {
		t.Fatalf("expected symlink-to-root workspace_roots to be rejected, got %+v", res)
	}

	// Configure valid board workspace_roots for legitimate media_path operations.
	callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update", "workspace_roots": []string{wsDir},
	})
	_, created := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create", "title": "Video proof card",
		"environment": map[string]any{"path": wsDir, "mode": "worktree"},
	})

	// Valid MP4 file attached via media_path.
	res, noteOut := callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":    created.Card.ID,
		"body":       "Attached demo video from disk",
		"media_path": mp4Path,
	})
	if res.IsError || len(noteOut.Event.Media) != 1 {
		t.Fatalf("media_path note failed: %+v %+v", res, noteOut)
	}
	ref := noteOut.Event.Media[0]
	if ref.FileName != "demo-clip.mp4" || ref.MimeType != "video/mp4" || ref.SizeBytes != int64(len(mp4Data)) {
		t.Fatalf("unexpected MediaRef from media_path: %+v", ref)
	}

	// Custom media_name overrides filepath.Base(media_path).
	res, namedOut := callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":    created.Card.ID,
		"body":       "",
		"media_path": mp4Path,
		"media_name": "custom-showcase.mp4",
	})
	if res.IsError || len(namedOut.Event.Media) != 1 || namedOut.Event.Media[0].FileName != "custom-showcase.mp4" {
		t.Fatalf("media_path with media_name failed: %+v %+v", res, namedOut)
	}

	// Missing file fails fast.
	res, _ = callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":    created.Card.ID,
		"body":       "missing",
		"media_path": filepath.Join(wsDir, "does-not-exist.mp4"),
	})
	if !res.IsError || !strings.Contains(resultText(t, res), "does not exist") {
		t.Fatalf("expected missing file error, got %+v", res)
	}

	// Directory path fails fast.
	res, _ = callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":    created.Card.ID,
		"body":       "dir",
		"media_path": wsDir,
	})
	if !res.IsError || !strings.Contains(resultText(t, res), "is a directory") {
		t.Fatalf("expected directory error, got %+v", res)
	}

	// Empty 0-byte file fails fast.
	emptyPath := filepath.Join(wsDir, "empty.mp4")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	res, _ = callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":    created.Card.ID,
		"body":       "empty",
		"media_path": emptyPath,
	})
	if !res.IsError || !strings.Contains(resultText(t, res), "empty") {
		t.Fatalf("expected empty file error, got %+v", res)
	}

	// Large (>25 MiB) file streams cleanly via media_path without arbitrary size caps.
	hugePath := filepath.Join(wsDir, "large-demo.mp4")
	hf, err := os.Create(hugePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hf.Write([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'}); err != nil {
		_ = hf.Close()
		t.Fatal(err)
	}
	if err := hf.Truncate(26 << 20); err != nil {
		_ = hf.Close()
		t.Fatal(err)
	}
	_ = hf.Close()
	res, hugeOut := callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":    created.Card.ID,
		"body":       "large video",
		"media_path": hugePath,
	})
	if res.IsError || len(hugeOut.Event.Media) != 1 || hugeOut.Event.Media[0].SizeBytes != 26<<20 {
		t.Fatalf("expected large video to stream cleanly, res=%+v out=%+v", res, hugeOut)
	}

	// Nonexistent card_id must not leak orphan blobs from media_path.
	blobsDir := filepath.Join(h.dir, "blobs")
	beforeBlobs, _ := os.ReadDir(blobsDir)
	res, _ = callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":    "T-9999",
		"body":       "missing card",
		"media_path": mp4Path,
	})
	if !res.IsError {
		t.Fatal("expected missing card to fail")
	}
	afterBlobs, _ := os.ReadDir(blobsDir)
	if len(afterBlobs) != len(beforeBlobs) {
		t.Fatalf("orphan blob leaked on missing card: before=%d after=%d", len(beforeBlobs), len(afterBlobs))
	}

	// Regression security tests (with workspace_roots configured):
	// 1. Path traversal outside workspace boundary fails.
	res, _ = callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":    created.Card.ID,
		"body":       "traverse",
		"media_path": outsideFile,
	})
	if !res.IsError || !strings.Contains(resultText(t, res), "outside allowed workspace boundaries") {
		t.Fatalf("expected outside workspace error for %q, got %+v", outsideFile, res)
	}

	// 2. Relative traversal sequence (..) outside workspace fails.
	relEscape := filepath.Join(wsDir, "../../etc/passwd")
	res, _ = callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":    created.Card.ID,
		"body":       "traversal escape",
		"media_path": relEscape,
	})
	if !res.IsError || !strings.Contains(resultText(t, res), "outside allowed workspace boundaries") {
		t.Fatalf("expected outside workspace error for relative escape %q, got %+v", relEscape, res)
	}

	// 3. Symlink inside workspace pointing to outside target fails.
	symlinkPath := filepath.Join(wsDir, "escape-link.txt")
	if err := os.Symlink(outsideFile, symlinkPath); err != nil {
		t.Fatal(err)
	}
	res, _ = callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":    created.Card.ID,
		"body":       "symlink escape",
		"media_path": symlinkPath,
	})
	if !res.IsError || !strings.Contains(resultText(t, res), "outside allowed workspace boundaries") {
		t.Fatalf("expected outside workspace error for symlink escape, got %+v", res)
	}

	// 4. Board with workspace_roots configured allows unbound card to attach files from that root.
	res, boardRootOut := callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":    unboundCard.Card.ID,
		"body":       "attached via board root",
		"media_path": mp4Path,
	})
	if res.IsError || len(boardRootOut.Event.Media) != 1 {
		t.Fatalf("expected success with board workspace_roots, got %+v", res)
	}

	// 5. Re-attaching a suffixed showcase via tabby_note normalizes to existing canonical showcase.mp4.
	res, firstShowcase := callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":    created.Card.ID,
		"body":       "initial execute showcase",
		"media_path": mp4Path,
		"media_name": "showcase.mp4",
	})
	if res.IsError || len(firstShowcase.Event.Media) != 1 || firstShowcase.Event.Media[0].FileName != "showcase.mp4" {
		t.Fatalf("initial showcase attach failed: %+v %+v", res, firstShowcase)
	}
	res, qaShowcase := callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":    created.Card.ID,
		"body":       "re-recorded qa showcase",
		"media_path": mp4Path,
		"media_name": "showcase_qa.mp4",
	})
	if res.IsError || len(qaShowcase.Event.Media) != 1 || qaShowcase.Event.Media[0].FileName != "showcase.mp4" {
		t.Fatalf("expected showcase_qa.mp4 normalized to showcase.mp4, got res=%+v out=%+v", res, qaShowcase)
	}
	if !strings.Contains(resultText(t, res), "Normalized") {
		t.Errorf("expected normalization note in tabby_note response, got: %s", resultText(t, res))
	}
}

func TestColdAgentSchemasPopulated(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	listed, err := sess.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	byName := make(map[string]*sdkmcp.Tool, len(listed.Tools))
	for _, tool := range listed.Tools {
		byName[tool.Name] = tool
	}

	modelTools := []string{"open_tabby", "tabby_query", "tabby_card", "tabby_note", "tabby_config"}
	for _, name := range modelTools {
		tool := byName[name]
		if tool == nil {
			t.Fatalf("missing tool %q", name)
		}
		if strings.TrimSpace(tool.Description) == "" {
			t.Fatalf("tool %q has empty description", name)
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("marshal schema %q: %v", name, err)
		}
		var schema struct {
			Properties map[string]struct {
				Description string `json:"description"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatalf("unmarshal schema %q: %v", name, err)
		}
		if len(schema.Properties) == 0 {
			t.Fatalf("tool %q has no schema properties", name)
		}
		for prop, meta := range schema.Properties {
			if strings.TrimSpace(meta.Description) == "" {
				t.Errorf("tool %q property %q is missing a jsonschema description", name, prop)
			}
		}
		if name == "tabby_note" {
			if _, ok := schema.Properties["media_path"]; !ok {
				t.Errorf("tabby_note schema missing media_path property")
			}
			if !strings.Contains(tool.Description, "showcase.mp4") {
				t.Errorf("tabby_note description missing canonical showcase filename showcase.mp4: %s", tool.Description)
			}
		}
		if name == "tabby_config" {
			if _, ok := schema.Properties["storage"]; !ok {
				t.Errorf("tabby_config schema missing storage property")
			}
			if _, ok := schema.Properties["approved"]; !ok {
				t.Errorf("tabby_config schema missing approved property")
			}
			if _, ok := schema.Properties["column_patch"]; !ok {
				t.Errorf("tabby_config schema missing column_patch property")
			}
		}
	}
}

func TestBoardLockCreateAndReorderColumns(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, false, nil)

	// Locked by default: create_column and reorder_columns must fail cleanly.
	res, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "create_column",
		"column": map[string]any{"id": "staging", "label": "Staging", "mode": "manual"},
	})
	if !res.IsError || !strings.Contains(resultText(t, res), "locked") {
		t.Fatalf("expected locked error on create_column, got %+v", res)
	}

	// Unlock board.
	res, unlockOut := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update",
		"locked": false,
	})
	if res.IsError || unlockOut.Board == nil || unlockOut.Board.IsLocked() {
		t.Fatalf("expected unlocked board, got %+v", unlockOut)
	}

	// Insert new column in the middle (index 2).
	res, createOut := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":          "create_column",
		"column_position": 2,
		"column":          map[string]any{"id": "design_review", "label": "Design Review", "mode": "manual"},
	})
	if res.IsError || createOut.Board == nil {
		t.Fatalf("create_column failed: %+v", res)
	}
	if createOut.Board.Columns[2].ID != "design_review" {
		t.Fatalf("expected design_review at index 2, got %q", createOut.Board.Columns[2].ID)
	}

	// Reorder columns programmatically: move design_review to index 1.
	ids := make([]string, len(createOut.Board.Columns))
	for i, c := range createOut.Board.Columns {
		ids[i] = c.ID
	}
	ids[1], ids[2] = ids[2], ids[1]
	res, reorderOut := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":     "reorder_columns",
		"column_ids": ids,
	})
	if res.IsError || reorderOut.Board == nil {
		t.Fatalf("reorder_columns failed: %+v", res)
	}
	if reorderOut.Board.Columns[1].ID != "design_review" {
		t.Fatalf("expected design_review at index 1 after reorder, got %q", reorderOut.Board.Columns[1].ID)
	}

	// Re-lock and confirm reorder is blocked again.
	res, lockOut := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update",
		"locked": true,
	})
	if res.IsError || lockOut.Board == nil || !lockOut.Board.IsLocked() {
		t.Fatalf("expected locked board, got %+v", lockOut)
	}
	res, _ = callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":     "reorder_columns",
		"column_ids": ids,
	})
	if !res.IsError || !strings.Contains(resultText(t, res), "locked") {
		t.Fatalf("expected locked error on reorder_columns, got %+v", res)
	}
}

func TestSubscriptionValidationAndCaps(t *testing.T) {
	h := newTestHarness(t)
	connectSyncClient := func() *sdkmcp.ClientSession {
		t.Helper()
		ctx := t.Context()
		st, ct := sdkmcp.NewInMemoryTransports()
		if _, err := h.srv.MCPServer().Connect(ctx, st, nil); err != nil {
			t.Fatalf("server connect: %v", err)
		}
		client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "sub-test-client", Version: "1.0.0"}, nil)
		sess, err := client.Connect(ctx, ct, &sdkmcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
		if err != nil {
			t.Fatalf("client connect: %v", err)
		}
		t.Cleanup(func() { _ = sess.Close() })
		return sess
	}
	sess := connectSyncClient()

	// Subscribing to non-existent cards and invalid/whitespace-padded URIs must fail.
	for _, badURI := range []string{
		"tabby://unknown",
		" tabby://board",
		"tabby://board ",
		"tabby://cards/nonexistent-000001",
		"tabby://cards/../secret",
	} {
		if err := sess.Subscribe(t.Context(), &sdkmcp.SubscribeParams{URI: badURI}); err == nil {
			t.Fatalf("expected Subscribe(%q) to fail", badURI)
		}
	}

	// Create 129 cards so we can exercise per-session (128) and global (1024) caps.
	cardURIs := make([]string, 129)
	for i := range cardURIs {
		card, err := h.repo.CreateCard(t.Context(), domain.CreateCard{
			Title: fmt.Sprintf("Sub card %d", i),
		})
		if err != nil {
			t.Fatalf("CreateCard(%d): %v", i, err)
		}
		cardURIs[i] = "tabby://cards/" + card.ID
	}

	// Whitespace-padded URI for an existing card must also fail.
	if err := sess.Subscribe(t.Context(), &sdkmcp.SubscribeParams{URI: cardURIs[0] + " "}); err == nil {
		t.Fatalf("expected Subscribe with trailing space to fail")
	}

	// Fill up to the per-session cap: tabby://board + 127 cards = 128 subscriptions.
	if err := sess.Subscribe(t.Context(), &sdkmcp.SubscribeParams{URI: "tabby://board"}); err != nil {
		t.Fatalf("Subscribe(board): %v", err)
	}
	for i := range 127 {
		if err := sess.Subscribe(t.Context(), &sdkmcp.SubscribeParams{URI: cardURIs[i]}); err != nil {
			t.Fatalf("Subscribe(%d): %v", i, err)
		}
	}

	// Re-subscribing to an already-subscribed URI at the cap is idempotent.
	if err := sess.Subscribe(t.Context(), &sdkmcp.SubscribeParams{URI: cardURIs[0]}); err != nil {
		t.Fatalf("idempotent re-Subscribe failed: %v", err)
	}

	// 129th distinct subscription in the same session must be rejected.
	if err := sess.Subscribe(t.Context(), &sdkmcp.SubscribeParams{URI: cardURIs[127]}); err == nil {
		t.Fatal("expected per-session subscription limit error")
	}

	// Unsubscribing one URI frees a slot for a new subscription.
	if err := sess.Unsubscribe(t.Context(), &sdkmcp.UnsubscribeParams{URI: cardURIs[0]}); err != nil {
		t.Fatalf("Unsubscribe: %v", err)
	}
	if err := sess.Subscribe(t.Context(), &sdkmcp.SubscribeParams{URI: cardURIs[127]}); err != nil {
		t.Fatalf("Subscribe after Unsubscribe failed: %v", err)
	}

	// Fill remaining global capacity across 7 more sessions (total 8 * 128 = 1024).
	extraSessions := make([]*sdkmcp.ClientSession, 7)
	for sIdx := range extraSessions {
		es := connectSyncClient()
		extraSessions[sIdx] = es
		if err := es.Subscribe(t.Context(), &sdkmcp.SubscribeParams{URI: "tabby://board"}); err != nil {
			t.Fatalf("session %d Subscribe(board): %v", sIdx, err)
		}
		for i := range 127 {
			if err := es.Subscribe(t.Context(), &sdkmcp.SubscribeParams{URI: cardURIs[i]}); err != nil {
				t.Fatalf("session %d Subscribe(%d): %v", sIdx, i, err)
			}
		}
	}

	// 9th session must hit the global subscription cap (1024).
	overflowSess := connectSyncClient()
	if err := overflowSess.Subscribe(t.Context(), &sdkmcp.SubscribeParams{URI: "tabby://board"}); err == nil {
		t.Fatal("expected global subscription limit error")
	}

	// Closing one session prunes its subscriptions so a new session can subscribe.
	if err := extraSessions[0].Close(); err != nil {
		t.Fatalf("close extra session: %v", err)
	}
	// Wait briefly for server session cleanup to observe closed transport.
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := overflowSess.Subscribe(t.Context(), &sdkmcp.SubscribeParams{URI: "tabby://board"})
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected Subscribe to succeed after closing another session, last err: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestConfigGCBlobs(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, false, nil)

	// Create two cards and upload a kept blob and an orphan blob.
	res, c1 := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create", "title": "Keep Blob Card",
	})
	if res.IsError || c1.Card == nil {
		t.Fatalf("create card 1 failed: %+v", res)
	}
	keepRef, err := h.repo.PutBlob(t.Context(), "keep.txt", strings.NewReader("referenced blob"))
	if err != nil {
		t.Fatalf("PutBlob keep: %v", err)
	}
	res, _ = callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id": c1.Card.ID, "body": "attach keep", "media_blob_ids": []string{keepRef.BlobID},
	})
	if res.IsError {
		t.Fatalf("tabby_note failed: %+v", res)
	}

	orphanRef, err := h.repo.PutBlob(t.Context(), "orphan.txt", strings.NewReader("unreferenced orphan blob"))
	if err != nil {
		t.Fatalf("PutBlob orphan: %v", err)
	}

	// Negative grace_window_sec must return a tool error.
	res, _ = callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "gc_blobs", "grace_window_sec": -1,
	})
	if !res.IsError {
		t.Fatal("expected error for negative grace_window_sec")
	}

	// Default grace window skips the fresh orphan blob.
	res, gcDefault := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "gc_blobs",
	})
	if res.IsError || gcDefault.BlobGC == nil {
		t.Fatalf("gc_blobs default failed: %+v %+v", res, gcDefault)
	}
	if gcDefault.BlobGC.ScannedBlobs != 2 || gcDefault.BlobGC.ReferencedBlobs != 1 || gcDefault.BlobGC.GraceSkipped != 1 || gcDefault.BlobGC.DeletedBlobs != 0 {
		t.Fatalf("unexpected default gc_blobs result: %+v", gcDefault.BlobGC)
	}

	// grace_window_sec: 0 reclaims the orphan while preserving the referenced blob.
	res, gcNow := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "gc_blobs", "grace_window_sec": 0,
	})
	if res.IsError || gcNow.BlobGC == nil {
		t.Fatalf("gc_blobs grace=0 failed: %+v %+v", res, gcNow)
	}
	if gcNow.BlobGC.DeletedBlobs != 1 || gcNow.BlobGC.ReferencedBlobs != 1 || gcNow.BlobGC.ReclaimedBytes <= 0 {
		t.Fatalf("unexpected immediate gc_blobs result: %+v", gcNow.BlobGC)
	}
	if _, err := h.repo.StatBlob(t.Context(), keepRef.BlobID); err != nil {
		t.Fatalf("expected kept blob preserved: %v", err)
	}
	if _, err := h.repo.StatBlob(t.Context(), orphanRef.BlobID); err == nil {
		t.Fatalf("expected orphan blob deleted")
	}
}

func TestRetryRunEscalatedQARoutesToRejectToAndKeepsBlockedInPlace(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	// Configure pipeline: backlog -> execute (auto) -> qa (auto, max_retries=2, reject_to=execute) -> done.
	if _, err := h.repo.SaveBoard(t.Context(), domain.Board{
		Columns: []domain.Column{
			{ID: "backlog", Label: "Backlog", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
			{ID: "execute", Label: "Execute", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, MaxRetries: 3},
			{ID: "qa", Label: "QA", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, MaxRetries: 2, RejectTo: "execute"},
			{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
		},
	}); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}

	// Create 3 cards in QA:
	// 1) retryLimitCard: hits max_retries via QA rejection -> default retry_run bounces to execute and resets bounces.
	// 2) inPlaceOverrideCard: hits max_retries via QA rejection -> explicit column="qa" retries in place.
	// 3) blockedCard: escalates due to Blocked (env/infra/credentials) -> default retry_run retries in place in qa.
	makeQACard := func(title string) string {
		r, out := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
			"action": "create", "title": title, "column": "qa", "author": "human",
		})
		if r.IsError || out.Card == nil {
			t.Fatalf("create %s failed: %+v", title, r)
		}
		return out.Card.ID
	}

	retryLimitID := makeQACard("QA retry limit")
	inPlaceID := makeQACard("QA explicit in-place retry")
	blockedID := makeQACard("QA blocked env error")

	escalateRetryLimit := func(cardID string) {
		for range 2 {
			if _, err := h.repo.AppendEvent(t.Context(), cardID, domain.Event{
				Author: domain.AuthorAgent, Kind: "bounced", FromCol: "qa", ToCol: "execute", Body: "Tests failed",
			}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := h.repo.AppendEvent(t.Context(), cardID, domain.Event{
			Author: domain.AuthorAgent, Kind: "rejected", FromCol: "qa", Body: "Still failing lint",
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := h.repo.AppendEvent(t.Context(), cardID, domain.Event{
			Author: domain.AuthorAgent, Kind: "escalated", FromCol: "qa", Body: `Retry limit (2) reached on "QA": Still failing lint`,
		}); err != nil {
			t.Fatal(err)
		}
	}

	escalateRetryLimit(retryLimitID)
	escalateRetryLimit(inPlaceID)
	if _, err := h.repo.AppendEvent(t.Context(), blockedID, domain.Event{
		Author: domain.AuthorAgent, Kind: "escalated", FromCol: "qa", Body: "Blocked: missing QA environment credentials",
	}); err != nil {
		t.Fatal(err)
	}

	// Verify attention queue advertises retry_to_column only for retry-limit escalations.
	res, boardOut := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{"view": "board"})
	if res.IsError || boardOut.Attention == nil {
		t.Fatalf("query board failed: %+v", res)
	}
	attnByCard := map[string]tabbymcp.AttentionItem{}
	for _, it := range *boardOut.Attention {
		if it.CardID != "" {
			attnByCard[it.CardID] = it
		}
	}
	if got := attnByCard[retryLimitID]; got.RetryToColumnID != "execute" || got.RetryToColumnLabel != "Execute" {
		t.Fatalf("expected retryLimitCard attention to target execute, got %+v", got)
	}
	if got := attnByCard[blockedID]; got.RetryToColumnID != "" {
		t.Fatalf("expected blockedCard attention to retry in place (no retry_to_column_id), got %+v", got)
	}

	// 1) Default retry_run on retryLimitCard (even as agent) bounces back to execute and resets bounces to 0.
	res, retried := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "retry_run", "card_id": retryLimitID,
	})
	if res.IsError || retried.Card == nil {
		t.Fatalf("retry_run retryLimitCard failed: %+v", res)
	}
	if retried.Card.Column != "execute" || retried.Card.Escalated || retried.Card.Bounces != 0 {
		t.Fatalf("expected retryLimitCard in execute with 0 bounces and not escalated, got %+v", retried.Card)
	}

	// 2) Explicit column="qa" on inPlaceID retries in place without bouncing to execute.
	res, inPlace := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "retry_run", "card_id": inPlaceID, "column": "qa", "author": "human",
	})
	if res.IsError || inPlace.Card == nil {
		t.Fatalf("retry_run inPlaceID failed: %+v", res)
	}
	if inPlace.Card.Column != "qa" || inPlace.Card.Escalated || inPlace.Card.Bounces != 0 {
		t.Fatalf("expected inPlaceID to remain in qa with 0 bounces and not escalated, got %+v", inPlace.Card)
	}

	// 3) Default retry_run on blockedCard retries in place in qa without bouncing to execute.
	res, unblocked := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "retry_run", "card_id": blockedID, "author": "human",
	})
	if res.IsError || unblocked.Card == nil {
		t.Fatalf("retry_run blockedCard failed: %+v", res)
	}
	if unblocked.Card.Column != "qa" || unblocked.Card.Escalated {
		t.Fatalf("expected blockedCard to retry in place in qa, got %+v", unblocked.Card)
	}
}

func TestRetryRunRejectsArbitraryTargetColumns(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	if _, err := h.repo.SaveBoard(t.Context(), domain.Board{
		Columns: []domain.Column{
			{ID: "backlog", Label: "Backlog", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
			{ID: "execute", Label: "Execute", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, MaxRetries: 3},
			{ID: "qa", Label: "QA", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, MaxRetries: 2, RejectTo: "execute"},
			{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true, RequiresApproval: true},
		},
	}); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}

	// Card 1: retry-limit escalated in QA (allowed targets: "qa" or "execute" only).
	r, escOut := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create", "title": "Escalated QA card", "column": "qa", "author": "human",
	})
	if r.IsError || escOut.Card == nil {
		t.Fatalf("create escalated card failed: %+v", r)
	}
	escID := escOut.Card.ID
	for range 2 {
		if _, err := h.repo.AppendEvent(t.Context(), escID, domain.Event{
			Author: domain.AuthorAgent, Kind: "bounced", FromCol: "qa", ToCol: "execute", Body: "Tests failed",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.repo.AppendEvent(t.Context(), escID, domain.Event{
		Author: domain.AuthorAgent, Kind: "rejected", FromCol: "qa", Body: "Still failing",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.AppendEvent(t.Context(), escID, domain.Event{
		Author: domain.AuthorAgent, Kind: "escalated", FromCol: "qa", Body: `Retry limit (2) reached on "QA": Still failing`,
	}); err != nil {
		t.Fatal(err)
	}

	// Attempting to jump to approval-gated "done" or "backlog" via retry_run must fail and point to "move".
	for _, badCol := range []string{"done", "backlog", "nonexistent"} {
		res, _ := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
			"action": "retry_run", "card_id": escID, "column": badCol,
		})
		if !res.IsError {
			t.Fatalf("expected retry_run to %q to fail, got success", badCol)
		}
		if msg := resultText(t, res); !strings.Contains(msg, "move") {
			t.Fatalf("expected error for target %q to point callers to move, got %q", badCol, msg)
		}
	}
	stillEsc, err := h.repo.GetCard(t.Context(), escID)
	if err != nil {
		t.Fatal(err)
	}
	if stillEsc.Column != "qa" || !stillEsc.Escalated {
		t.Fatalf("expected failed retry_run calls to leave card untouched in qa, got %+v", stillEsc)
	}

	// Explicit column="execute" (the EscalatedRetryTarget) succeeds.
	res, movedOut := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "retry_run", "card_id": escID, "column": "execute",
	})
	if res.IsError || movedOut.Card == nil || movedOut.Card.Column != "execute" || movedOut.Card.Bounces != 0 {
		t.Fatalf("expected explicit retry_run to execute to succeed, got res=%+v card=%+v", res, movedOut.Card)
	}

	// Card 2: non-escalated card with an active lease must not be moved or have its lease stopped by invalid retry_run.
	r, activeOut := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create", "title": "Leased QA card", "column": "qa", "author": "human",
	})
	if r.IsError || activeOut.Card == nil {
		t.Fatalf("create leased card failed: %+v", r)
	}
	activeID := activeOut.Card.ID
	now := time.Now().UTC()
	if _, err := h.repo.ClaimCard(t.Context(), activeID, domain.RunLease{
		RunID:     "run-lease-check",
		ColumnID:  "qa",
		Backend:   "stub",
		ClaimedAt: now,
		ExpiresAt: now.Add(5 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	for _, badCol := range []string{"execute", "done"} {
		res, _ := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
			"action": "retry_run", "card_id": activeID, "column": badCol,
		})
		if !res.IsError {
			t.Fatalf("expected retry_run on leased non-escalated card to %q to fail", badCol)
		}
		if msg := resultText(t, res); !strings.Contains(msg, "move") {
			t.Fatalf("expected error for target %q to point callers to move, got %q", badCol, msg)
		}
	}
	stillActive, err := h.repo.GetCard(t.Context(), activeID)
	if err != nil {
		t.Fatal(err)
	}
	if stillActive.Column != "qa" || stillActive.ActiveRun == nil || stillActive.ActiveRun.RunID != "run-lease-check" {
		t.Fatalf("expected rejected retry_run to preserve column and active lease, got %+v", stillActive)
	}
}

func TestQueryCardBlobPathAndEventLimit(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, false, nil)

	// Upload two blobs: one attached to card.Media via CreateCard, one attached to an early note event.
	pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("01234567")...)
	cardMediaRef, err := h.repo.PutBlob(t.Context(), "card-proof.png", bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("PutBlob card-proof: %v", err)
	}
	eventMediaRef, err := h.repo.PutBlob(t.Context(), "showcase.txt", strings.NewReader("early event attachment"))
	if err != nil {
		t.Fatalf("PutBlob showcase: %v", err)
	}

	created, err := h.repo.CreateCard(t.Context(), domain.CreateCard{
		Title: "Autopilot query test",
		Media: []domain.MediaRef{cardMediaRef},
	})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	res, _ := callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":        created.ID,
		"body":           "FIRST_ATTACHMENT_EVENT",
		"media_blob_ids": []string{eventMediaRef.BlobID},
	})
	if res.IsError {
		t.Fatalf("tabby_note attachment failed: %+v", res)
	}

	// Append 14 more events so total events > 15.
	for i := 1; i <= 14; i++ {
		res, _ = callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
			"card_id": created.ID,
			"body":    fmt.Sprintf("POLL_EVENT_%02d", i),
		})
		if res.IsError {
			t.Fatalf("tabby_note %d failed: %+v", i, res)
		}
	}

	// 1. Default query (omitting event_limit) returns full event history and local blob_path on all media.
	res, fullOut := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{
		"view":    "card",
		"card_id": created.ID,
	})
	if res.IsError || fullOut.Card == nil {
		t.Fatalf("full query failed: %+v", res)
	}
	totalEvents := len(fullOut.Card.Events)
	if totalEvents < 16 {
		t.Fatalf("expected at least 16 events, got %d", totalEvents)
	}
	if fullOut.TotalEvents != nil || fullOut.OmittedEvents != nil {
		t.Fatalf("expected nil TotalEvents/OmittedEvents when event_limit omitted, got %v/%v", fullOut.TotalEvents, fullOut.OmittedEvents)
	}
	if len(fullOut.Card.Media) != 1 || fullOut.Card.Media[0].BlobPath == "" {
		t.Fatalf("expected blob_path on card.Media, got %+v", fullOut.Card.Media)
	}
	cardBlobPath := fullOut.Card.Media[0].BlobPath
	if !filepath.IsAbs(cardBlobPath) {
		t.Fatalf("expected absolute blob_path, got %q", cardBlobPath)
	}
	if _, err := os.Stat(cardBlobPath); err != nil {
		t.Fatalf("expected card blob_path %q to exist on disk: %v", cardBlobPath, err)
	}

	var eventBlobPath string
	for _, ev := range fullOut.Card.Events {
		for _, m := range ev.Media {
			if m.BlobID == eventMediaRef.BlobID {
				eventBlobPath = m.BlobPath
			}
		}
	}
	if eventBlobPath == "" || !filepath.IsAbs(eventBlobPath) {
		t.Fatalf("expected absolute blob_path on event media, got %q", eventBlobPath)
	}
	fullText := resultText(t, res)
	if !strings.Contains(fullText, "blob_path: "+cardBlobPath) || !strings.Contains(fullText, "blob_path: "+eventBlobPath) {
		t.Fatalf("expected formatted card text to include both blob_paths:\n%s", fullText)
	}

	// 2. event_limit: 5 returns only the latest 5 events, includes omitted-count note,
	// and still lists the earlier event's attachment with its blob_path in Media:.
	res, limOut := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{
		"view":        "card",
		"card_id":     created.ID,
		"event_limit": 5,
	})
	if res.IsError || limOut.Card == nil {
		t.Fatalf("limited query failed: %+v", res)
	}
	if len(limOut.Card.Events) != 5 {
		t.Fatalf("expected 5 events, got %d", len(limOut.Card.Events))
	}
	if limOut.TotalEvents == nil || *limOut.TotalEvents != totalEvents {
		t.Fatalf("expected TotalEvents=%d, got %v", totalEvents, limOut.TotalEvents)
	}
	wantOmitted := totalEvents - 5
	if limOut.OmittedEvents == nil || *limOut.OmittedEvents != wantOmitted {
		t.Fatalf("expected OmittedEvents=%d, got %v", wantOmitted, limOut.OmittedEvents)
	}
	if limOut.Card.Events[0].Body != "POLL_EVENT_10" || limOut.Card.Events[4].Body != "POLL_EVENT_14" {
		t.Fatalf("expected latest 5 events (POLL_EVENT_10..POLL_EVENT_14), got first=%q last=%q",
			limOut.Card.Events[0].Body, limOut.Card.Events[4].Body)
	}
	limText := resultText(t, res)
	wantNote := fmt.Sprintf("Showing most recent 5 of %d events (%d omitted):", totalEvents, wantOmitted)
	if !strings.Contains(limText, wantNote) {
		t.Fatalf("expected omitted-count note %q in text:\n%s", wantNote, limText)
	}
	if strings.Contains(limText, "FIRST_ATTACHMENT_EVENT") {
		t.Fatalf("expected older event body to be omitted from text:\n%s", limText)
	}
	if !strings.Contains(limText, "blob_path: "+eventBlobPath) {
		t.Fatalf("expected earlier event attachment blob_path to remain visible in Media section:\n%s", limText)
	}

	// 3. event_limit larger than total events returns all events with no omitted note.
	res, highLimOut := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{
		"view":        "card",
		"card_id":     created.ID,
		"event_limit": 100,
	})
	if res.IsError || highLimOut.Card == nil {
		t.Fatalf("high event_limit query failed: %+v", res)
	}
	if len(highLimOut.Card.Events) != totalEvents {
		t.Fatalf("expected all %d events, got %d", totalEvents, len(highLimOut.Card.Events))
	}
	if highLimOut.TotalEvents != nil || highLimOut.OmittedEvents != nil {
		t.Fatalf("expected nil TotalEvents/OmittedEvents when event_limit >= total, got %v/%v", highLimOut.TotalEvents, highLimOut.OmittedEvents)
	}
	if strings.Contains(resultText(t, res), "omitted):") {
		t.Fatalf("did not expect omitted note when all events returned:\n%s", resultText(t, res))
	}

	// 4. Negative event_limit returns a tool error.
	res, _ = callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{
		"view":        "card",
		"card_id":     created.ID,
		"event_limit": -1,
	})
	if !res.IsError {
		t.Fatal("expected error for negative event_limit")
	}

	// 5. Missing local blob file omits blob_path cleanly in both JSON and formatted text.
	if err := os.Remove(cardBlobPath); err != nil {
		t.Fatalf("remove card blob file: %v", err)
	}
	res, missingOut := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{
		"view":        "card",
		"card_id":     created.ID,
		"event_limit": 5,
	})
	if res.IsError || missingOut.Card == nil {
		t.Fatalf("query with missing blob failed: %+v", res)
	}
	if missingOut.Card.Media[0].BlobPath != "" {
		t.Fatalf("expected empty blob_path when file is absent on disk, got %q", missingOut.Card.Media[0].BlobPath)
	}
	rawJSON, err := json.Marshal(missingOut.Card.Media[0])
	if err != nil {
		t.Fatalf("marshal MediaRef: %v", err)
	}
	if strings.Contains(string(rawJSON), "blob_path") {
		t.Fatalf("expected blob_path key omitted from JSON when absent, got %s", rawJSON)
	}
	missingText := resultText(t, res)
	if strings.Contains(missingText, cardBlobPath) {
		t.Fatalf("expected missing blob_path omitted from formatted text:\n%s", missingText)
	}
}
