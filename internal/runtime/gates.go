// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"text/template"
	"time"

	"github.com/danicat/tabby/internal/domain"
)

//go:embed prompts/*.tmpl
var promptTemplateFS embed.FS

var promptTemplates = template.Must(template.ParseFS(promptTemplateFS, "prompts/*.tmpl"))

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

type workerStartupPromptData struct {
	CardID         string
	CardTitle      string
	WorktreeBranch string
}

type stagePromptData struct {
	CardID          string
	CardTitle       string
	WorktreeBranch  string
	Workspace       string
	Labels          string
	Description     string
	LabelGuidance   []labelGuidanceEntry
	PriorFeedback   []string
	AutomaticChecks []string
	Instructions    string
}

func renderPromptTemplate(name string, data any) string {
	var buf bytes.Buffer
	if err := promptTemplates.ExecuteTemplate(&buf, name, data); err != nil {
		panic(fmt.Sprintf("render embedded prompt template %q: %v", name, err))
	}
	return strings.ReplaceAll(buf.String(), "\r\n", "\n")
}

// buildWorkerStartupPrompt creates the concise startup prompt when the runner has
// native access to the scoped task MCP tools (task_read, task_attachment, task_comment, task_finish).
func buildWorkerStartupPrompt(card domain.Card, worktreeBranch string) string {
	return renderPromptTemplate("worker_startup.tmpl", workerStartupPromptData{
		CardID:         card.ID,
		CardTitle:      card.Title,
		WorktreeBranch: strings.TrimSpace(worktreeBranch),
	})
}

func buildStagePrompt(col domain.Column, card domain.Card, workflowBody, worktreeBranch string, tagDefs []domain.TagDef) string {
	return renderPromptTemplate("stage_prompt.tmpl", stagePromptData{
		CardID:          card.ID,
		CardTitle:       card.Title,
		WorktreeBranch:  strings.TrimSpace(worktreeBranch),
		Workspace:       card.EnvPath(),
		Labels:          strings.Join(card.Tags, ", "),
		Description:     strings.TrimSpace(card.Description),
		LabelGuidance:   collectLabelGuidance(card, tagDefs),
		PriorFeedback:   collectPriorFeedback(card),
		AutomaticChecks: collectAutomaticChecks(col, card, tagDefs),
		Instructions:    resolveStageInstructions(col, workflowBody),
	})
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
