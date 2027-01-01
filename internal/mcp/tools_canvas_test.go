// SPDX-License-Identifier: Apache-2.0

package mcp_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/danicat/tabby/internal/a2ui"
	"github.com/danicat/tabby/internal/domain"
	tabbymcp "github.com/danicat/tabby/internal/mcp"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCanvasCatalogResourceAndTool(t *testing.T) {
	ctx := context.Background()
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	// 1. Read tabby://canvas/catalog resource.
	res, err := sess.ReadResource(ctx, &sdkmcp.ReadResourceParams{URI: tabbymcp.CanvasCatalogResourceURI})
	if err != nil {
		t.Fatalf("ReadResource(%s): %v", tabbymcp.CanvasCatalogResourceURI, err)
	}
	if len(res.Contents) != 1 || res.Contents[0].MIMEType != "application/json" {
		t.Fatalf("unexpected catalog resource contents: %+v", res.Contents)
	}
	var cat a2ui.Catalog
	if err := json.Unmarshal([]byte(res.Contents[0].Text), &cat); err != nil {
		t.Fatalf("unmarshal catalog: %v", err)
	}
	if cat.CatalogID != a2ui.CatalogID {
		t.Fatalf("catalogId = %q, want %q", cat.CatalogID, a2ui.CatalogID)
	}
	for _, required := range []string{"Column", "Row", "Card", "Grid", "Tabs", "Divider", "Callout", "Details", "Heading", "Text", "Badge", "List", "Table", "KeyValue", "Progress", "CodeBlock", "Chart", "Image", "Video", "Audio", "TextField", "TextArea", "Select", "Checkbox", "Switch", "Slider", "Button", "ActionBar", "DecisionCard", "CommentBox", "TaskCard"} {
		if _, ok := cat.Components[required]; !ok {
			t.Errorf("catalog missing required component %q", required)
		}
	}

	// 2. Call tabby_canvas with Express syntax.
	express := strings.Join([]string{
		`surface sprint-1 "Sprint Overview" mode=inline lock=true`,
		`root = Column(hdr, card1, det1, bar, gap=sm)`,
		`hdr = Heading(/meta/title, 2)`,
		`card1 = TaskCard("T-0469", "Build tabby_canvas", "Approval", "Inline A2UI v1.0 canvas.", tags=["project:tabby"])`,
		`det1 = Details("Full notes", "No clipped 1-line ellipses here.")`,
		`bar = ActionBar(b1, align=end)`,
		`b1 = Button("Approve", approve, primary, true)`,
		`data /meta/title = "Sprint Overview"`,
	}, "\n")

	callRes, out := callToolJSON[tabbymcp.CanvasOutput](t, sess, domain.MiniAppCanvas, map[string]any{
		"express": express,
	})
	if callRes.IsError {
		t.Fatalf("tabby_canvas express returned error: %+v", callRes.Content)
	}
	if out.Surface != "canvas" || out.Canvas == nil || out.Canvas.SurfaceID != "sprint-1" || !out.Canvas.LockOnSend {
		t.Fatalf("unexpected CanvasOutput: %+v", out)
	}
	if len(out.Canvas.Components) != 6 {
		t.Fatalf("expected 6 components, got %d", len(out.Canvas.Components))
	}

	// 3. Call tabby_canvas with raw A2UI v1.0 wire JSON.
	rawMsgs := []map[string]any{
		{"createSurface": map[string]any{"surfaceId": "raw-1", "catalogId": a2ui.CatalogID, "title": "Raw Wire"}},
		{"updateComponents": map[string]any{
			"surfaceId": "raw-1",
			"components": []map[string]any{
				{"id": "root", "component": "Text", "text": map[string]any{"path": "/msg"}},
			},
		}},
		{"updateDataModel": map[string]any{"surfaceId": "raw-1", "path": "/msg", "value": "Hello from wire JSON"}},
	}
	callResRaw, outRaw := callToolJSON[tabbymcp.CanvasOutput](t, sess, domain.MiniAppCanvas, map[string]any{
		"messages": rawMsgs,
	})
	if callResRaw.IsError {
		t.Fatalf("tabby_canvas messages returned error: %+v", callResRaw.Content)
	}
	if outRaw.Canvas == nil || outRaw.Canvas.SurfaceID != "raw-1" || outRaw.Canvas.DataModel["msg"] != "Hello from wire JSON" {
		t.Fatalf("unexpected raw CanvasOutput: %+v", outRaw)
	}

	// 4. Invalid Express returns line-numbered error.
	badRes, err := sess.CallTool(ctx, &sdkmcp.CallToolParams{
		Name: domain.MiniAppCanvas,
		Arguments: map[string]any{
			"express": "surface s1 \"Bad\"\nroot = UnknownWidget(\"x\")",
		},
	})
	if err != nil {
		t.Fatalf("CallTool bad express: %v", err)
	}
	if !badRes.IsError {
		t.Fatalf("expected IsError for bad express")
	}
	var errText string
	for _, c := range badRes.Content {
		if tc, ok := c.(*sdkmcp.TextContent); ok {
			errText += tc.Text
		}
	}
	if !strings.Contains(errText, "line 2:") {
		t.Fatalf("expected line-numbered error, got %q", errText)
	}

	// 5. Passing both express and messages returns clear error.
	bothRes, err := sess.CallTool(ctx, &sdkmcp.CallToolParams{
		Name: domain.MiniAppCanvas,
		Arguments: map[string]any{
			"express":  express,
			"messages": rawMsgs,
		},
	})
	if err != nil {
		t.Fatalf("CallTool both: %v", err)
	}
	if !bothRes.IsError {
		t.Fatalf("expected IsError when both express and messages are supplied")
	}
}

func TestCanvasMiniAppDynamicToggle(t *testing.T) {
	ctx := context.Background()
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	hasTool := func(name string) bool {
		t.Helper()
		list, err := sess.ListTools(ctx, &sdkmcp.ListToolsParams{})
		if err != nil {
			t.Fatalf("ListTools: %v", err)
		}
		for _, tool := range list.Tools {
			if tool.Name == name {
				return true
			}
		}
		return false
	}

	if !hasTool(domain.MiniAppCanvas) {
		t.Fatalf("expected %s to be registered by default", domain.MiniAppCanvas)
	}

	// Disable tabby_canvas via tabby_config.
	resDisable, cfgDisable := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update",
		"mini_apps": map[string]any{
			"apps": map[string]any{domain.MiniAppCanvas: false},
		},
	})
	if resDisable.IsError || cfgDisable.Settings == nil || cfgDisable.Settings.IsMiniAppEnabled(domain.MiniAppCanvas) {
		t.Fatalf("failed to disable %s: %+v", domain.MiniAppCanvas, cfgDisable.Settings)
	}
	if hasTool(domain.MiniAppCanvas) {
		t.Fatalf("expected %s to be unregistered after disabling", domain.MiniAppCanvas)
	}
	// Existing mini-apps remain intact.
	if !hasTool(domain.MiniAppPlan) || !hasTool(domain.MiniAppReview) || !hasTool(domain.MiniAppRetro) || !hasTool(domain.MiniAppReleases) {
		t.Fatalf("disabling tabby_canvas should not affect existing mini-apps")
	}

	// Re-enable tabby_canvas via tabby_config.
	resEnable, cfgEnable := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update",
		"mini_apps": map[string]any{
			"apps": map[string]any{domain.MiniAppCanvas: true},
		},
	})
	if resEnable.IsError || cfgEnable.Settings == nil || !cfgEnable.Settings.IsMiniAppEnabled(domain.MiniAppCanvas) {
		t.Fatalf("failed to re-enable %s: %+v", domain.MiniAppCanvas, cfgEnable.Settings)
	}
	if !hasTool(domain.MiniAppCanvas) {
		t.Fatalf("expected %s to be registered again after re-enabling", domain.MiniAppCanvas)
	}
}
