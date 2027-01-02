// SPDX-License-Identifier: Apache-2.0

package domain

import (
	"io/fs"
	"strings"
	"testing"
)

func TestDefaultWorkflowsEmbeddedCompletenessAndRetroSync(t *testing.T) {
	defs := DefaultWorkflows()
	wantNames := []string{"backlog", "in_progress", "qa", "approval", "deploy", "done"}
	if len(defs) != len(wantNames) {
		t.Fatalf("DefaultWorkflows() returned %d workflows, want %d", len(defs), len(wantNames))
	}

	// Ensure every embedded markdown file under defaults/workflows is accounted for.
	entries, err := fs.ReadDir(defaultWorkflowFS, "defaults/workflows")
	if err != nil {
		t.Fatalf("ReadDir(defaults/workflows): %v", err)
	}
	if len(entries) != len(defs) {
		t.Fatalf("embedded workflow file count = %d, want %d", len(entries), len(defs))
	}

	byName := make(map[string]Workflow, len(defs))
	for i, wf := range defs {
		if wf.Name != wantNames[i] {
			t.Fatalf("workflow[%d].Name = %q, want %q", i, wf.Name, wantNames[i])
		}
		if err := ValidateWorkflow(wf); err != nil {
			t.Fatalf("workflow %q failed validation: %v", wf.Name, err)
		}
		byName[wf.Name] = wf
	}

	// Mutating the returned slice must not affect subsequent calls.
	defs[0].Body = "mutated"
	if DefaultWorkflows()[0].Body == "mutated" {
		t.Fatal("DefaultWorkflows() returned shared slice state")
	}

	// Verify sanitized v0.4.0 retro improvements in backlog, in_progress, and qa.
	checks := map[string][]string{
		"backlog": {
			"depends_on",
			"decision-first",
		},
		"in_progress": {
			"--end-of-options",
			"UI-to-AI parity",
			"Backward compatibility",
			"release.yml",
			"showcase.mp4",
			"<=720px",
			"2.5s",
			"authentic host chrome",
			"ready to ship",
			"all checks pass",
		},
		"qa": {
			"release.yml",
			"showcase.mp4",
			"<=720px",
			">=2.5s",
			"ready to ship",
			"all checks pass",
			"zero user-visible surface",
		},
		"deploy": {
			"tabby/<card>",
			"primary local checkout's default branch",
			"contains the commit",
		},
	}
	for name, snippets := range checks {
		body := byName[name].Body
		for _, want := range snippets {
			if !strings.Contains(body, want) {
				t.Errorf("workflow %q missing expected guidance %q", name, want)
			}
		}
	}

	// Verify zero personal, corporate, or external-tool references across all embedded workflows and tags.
	forbidden := []string{"kungfu", "qa-session", "uno-reverse", "google-oss", "cat-verse-design", "/users/", "agy plugin disable", "::"}
	for _, wf := range byName {
		lower := strings.ToLower(wf.Body)
		for _, term := range forbidden {
			if strings.Contains(lower, term) {
				t.Errorf("workflow %q contains forbidden reference %q", wf.Name, term)
			}
		}
	}
	for _, td := range DefaultTags() {
		lower := strings.ToLower(td.Description)
		for _, term := range forbidden {
			if strings.Contains(lower, term) {
				t.Errorf("tag %q contains forbidden reference %q", td.Name, term)
			}
		}
	}
}

func TestDefaultTagsEmbeddedParsingAndCopy(t *testing.T) {
	tags := DefaultTags()
	wantNames := []string{"blocked", "bug", "feature", "no-code", "release", "spike"}
	if len(tags) != len(wantNames) {
		t.Fatalf("DefaultTags() returned %d tags, want %d", len(tags), len(wantNames))
	}
	for i, td := range tags {
		if td.Name != wantNames[i] {
			t.Fatalf("tag[%d].Name = %q, want %q", i, td.Name, wantNames[i])
		}
		if err := ValidateTagDef(td); err != nil {
			t.Fatalf("tag %q failed validation: %v", td.Name, err)
		}
		if td.Description == "" {
			t.Fatalf("tag %q has empty description", td.Name)
		}
	}

	// Mutating the returned slice must not affect subsequent calls.
	tags[0].Description = "mutated"
	if DefaultTags()[0].Description == "mutated" {
		t.Fatal("DefaultTags() returned shared slice state")
	}
}
