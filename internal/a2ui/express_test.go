// SPDX-License-Identifier: Apache-2.0

package a2ui

import (
	"strings"
	"testing"
)

func TestCompileExpressFullSurface(t *testing.T) {
	def, err := LoadCatalog()
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}

	src := `
# Sprint triage surface
surface triage-1 "Sprint Triage" mode=inline lock=true
root = Column(hdr, task1, det, chart1, pct, prog, dec, bar, gap=sm)
hdr = Heading(/meta/title, 2)
task1 = TaskCard("T-0469", "Build tabby_canvas A2UI v1.0 inline mini-app", "Approval", "Full catalog with reactive bindings.", tags=["project:tabby", "feature"], badges=[{"label":"QA Passed","tone":"success"}], detailsSummary="Bounce log", reasons=["Clean pass on first run"])
det = Details("View full notes", "Detailed notes that expand cleanly without ellipsis clipping.", open=false)
chart1 = Chart(bar, /metrics/velocity, "Velocity", "cards")
pct = Slider("Rollout", /form/pct, 0, 100, 5, "%")
prog = Progress(/form/pct, "Rollout Progress", 100, success)
dec = DecisionCard("Choose format", /decision/choice, [{"id":"express","label":"Express","summary":"Compact line syntax","pros":["Low tokens"],"cons":["Line oriented"]},{"id":"json","label":"Wire JSON","summary":"Raw A2UI envelopes","pros":["Explicit"],"cons":["Verbose"]}])
bar = ActionBar(btn-preview, btn-send, align=end, gap=sm)
btn-preview = Button("Preview", preview, secondary, false)
btn-send = Button("Confirm", confirm, primary, true)
data /meta/title = "Sprint Triage"
data /form/pct = 45
data /decision/choice = "express"
data /metrics/velocity = [{"label":"W1","value":4},{"label":"W2","value":7}]
`

	msgs, err := CompileExpress(def, src)
	if err != nil {
		t.Fatalf("CompileExpress failed: %v", err)
	}
	surf, err := BuildSurface(def, msgs)
	if err != nil {
		t.Fatalf("BuildSurface failed: %v", err)
	}
	if surf.SurfaceID != "triage-1" || surf.Title != "Sprint Triage" || !surf.LockOnSend {
		t.Fatalf("unexpected surface metadata: %+v", surf)
	}
	if len(surf.Components) != 11 {
		t.Fatalf("expected 11 components, got %d", len(surf.Components))
	}

	// Verify unquoted /pointer compiled into {"path": "/..."} binding on Heading and Progress.
	hdr := surf.Components[1]
	textBind, ok := hdr["text"].(map[string]any)
	if !ok || textBind["path"] != "/meta/title" {
		t.Fatalf("expected Heading text binding to /meta/title, got %#v", hdr["text"])
	}
	prog := surf.Components[6]
	valBind, ok := prog["value"].(map[string]any)
	if !ok || valBind["path"] != "/form/pct" {
		t.Fatalf("expected Progress value binding to /form/pct, got %#v", prog["value"])
	}

	plain := FormatPlainText(surf)
	if !strings.Contains(plain, "T-0469") || !strings.Contains(plain, "Sprint Triage") {
		t.Fatalf("unexpected plain text summary:\n%s", plain)
	}
}

func TestCompileExpressLineNumberedErrors(t *testing.T) {
	def, err := LoadCatalog()
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}

	cases := []struct {
		name     string
		src      string
		wantLine string
	}{
		{
			name:     "missing_surface",
			src:      "root = Text(\"hello\")",
			wantLine: "line 1:",
		},
		{
			name:     "unknown_component",
			src:      "surface s1 \"Test\"\nroot = DoesNotExist(\"hello\")",
			wantLine: "line 2:",
		},
		{
			name:     "bad_data_json",
			src:      "surface s1 \"Test\"\nroot = Text(\"hi\")\ndata /x = {broken",
			wantLine: "line 3:",
		},
		{
			name:     "duplicate_surface",
			src:      "surface s1 \"One\"\nsurface s2 \"Two\"\nroot = Text(\"hi\")",
			wantLine: "line 2:",
		},
		{
			name:     "unterminated_quote",
			src:      "surface s1 \"Test\"\nroot = Text(\"unterminated)",
			wantLine: "line 2:",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileExpress(def, tc.src)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantLine) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantLine, err)
			}
		})
	}
}
