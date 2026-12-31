// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/danicat/tabby/internal/domain"
)

const defaultGateTimeout = 2 * time.Minute

type labelGuidanceEntry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// RunGates executes declarative column GateCmd entries deterministically outside the LLM.
// Execution fails closed on the first non-zero exit code or timeout.
func RunGates(ctx context.Context, workDir string, gates []domain.GateCmd) ([]domain.GateResult, error) {
	results := make([]domain.GateResult, 0, len(gates))
	for _, g := range gates {
		timeout := g.Timeout
		if timeout <= 0 {
			timeout = defaultGateTimeout
		}
		gCtx, cancel := context.WithTimeout(ctx, timeout)
		code, tail, err := runShellCmd(gCtx, workDir, g.Command)
		cancel()

		passed := err == nil && code == 0
		res := domain.GateResult{
			Name:       g.Name,
			Passed:     passed,
			ExitCode:   code,
			OutputTail: strings.TrimSpace(tail),
		}
		results = append(results, res)
		if !passed {
			if err != nil {
				return results, fmt.Errorf("gate %q failed (exit %d): %w", g.Name, code, err)
			}
			return results, fmt.Errorf("gate %q exited with status %d", g.Name, code)
		}
	}
	return results, nil
}

func collectLabelGuidance(card domain.Card, tagDefs []domain.TagDef) []labelGuidanceEntry {
	if len(card.Tags) == 0 || len(tagDefs) == 0 {
		return nil
	}
	descByKey := make(map[string]string, len(tagDefs))
	for _, td := range tagDefs {
		key := strings.ToLower(strings.TrimSpace(td.Name))
		if desc := strings.TrimSpace(td.Description); key != "" && desc != "" {
			descByKey[key] = desc
		}
	}
	var out []labelGuidanceEntry
	seen := make(map[string]bool, len(card.Tags))
	for _, rawTag := range card.Tags {
		name := strings.TrimSpace(rawTag)
		key := strings.ToLower(name)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		if desc, ok := descByKey[key]; ok {
			out = append(out, labelGuidanceEntry{Name: name, Description: desc})
		}
	}
	return out
}

func collectPriorFeedback(card domain.Card) []string {
	var rev []string
	for i := len(card.Events) - 1; i >= 0 && len(rev) < 3; i-- {
		ev := card.Events[i]
		body := strings.TrimSpace(ev.Body)
		if body == "" {
			continue
		}
		isFeedback := ev.Kind == "rejected" || ev.Kind == "bounced" || ev.Kind == "commented" ||
			(ev.Kind == "moved" && ev.Author == domain.AuthorHuman)
		if isFeedback {
			rev = append(rev, fmt.Sprintf("[%s by %s] %s", ev.Kind, ev.Author, body))
		}
	}
	out := make([]string, 0, len(rev))
	for _, note := range slices.Backward(rev) {
		out = append(out, note)
	}
	return out
}

func collectAutomaticChecks(col domain.Column, card domain.Card, tagDefs []domain.TagDef) []string {
	skipGit := domain.CardSkipsGitGates(card.Tags, tagDefs)
	var checks []string
	if col.RequireDiff && !skipGit {
		checks = append(checks, "The workspace must contain code changes relative to the base branch.")
	}
	if col.RequireCleanGit && !skipGit {
		checks = append(checks, "If the workspace is a Git repository, commit all changes so git status is clean.")
	}
	for _, g := range col.Gates {
		checks = append(checks, fmt.Sprintf("Command check %q runs automatically after you finish: %s", g.Name, g.Command))
	}
	return checks
}

func resolveStageInstructions(col domain.Column, workflowBody string) string {
	if p := strings.TrimSpace(col.Prompt); p != "" {
		return p
	}
	return strings.TrimSpace(workflowBody)
}

// buildWorkerStartupPrompt creates the concise startup prompt when the runner has
// native access to the scoped task MCP tools (task_read, task_attachment, task_comment, task_finish).
func buildWorkerStartupPrompt(card domain.Card, worktreeBranch string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You have been assigned task %s (%s). Your current working directory is the workspace prepared for this task.", card.ID, card.Title)
	if br := strings.TrimSpace(worktreeBranch); br != "" {
		fmt.Fprintf(&b, " A dedicated Git worktree on branch %q has been created for this run.", br)
	}
	b.WriteString("\n\n")
	b.WriteString("Start by calling `task_read` to read the full task specification, existing attachments, prior feedback, automatic checks, and stage instructions.\n")
	b.WriteString("During the run:\n")
	b.WriteString("- Use `task_attachment` (`action: \"read\"`) to inspect files already attached to this task, and `task_attachment` (`action: \"attach\"`) to attach any deliverable files you create or update (use `showcase.mp4` for showcase videos and reuse exact existing filenames without `_v2`/`_qa`/`_final`/`_verified` suffixes).\n")
	b.WriteString("- Use `task_comment` if you want to post a concise plain-English progress note.\n")
	b.WriteString("- Use `task_create_backlog` to file follow-up tasks in Backlog when your task or stage instructions ask you to create follow-up work (you can chain `depends_on` across newly created tasks).\n")
	b.WriteString("- When finished, call `task_finish` with your structured verdict (`outcome`, concise plain-English `summary`, and `checks_run`).\n")
	return b.String()
}

func buildStagePrompt(col domain.Column, card domain.Card, workflowBody, worktreeBranch string, tagDefs []domain.TagDef) string {
	var b strings.Builder
	b.WriteString("You have been assigned a task. Your current working directory is the workspace prepared for this task.")
	if br := strings.TrimSpace(worktreeBranch); br != "" {
		fmt.Fprintf(&b, " A dedicated Git worktree on branch %q has been created for this run.", br)
	}
	b.WriteString("\n\n")

	fmt.Fprintf(&b, "## Task\nTitle: %s (%s)\n", card.Title, card.ID)
	if ws := card.EnvPath(); ws != "" {
		fmt.Fprintf(&b, "Workspace: %s\n", ws)
	}
	if len(card.Tags) > 0 {
		fmt.Fprintf(&b, "Labels: %s\n", strings.Join(card.Tags, ", "))
	}
	if strings.TrimSpace(card.Description) != "" {
		fmt.Fprintf(&b, "\n%s\n", card.Description)
	}

	if labelGuidance := collectLabelGuidance(card, tagDefs); len(labelGuidance) > 0 {
		b.WriteString("\n## Label Guidance\n")
		for i, lg := range labelGuidance {
			if i > 0 {
				b.WriteString("\n")
			}
			fmt.Fprintf(&b, "### %s\n%s\n", lg.Name, lg.Description)
		}
	}

	if notes := collectPriorFeedback(card); len(notes) > 0 {
		b.WriteString("\n## Prior Feedback\n")
		for _, note := range notes {
			fmt.Fprintf(&b, "- %s\n", note)
		}
	}

	if checks := collectAutomaticChecks(col, card, tagDefs); len(checks) > 0 {
		b.WriteString("\n## Automatic Checks\n")
		for _, c := range checks {
			fmt.Fprintf(&b, "- %s\n", c)
		}
	}

	if instructions := resolveStageInstructions(col, workflowBody); instructions != "" {
		fmt.Fprintf(&b, "\n## Instructions\n%s\n", instructions)
	}

	b.WriteString("\n## Output Format\nReturn ONLY a raw JSON object with no markdown code fences:\n")
	b.WriteString(`{"outcome":"advance|reject|blocked","summary":"Plain-English summary of work done or why it cannot proceed.","checks_run":["command or verification"],"attachments":["optional/workspace/relative/path.md"]}`)
	b.WriteString("\nUse \"advance\" when the task passes, \"reject\" when rework is needed, or \"blocked\" when an external blocker or environment issue prevents completion.\n")
	b.WriteString("Use \"attachments\" (optional) strictly for deliverable files created or updated during this run using workspace-relative paths. Do not re-list unchanged files already attached in prior stages, temporary scripts, or full source trees.\n")
	return b.String()
}

func exitCodeFrom(err error) int {
	if err == nil {
		return 0
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		return exitErr.ExitCode()
	}
	return -1
}
