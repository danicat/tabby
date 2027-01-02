// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danicat/tabby/internal/domain"
)

const (
	maxPlainTextBytes        = 256 << 10 // 256 KiB; well under mcpui.MaxToolResultBytes (1 MiB)
	maxBoardCardsText        = 50
	maxCardEventsText        = 25
	maxRunLogTailBytes       = 8 << 10 // 8 KiB
	maxConfigWorkspacesText  = 30
	maxGateOutputPreviewSize = 200
)

func formatBoardQueryText(
	b domain.Board,
	allCards []domain.CardSummary,
	paged []domain.CardSummary,
	total int,
	limit int,
	attention []AttentionItem,
	liveRuns []domain.LiveRun,
) string {
	shown := paged
	if len(shown) > maxBoardCardsText {
		shown = shown[:maxBoardCardsText]
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Board revision %d: %d card(s) matched (showing %d of %d), %d attention item(s), %d active run(s)\n",
		b.Revision, total, len(shown), total, len(attention), len(liveRuns))

	counts := make(map[string]int, len(b.Columns))
	for _, c := range allCards {
		counts[c.Column]++
	}

	sb.WriteString("\n## Columns\n")
	sb.WriteString("id | Label | mode/state | count | workflow | reject_to\n")
	for _, col := range b.Columns {
		modeState := string(col.Mode)
		if col.State != "" {
			modeState += "/" + string(col.State)
		}
		fmt.Fprintf(&sb, "%s | %s | %s | %d | %s | %s\n",
			col.ID,
			col.Label,
			modeState,
			counts[col.ID],
			dashIfEmpty(col.Workflow),
			dashIfEmpty(col.RejectTo),
		)
	}

	if len(attention) > 0 {
		sb.WriteString("\n## Attention\n")
		for _, a := range attention {
			target := formatAttentionTarget(a)
			fmt.Fprintf(&sb, "- [%s] %s %s: %s\n", a.Kind, target, a.Title, a.Detail)
		}
	}

	if len(liveRuns) > 0 {
		sb.WriteString("\n## Live Runs\n")
		for _, r := range liveRuns {
			if msg := strings.TrimSpace(r.LastMessage); msg != "" {
				fmt.Fprintf(&sb, "- %s [%s] run=%s: %s\n", r.CardID, r.ColumnID, r.RunID, msg)
			} else {
				fmt.Fprintf(&sb, "- %s [%s] run=%s\n", r.CardID, r.ColumnID, r.RunID)
			}
		}
	}

	sb.WriteString("\n## Cards\n")
	if len(shown) == 0 {
		sb.WriteString("(none)\n")
	} else {
		for _, c := range shown {
			sb.WriteString(formatCardLine(c))
			sb.WriteByte('\n')
		}
	}

	if total > maxBoardCardsText && limit == 0 {
		fmt.Fprintf(&sb, "\nShowing first %d of %d cards; filter by column, tag, query, or pass limit/offset to page.\n",
			maxBoardCardsText, total)
	} else if len(paged) > maxBoardCardsText {
		fmt.Fprintf(&sb, "\nShowing first %d of %d returned cards; pass a smaller limit/offset to page.\n",
			maxBoardCardsText, len(paged))
	}

	return capPlainText(strings.TrimRight(sb.String(), "\n"), maxPlainTextBytes)
}

func formatCardLine(c domain.CardSummary) string {
	var meta []string
	if ws := c.EnvPath(); ws != "" {
		meta = append(meta, fmt.Sprintf("env: %s (%s)", filepath.Base(ws), c.EnvMode()))
	}
	if len(c.Tags) > 0 {
		meta = append(meta, "tags: "+strings.Join(c.Tags, ", "))
	}
	switch {
	case c.ActiveRun != nil:
		meta = append(meta, "status: running")
	case c.Escalated:
		meta = append(meta, "status: escalated")
	case strings.TrimSpace(c.StageStatus) != "":
		meta = append(meta, "status: "+strings.TrimSpace(c.StageStatus))
	}
	if c.MediaCount > 0 {
		meta = append(meta, fmt.Sprintf("media: %d", c.MediaCount))
	}
	if len(meta) == 0 {
		return fmt.Sprintf("- %s [%s] %s", c.ID, c.Column, c.Title)
	}
	return fmt.Sprintf("- %s [%s] %s (%s)", c.ID, c.Column, c.Title, strings.Join(meta, "; "))
}

func formatAttentionTarget(a AttentionItem) string {
	switch {
	case a.CardID != "" && a.ColumnID != "":
		return fmt.Sprintf("%s (%s)", a.CardID, a.ColumnID)
	case a.CardID != "":
		return a.CardID
	case a.ColumnID != "":
		return a.ColumnID
	default:
		return "board"
	}
}

func formatCardQueryText(card domain.Card, mediaRefs []domain.MediaRef, totalEvents int, eventLimit int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "# %s: %s\n", card.ID, card.Title)
	fmt.Fprintf(&sb, "Column: %s | Revision: %d\n", card.Column, card.Revision)
	if ws := card.EnvPath(); ws != "" {
		fmt.Fprintf(&sb, "Environment: %s (%s)\n", ws, card.EnvMode())
	}
	if len(card.Tags) > 0 {
		fmt.Fprintf(&sb, "Tags: %s\n", strings.Join(card.Tags, ", "))
	}
	if card.Paired {
		sb.WriteString("Mode: Paired (skipped by automatic columns)\n")
	}
	fmt.Fprintf(&sb, "Created: %s | Updated: %s\n", formatTime(card.CreatedAt), formatTime(card.UpdatedAt))
	if card.Escalated {
		sb.WriteString("Escalated: true\n")
	}
	if card.ActiveRun != nil {
		fmt.Fprintf(&sb, "Active Run: %s (column: %s, backend: %s, claimed: %s, expires: %s)\n",
			card.ActiveRun.RunID,
			card.ActiveRun.ColumnID,
			card.ActiveRun.Backend,
			formatTime(card.ActiveRun.ClaimedAt),
			formatTime(card.ActiveRun.ExpiresAt),
		)
	}
	if card.FactStrip != nil {
		var parts []string
		if sha := strings.TrimSpace(card.FactStrip.HeadSHA); sha != "" {
			parts = append(parts, "head_sha="+sha)
		}
		if ds := strings.TrimSpace(card.FactStrip.DiffStat); ds != "" {
			parts = append(parts, "diff_stat="+ds)
		}
		if len(parts) > 0 {
			fmt.Fprintf(&sb, "Fact Strip: %s\n", strings.Join(parts, " | "))
		}
		if len(card.FactStrip.GateResults) > 0 {
			sb.WriteString("Gates:\n")
			for _, g := range card.FactStrip.GateResults {
				status := "pass"
				if !g.Passed {
					status = "fail"
				}
				tail := strings.TrimSpace(g.OutputTail)
				if tail != "" && !g.Passed {
					tail = singleLinePreview(tail, maxGateOutputPreviewSize)
					fmt.Fprintf(&sb, "- %s: %s (exit %d): %s\n", g.Name, status, g.ExitCode, tail)
				} else {
					fmt.Fprintf(&sb, "- %s: %s (exit %d)\n", g.Name, status, g.ExitCode)
				}
			}
		}
	}

	if len(mediaRefs) > 0 {
		sb.WriteString("Media:\n")
		for _, m := range mediaRefs {
			if m.BlobPath != "" {
				fmt.Fprintf(&sb, "- %s (blob_id: %s, kind: %s, mime: %s, size: %d bytes, blob_path: %s)\n",
					m.FileName, m.BlobID, m.Kind, m.MimeType, m.SizeBytes, m.BlobPath)
			} else {
				fmt.Fprintf(&sb, "- %s (blob_id: %s, kind: %s, mime: %s, size: %d bytes)\n",
					m.FileName, m.BlobID, m.Kind, m.MimeType, m.SizeBytes)
			}
		}
	}

	sb.WriteString("\n## Description\n")
	if strings.TrimSpace(card.Description) == "" {
		sb.WriteString("(empty)\n")
	} else {
		sb.WriteString(strings.TrimRight(card.Description, "\n"))
		sb.WriteByte('\n')
	}

	sb.WriteString("\n## Events\n")
	if len(card.Events) == 0 {
		sb.WriteString("(no events)\n")
	} else {
		events := card.Events
		if totalEvents < len(events) {
			totalEvents = len(events)
		}
		if eventLimit == 0 && len(events) > maxCardEventsText {
			events = events[len(events)-maxCardEventsText:]
		}
		if len(events) < totalEvents {
			omitted := totalEvents - len(events)
			fmt.Fprintf(&sb, "Showing most recent %d of %d events (%d omitted):\n", len(events), totalEvents, omitted)
		}
		for _, ev := range events {
			sb.WriteString(formatEventLine(ev))
			sb.WriteByte('\n')
		}
	}

	return capPlainText(strings.TrimRight(sb.String(), "\n"), maxPlainTextBytes)
}

func collectCardMediaRefs(card domain.Card) []domain.MediaRef {
	seen := make(map[string]struct{}, len(card.Media))
	var out []domain.MediaRef
	add := func(m domain.MediaRef) {
		if m.BlobID == "" {
			return
		}
		if _, ok := seen[m.BlobID]; ok {
			return
		}
		seen[m.BlobID] = struct{}{}
		out = append(out, m)
	}
	for _, m := range card.Media {
		add(m)
	}
	for _, ev := range card.Events {
		for _, m := range ev.Media {
			add(m)
		}
	}
	return out
}

func formatEventLine(ev domain.Event) string {
	var trans string
	switch {
	case ev.FromCol != "" && ev.ToCol != "":
		trans = fmt.Sprintf(" %s->%s", ev.FromCol, ev.ToCol)
	case ev.ToCol != "":
		trans = fmt.Sprintf(" ->%s", ev.ToCol)
	case ev.FromCol != "":
		trans = fmt.Sprintf(" %s", ev.FromCol)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "- %s [%s] %s%s", formatTime(ev.Timestamp), ev.Author, ev.Kind, trans)
	if len(ev.Media) > 0 {
		names := make([]string, 0, len(ev.Media))
		for _, m := range ev.Media {
			names = append(names, fmt.Sprintf("%s (%s)", m.FileName, m.BlobID))
		}
		fmt.Fprintf(&sb, " [media: %s]", strings.Join(names, ", "))
	}
	body := strings.TrimSpace(ev.Body)
	if body != "" {
		if strings.Contains(body, "\n") {
			sb.WriteString(":\n")
			for line := range strings.SplitSeq(body, "\n") {
				sb.WriteString("  ")
				sb.WriteString(line)
				sb.WriteByte('\n')
			}
			return strings.TrimRight(sb.String(), "\n")
		}
		sb.WriteString(": ")
		sb.WriteString(body)
	}
	return sb.String()
}

func formatRunsQueryText(liveRuns []domain.LiveRun, logText string) string {
	var sb strings.Builder
	if len(liveRuns) == 0 {
		sb.WriteString("0 active run(s).\n")
	} else {
		fmt.Fprintf(&sb, "%d active run(s):\n", len(liveRuns))
		for _, r := range liveRuns {
			fmt.Fprintf(&sb, "- run_id=%s | card=%s | column=%s | started=%s | last_activity=%s",
				r.RunID, r.CardID, r.ColumnID, formatTime(r.StartedAt), formatTime(r.LastActivityAt))
			if msg := strings.TrimSpace(r.LastMessage); msg != "" {
				fmt.Fprintf(&sb, " | last_message=%s", msg)
			}
			sb.WriteByte('\n')
		}
	}

	if logText != "" {
		sb.WriteString("\n## Run Log\n")
		sb.WriteString(tailUTF8(logText, maxRunLogTailBytes))
		if !strings.HasSuffix(logText, "\n") {
			sb.WriteByte('\n')
		}
	}

	return capPlainText(strings.TrimRight(sb.String(), "\n"), maxPlainTextBytes)
}

func formatConfigGetText(
	settings domain.Settings,
	settingsRev uint64,
	storage domain.StorageStatus,
	b domain.Board,
	workspaces []domain.DiscoveredWorkspace,
	workflows []domain.Workflow,
	tags []domain.TagDef,
	prompts []domain.Prompt,
) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Tabby config (board revision %d, settings revision %d)\n", b.Revision, settingsRev)
	fmt.Fprintf(&sb, "Theme: %s\n", dashIfEmpty(settings.Theme))
	fmt.Fprintf(&sb, "Show Prompts tab: %t\n", settings.ShowPrompts)
	fmt.Fprintf(&sb, "Inline mini-apps: %s\n", formatMiniAppsSummary(settings))
	fmt.Fprintf(&sb, "Google Cloud Storage enabled: %t\n", settings.EnableGCSStorage)
	if storage.Mode == domain.StorageModeBackup || storage.Mode == domain.StorageModeRemote {
		fmt.Fprintf(&sb, "Storage: %s (gs://%s/%s, status: %s)\n", storage.Mode, storage.Bucket, storage.Prefix, dashIfEmpty(storage.SyncState))
		if storage.Endpoint != "" {
			fmt.Fprintf(&sb, "Storage endpoint: %s\n", storage.Endpoint)
		}
		if storage.LastSyncedAt != nil {
			fmt.Fprintf(&sb, "Last synced: %s\n", formatTime(*storage.LastSyncedAt))
		}
		if storage.LastError != "" {
			fmt.Fprintf(&sb, "Storage error: %s\n", storage.LastError)
		}
	} else {
		fmt.Fprintf(&sb, "Storage: %s\n", dashIfEmpty(string(storage.Mode)))
		bucket, prefix, endpoint := storage.Bucket, storage.Prefix, storage.Endpoint
		if settings.Storage != nil {
			if bucket == "" {
				bucket = settings.Storage.Bucket
			}
			if prefix == "" {
				prefix = settings.Storage.Prefix
			}
			if endpoint == "" {
				endpoint = settings.Storage.Endpoint
			}
		}
		if bucket != "" || prefix != "" || endpoint != "" {
			var parts []string
			if bucket != "" {
				parts = append(parts, "bucket="+bucket)
			}
			if prefix != "" {
				parts = append(parts, "prefix="+prefix)
			}
			if endpoint != "" {
				parts = append(parts, "endpoint="+endpoint)
			}
			fmt.Fprintf(&sb, "Saved storage target: %s\n", strings.Join(parts, ", "))
		}
	}
	fmt.Fprintf(&sb, "Locked: %t\n", b.IsLocked())
	fmt.Fprintf(&sb, "Default model: %s\n", dashIfEmpty(b.DefaultModel))
	if len(settings.ExcludedReleaseWorkspaces) == 0 {
		sb.WriteString("Excluded release workspaces: (none)\n")
	} else {
		fmt.Fprintf(&sb, "Excluded release workspaces: %s\n", strings.Join(settings.ExcludedReleaseWorkspaces, ", "))
	}
	if len(b.WorkspaceRoots) == 0 {
		sb.WriteString("Workspace roots: (none)\n")
	} else {
		fmt.Fprintf(&sb, "Workspace roots: %s\n", strings.Join(b.WorkspaceRoots, ", "))
	}

	if len(workspaces) == 0 {
		sb.WriteString("Discovered workspaces (0): (none)\n")
	} else {
		shownWS := workspaces
		more := 0
		if len(shownWS) > maxConfigWorkspacesText {
			more = len(shownWS) - maxConfigWorkspacesText
			shownWS = shownWS[:maxConfigWorkspacesText]
		}
		names := make([]string, 0, len(shownWS))
		for _, ws := range shownWS {
			names = append(names, ws.Name)
		}
		if more > 0 {
			fmt.Fprintf(&sb, "Discovered workspaces (%d): %s (+%d more)\n", len(workspaces), strings.Join(names, ", "), more)
		} else {
			fmt.Fprintf(&sb, "Discovered workspaces (%d): %s\n", len(workspaces), strings.Join(names, ", "))
		}
	}

	fmt.Fprintf(&sb, "\n## Columns (%d)\n", len(b.Columns))
	for _, col := range b.Columns {
		fmt.Fprintf(&sb, "\n### %s\n", col.ID)
		fmt.Fprintf(&sb, "- id: %s | label: %s | mode: %s | state: %s\n",
			col.ID,
			col.Label,
			col.Mode,
			dashIfEmpty(string(col.State)),
		)
		fmt.Fprintf(&sb, "- marks_done: %t | requires_approval: %t\n",
			col.MarksDone,
			col.RequiresApproval,
		)
		fmt.Fprintf(&sb, "- workflow: %s | model: %s | reject_to: %s\n",
			dashIfEmpty(col.Workflow),
			dashIfEmpty(col.Model),
			dashIfEmpty(col.RejectTo),
		)
		fmt.Fprintf(&sb, "- max_retries: %d | max_parallel: %d | idle_timeout_sec: %d | hard_timeout_sec: %d\n",
			col.MaxRetries,
			col.MaxParallel,
			col.IdleTimeoutSec,
			col.HardTimeoutSec,
		)
		fmt.Fprintf(&sb, "- require_diff: %t | require_clean_git: %t | auto_merge: %t\n",
			col.RequireDiff,
			col.RequireCleanGit,
			col.AutoMerge,
		)
		formatColumnGates(&sb, col.Gates)
		formatColumnPrompt(&sb, col.Prompt)
	}

	fmt.Fprintf(&sb, "\n## Workflows (%d)\n", len(workflows))
	if len(workflows) == 0 {
		sb.WriteString("(none)\n")
	} else {
		for _, w := range workflows {
			if title := strings.TrimSpace(w.Title); title != "" {
				fmt.Fprintf(&sb, "- %s: %s\n", w.Name, title)
			} else {
				fmt.Fprintf(&sb, "- %s\n", w.Name)
			}
		}
	}

	fmt.Fprintf(&sb, "\n## Tags (%d)\n", len(tags))
	if len(tags) == 0 {
		sb.WriteString("(none)\n")
	} else {
		for _, t := range tags {
			sb.WriteString(formatTagSummaryLine(t))
			sb.WriteByte('\n')
		}
	}

	fmt.Fprintf(&sb, "\n## Prompts (%d)\n", len(prompts))
	if len(prompts) == 0 {
		sb.WriteString("(none)\n")
	} else {
		for _, p := range prompts {
			fmt.Fprintf(&sb, "- %s\n", p.Name)
		}
	}

	return capPlainText(strings.TrimRight(sb.String(), "\n"), maxPlainTextBytes)
}

func formatWorkflowsListText(workflows []domain.Workflow) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%d workflow(s):\n", len(workflows))
	if len(workflows) == 0 {
		sb.WriteString("(none)")
		return sb.String()
	}
	for _, w := range workflows {
		if title := strings.TrimSpace(w.Title); title != "" {
			fmt.Fprintf(&sb, "\n## %s: %s\n", w.Name, title)
		} else {
			fmt.Fprintf(&sb, "\n## %s\n", w.Name)
		}
		if body := strings.TrimSpace(w.Body); body != "" {
			sb.WriteString(body)
			sb.WriteByte('\n')
		} else {
			sb.WriteString("(empty)\n")
		}
	}
	return capPlainText(strings.TrimRight(sb.String(), "\n"), maxPlainTextBytes)
}

func formatTagsListText(tags []domain.TagDef) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%d tag(s):\n", len(tags))
	if len(tags) == 0 {
		sb.WriteString("(none)")
		return sb.String()
	}
	for _, t := range tags {
		suffix := ""
		if t.SkipGitGates {
			suffix = " | skip_git_gates: true"
		}
		fmt.Fprintf(&sb, "- %s | color: %s | background: %s | description: %s%s\n",
			t.Name,
			dashIfEmpty(t.Color),
			dashIfEmpty(t.Background),
			dashIfEmpty(t.Description),
			suffix,
		)
	}
	return capPlainText(strings.TrimRight(sb.String(), "\n"), maxPlainTextBytes)
}

func formatPromptsListText(prompts []domain.Prompt) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%d prompt(s):\n", len(prompts))
	if len(prompts) == 0 {
		sb.WriteString("(none)")
		return sb.String()
	}
	for _, p := range prompts {
		fmt.Fprintf(&sb, "\n## %s\n", p.Name)
		if body := strings.TrimSpace(p.Body); body != "" {
			sb.WriteString(body)
			sb.WriteByte('\n')
		} else {
			sb.WriteString("(empty)\n")
		}
	}
	return capPlainText(strings.TrimRight(sb.String(), "\n"), maxPlainTextBytes)
}

func formatTagSummaryLine(t domain.TagDef) string {
	color := strings.TrimSpace(t.Color)
	bg := strings.TrimSpace(t.Background)
	desc := strings.TrimSpace(t.Description)
	var style string
	switch {
	case color != "" && bg != "":
		style = color + "/" + bg
	case color != "":
		style = color
	case bg != "":
		style = bg
	}
	suffix := ""
	if t.SkipGitGates {
		suffix = " [skips Git gates]"
	}
	switch {
	case style != "" && desc != "":
		return fmt.Sprintf("- %s%s: %s - %s", t.Name, suffix, style, desc)
	case style != "":
		return fmt.Sprintf("- %s%s: %s", t.Name, suffix, style)
	case desc != "":
		return fmt.Sprintf("- %s%s: %s", t.Name, suffix, desc)
	default:
		return fmt.Sprintf("- %s%s", t.Name, suffix)
	}
}

func formatMiniAppsSummary(settings domain.Settings) string {
	state := "enabled"
	if !settings.IsMiniAppsEnabled() {
		state = "disabled"
	}
	defs := domain.RegisteredMiniApps()
	if len(defs) == 0 {
		return state
	}
	parts := make([]string, 0, len(defs))
	for _, def := range defs {
		val := "on"
		if settings.MiniApps != nil && settings.MiniApps.Apps != nil {
			if enabled, ok := settings.MiniApps.Apps[def.ID]; ok && !enabled {
				val = "off"
			}
		}
		parts = append(parts, fmt.Sprintf("%s=%s", def.ID, val))
	}
	return fmt.Sprintf("%s (%s)", state, strings.Join(parts, ", "))
}

func formatColumnGates(sb *strings.Builder, gates []domain.GateCmd) {
	if len(gates) == 0 {
		sb.WriteString("- gates: (none)\n")
		return
	}
	sb.WriteString("- gates:\n")
	for _, g := range gates {
		fmt.Fprintf(sb, "  - name: %s\n", g.Name)
		if strings.Contains(g.Command, "\n") {
			sb.WriteString("    command:\n")
			for line := range strings.SplitSeq(g.Command, "\n") {
				if line == "" {
					sb.WriteByte('\n')
				} else {
					sb.WriteString("      ")
					sb.WriteString(line)
					sb.WriteByte('\n')
				}
			}
		} else {
			fmt.Fprintf(sb, "    command: %s\n", g.Command)
		}
		if g.Timeout > 0 {
			fmt.Fprintf(sb, "    timeout: %d (%s)\n", int64(g.Timeout), g.Timeout.String())
		} else {
			sb.WriteString("    timeout: 0\n")
		}
	}
}

func formatColumnPrompt(sb *strings.Builder, prompt string) {
	if prompt == "" {
		sb.WriteString("- prompt: (none)\n")
		return
	}
	if !strings.Contains(prompt, "\n") && prompt == strings.TrimSpace(prompt) && prompt != "(none)" {
		fmt.Fprintf(sb, "- prompt: %s\n", prompt)
		return
	}
	sb.WriteString("- prompt:\n")
	for line := range strings.SplitSeq(prompt, "\n") {
		if line == "" {
			sb.WriteByte('\n')
		} else {
			sb.WriteString("    ")
			sb.WriteString(line)
			sb.WriteByte('\n')
		}
	}
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.UTC().Format(time.RFC3339)
}

func dashIfEmpty(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return "-"
	}
	return trimmed
}

func singleLinePreview(s string, maxBytes int) string {
	compact := strings.Join(strings.Fields(s), " ")
	if len(compact) <= maxBytes {
		return compact
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(compact[cut]) {
		cut--
	}
	return compact[:cut] + "..."
}

func tailUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	const prefix = "[... log truncated to last 8 KiB ...]\n"
	budget := maxBytes - len(prefix)
	if budget <= 0 {
		budget = maxBytes
	}
	start := len(s) - budget
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return prefix + s[start:]
}

func capPlainText(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	const suffix = "\n[... output truncated ...]"
	budget := maxBytes - len(suffix)
	if budget <= 0 {
		return s[:maxBytes]
	}
	for budget > 0 && !utf8.RuneStart(s[budget]) {
		budget--
	}
	return s[:budget] + suffix
}
