// SPDX-License-Identifier: Apache-2.0

package domain

import (
	"strings"
	"testing"
)

func TestNormalizeAttachmentFileName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"showcase.mp4", "showcase.mp4"},
		{"showcase_v2.mp4", "showcase.mp4"},
		{"showcase_v3_final.mp4", "showcase.mp4"},
		{"showcase_qa.mp4", "showcase.mp4"},
		{"showcase_verified.mp4", "showcase.mp4"},
		{"showcase_fixed.mp4", "showcase.mp4"},
		{"qa_showcase.mp4", "showcase.mp4"},
		{"final-showcase.mp4", "showcase.mp4"},
		{"v2_showcase_final.mp4", "showcase.mp4"},
		{"T-0411_art_bible_showcase.mp4", "T-0411_art_bible_showcase.mp4"},
		{"T-0411_art_bible_qa_showcase.mp4", "T-0411_art_bible_showcase.mp4"},
		{"T-0411_art_bible_showcase_v2.mp4", "T-0411_art_bible_showcase.mp4"},
		{"T-0411_art_bible_qa_v2_showcase_final.mp4", "T-0411_art_bible_showcase.mp4"},
		{"report_v2.md", "report.md"},
		{"report_final.md", "report.md"},
		// Distinct filenames must remain untouched.
		{"custom-showcase.mp4", "custom-showcase.mp4"},
		{"step1.png", "step1.png"},
		{"step2.png", "step2.png"},
		{"qa.md", "qa.md"},
		{"final.txt", "final.txt"},
	}

	for _, tc := range cases {
		if got := NormalizeAttachmentFileName(tc.in); got != tc.want {
			t.Errorf("NormalizeAttachmentFileName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestResolveCanonicalAttachmentName(t *testing.T) {
	existing := []MediaRef{
		{BlobID: "b1", FileName: "showcase.mp4"},
		{BlobID: "b2", FileName: "T-0411_art_bible_showcase.mp4"},
	}

	// Exact reuse stays unchanged with no warning note.
	if got, note := ResolveCanonicalAttachmentName("showcase.mp4", existing); got != "showcase.mp4" || note != "" {
		t.Errorf("exact reuse = (%q, %q), want (showcase.mp4, empty)", got, note)
	}

	// Suffixed showcase reuses existing canonical filename and emits a normalization note.
	if got, note := ResolveCanonicalAttachmentName("showcase_qa.mp4", existing); got != "showcase.mp4" || note == "" {
		t.Errorf("suffixed showcase = (%q, %q), want (showcase.mp4, non-empty note)", got, note)
	}

	// Legacy suffixed infix reuses existing base showcase name.
	if got, note := ResolveCanonicalAttachmentName("T-0411_art_bible_qa_showcase.mp4", existing); got != "T-0411_art_bible_showcase.mp4" || note == "" {
		t.Errorf("legacy qa showcase = (%q, %q), want (T-0411_art_bible_showcase.mp4, non-empty note)", got, note)
	}

	// First upload with ad-hoc suffix normalizes to canonical name.
	if got, note := ResolveCanonicalAttachmentName("showcase_v2.mp4", nil); got != "showcase.mp4" || note == "" {
		t.Errorf("first suffixed showcase = (%q, %q), want (showcase.mp4, non-empty note)", got, note)
	}

	// Unrelated distinct filename is preserved as-is.
	if got, note := ResolveCanonicalAttachmentName("screenshot.png", existing); got != "screenshot.png" || note != "" {
		t.Errorf("distinct screenshot = (%q, %q), want (screenshot.png, empty)", got, note)
	}
}

func TestDefaultWorkflowsEnforceCanonicalShowcaseNaming(t *testing.T) {
	byName := make(map[string]Workflow)
	for _, wf := range DefaultWorkflows() {
		byName[wf.Name] = wf
	}
	for _, name := range []string{"in_progress", "qa", "approval"} {
		wf, ok := byName[name]
		if !ok {
			t.Fatalf("missing default workflow %q", name)
		}
		if !strings.Contains(wf.Body, CanonicalShowcaseFileName) {
			t.Errorf("workflow %q body missing canonical showcase filename %q", name, CanonicalShowcaseFileName)
		}
		if !strings.Contains(wf.Body, "_qa") || !strings.Contains(wf.Body, "_v2") {
			t.Errorf("workflow %q body should explicitly prohibit ad-hoc suffixes (_v2, _qa)", name)
		}
	}
}
