// SPDX-License-Identifier: Apache-2.0

package a2ui

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestIsSafeMediaURI(t *testing.T) {
	safeSVG := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><rect width="40" height="40" fill="#86EFAC"/></svg>`
	unsafeSVGScript := `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`
	unsafeSVGOnload := `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><circle r="5"/></svg>`
	unsafeSVGForeign := `<svg xmlns="http://www.w3.org/2000/svg"><foreignObject><div>hi</div></foreignObject></svg>`

	good := []string{
		"data:image/png;base64,iVBORw0KGgo=",
		"data:image/svg+xml;utf8," + safeSVG,
		"data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(safeSVG)),
		"data:video/mp4;base64,AAAA",
		"data:audio/mpeg;base64,AAAA",
		"blob:http://localhost:3000/1234",
		"http://localhost:8080/diagram.svg",
		"http://127.0.0.1:9000/shot.png",
	}
	for _, u := range good {
		if !IsSafeMediaURI(u) {
			t.Errorf("expected safe URI %q to be allowed", u)
		}
	}

	bad := []string{
		"https://evil.example.com/pixel.png",
		"http://example.com/img.png",
		"javascript:alert(1)",
		"file:///etc/passwd",
		"http://user:pass@localhost:8080/a.png",
		"data:text/html,<script>alert(1)</script>",
		"data:image/svg+xml;utf8," + unsafeSVGScript,
		"data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(unsafeSVGScript)),
		"data:image/svg+xml;utf8," + unsafeSVGOnload,
		"data:image/svg+xml;utf8," + unsafeSVGForeign,
	}
	for _, u := range bad {
		if IsSafeMediaURI(u) {
			t.Errorf("expected unsafe URI %q to be rejected", u)
		}
	}
}

func TestValidateMessagesRejectsCyclesAndPrototypePollution(t *testing.T) {
	def, err := LoadCatalog()
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}

	t.Run("rejects_component_cycle", func(t *testing.T) {
		msgs := []Message{
			{CreateSurface: &CreateSurface{SurfaceID: "cyc", CatalogID: CatalogID}},
			{UpdateComponents: &UpdateComponents{
				SurfaceID: "cyc",
				Components: []map[string]any{
					{"id": "a", "component": "Column", "children": []any{"b"}},
					{"id": "b", "component": "Details", "summary": "More", "children": []any{"a"}},
				},
			}},
		}
		err := ValidateMessages(def, msgs)
		if err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Fatalf("expected cycle error, got %v", err)
		}
	})

	t.Run("rejects_prototype_pointer", func(t *testing.T) {
		msgs := []Message{
			{CreateSurface: &CreateSurface{SurfaceID: "proto", CatalogID: CatalogID}},
			{UpdateComponents: &UpdateComponents{
				SurfaceID: "proto",
				Components: []map[string]any{
					{"id": "t", "component": "Text", "text": "ok"},
				},
			}},
			{UpdateDataModel: &UpdateDataModel{
				SurfaceID: "proto",
				Path:      "/__proto__/polluted",
				Value:     true,
			}},
		}
		err := ValidateMessages(def, msgs)
		if err == nil || !strings.Contains(err.Error(), "forbidden prototype") {
			t.Fatalf("expected forbidden prototype error, got %v", err)
		}
	})

	t.Run("details_requires_text_or_children", func(t *testing.T) {
		msgs := []Message{
			{CreateSurface: &CreateSurface{SurfaceID: "det", CatalogID: CatalogID}},
			{UpdateComponents: &UpdateComponents{
				SurfaceID: "det",
				Components: []map[string]any{
					{"id": "d1", "component": "Details", "summary": "Empty disclosure"},
				},
			}},
		}
		err := ValidateMessages(def, msgs)
		if err == nil || !strings.Contains(err.Error(), "details requires") {
			t.Fatalf("expected details content error, got %v", err)
		}
	})
}
