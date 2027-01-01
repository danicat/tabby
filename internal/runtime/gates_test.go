// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"strings"
	"testing"

	"github.com/danicat/tabby/internal/domain"
)

func TestBuildWorkerStartupPromptTemplate(t *testing.T) {
	card := domain.Card{ID: "T-0467", Title: "Extract embedded prompts"}

	withBranch := buildWorkerStartupPrompt(card, "tabby/T-0467")
	for _, want := range []string{
		"You have been assigned task T-0467 (Extract embedded prompts).",
		`A dedicated Git worktree on branch "tabby/T-0467" has been created for this run.`,
		"`task_read`",
		"`task_attachment`",
		"`showcase.mp4`",
		"`task_comment`",
		"`task_create_backlog`",
		"`task_finish`",
	} {
		if !strings.Contains(withBranch, want) {
			t.Errorf("buildWorkerStartupPrompt(withBranch) missing %q in:\n%s", want, withBranch)
		}
	}

	withoutBranch := buildWorkerStartupPrompt(card, "   ")
	if strings.Contains(withoutBranch, "dedicated Git worktree") {
		t.Errorf("buildWorkerStartupPrompt(no branch) should omit worktree sentence, got:\n%s", withoutBranch)
	}
}

func TestBuildStagePromptTemplate(t *testing.T) {
	col := domain.Column{
		ID:              "in_progress",
		RequireDiff:     true,
		RequireCleanGit: true,
		Gates:           []domain.GateCmd{{Name: "unit", Command: "go test ./..."}},
	}
	card := domain.Card{
		ID:          "T-0467",
		Title:       "Extract embedded prompts",
		Description: "Move hardcoded templates to //go:embed files.",
		Environment: &domain.Environment{Path: "/workspace/tabby", Mode: domain.EnvModeWorktree},
		Tags:        []string{"feature", "spike"},
		Events: []domain.Event{
			{Kind: "rejected", Author: domain.AuthorAgent, Body: "Add template rendering tests."},
		},
	}
	tagDefs := []domain.TagDef{
		{Name: "feature", Description: "Keep scope tight."},
		{Name: "spike", Description: "Document findings clearly."},
	}

	full := buildStagePrompt(col, card, "Follow all acceptance criteria.", "tabby/T-0467", tagDefs)
	for _, want := range []string{
		`A dedicated Git worktree on branch "tabby/T-0467" has been created for this run.`,
		"## Task\nTitle: Extract embedded prompts (T-0467)",
		"Workspace: /workspace/tabby",
		"Labels: feature, spike",
		"Move hardcoded templates to //go:embed files.",
		"## Label Guidance",
		"### feature\nKeep scope tight.",
		"### spike\nDocument findings clearly.",
		"## Prior Feedback\n- [rejected by agent] Add template rendering tests.",
		"## Automatic Checks",
		`Command check "unit" runs automatically after you finish: go test ./...`,
		"## Instructions\nFollow all acceptance criteria.",
		"## Output Format",
		`{"outcome":"advance|reject|blocked"`,
	} {
		if !strings.Contains(full, want) {
			t.Errorf("buildStagePrompt(full) missing %q in:\n%s", want, full)
		}
	}

	minimal := buildStagePrompt(domain.Column{ID: "backlog"}, domain.Card{ID: "T-0001", Title: "Minimal"}, "", "", nil)
	for _, omit := range []string{
		"dedicated Git worktree",
		"Workspace:",
		"Labels:",
		"## Label Guidance",
		"## Prior Feedback",
		"## Automatic Checks",
		"## Instructions",
	} {
		if strings.Contains(minimal, omit) {
			t.Errorf("buildStagePrompt(minimal) should omit %q, got:\n%s", omit, minimal)
		}
	}
	if !strings.Contains(minimal, "## Output Format") {
		t.Errorf("buildStagePrompt(minimal) missing Output Format section:\n%s", minimal)
	}
}
