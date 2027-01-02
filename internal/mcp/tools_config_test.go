// SPDX-License-Identifier: Apache-2.0

package mcp_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/danicat/tabby/internal/domain"
	tabbymcp "github.com/danicat/tabby/internal/mcp"
)

func TestConfigGetExposesAllBoardAndColumnSettings(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	wsRoot := t.TempDir()
	repoA := filepath.Join(wsRoot, "repo-a")
	if err := os.MkdirAll(filepath.Join(repoA, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	cols := domain.DefaultColumns()
	for i := range cols {
		if cols[i].ID == "in_progress" {
			cols[i].Model = "gemini-4-neon"
			cols[i].MaxParallel = 3
			cols[i].IdleTimeoutSec = 1500
			cols[i].HardTimeoutSec = 5400
			cols[i].RequireDiff = true
			cols[i].RequireCleanGit = true
			cols[i].AutoMerge = true
			cols[i].Prompt = "Run unit tests first.\nVerify edge cases before finishing."
			cols[i].Gates = []domain.GateCmd{
				{Name: "unit-tests", Command: "go test ./...", Timeout: 90 * time.Second},
				{Name: "pipe-check", Command: "go vet ./... | tee vet.log"},
			}
		}
	}

	unlocked := false
	res, upd := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":                      "update",
		"locked":                      unlocked,
		"default_model":               "gemini-4-flash",
		"workspace_roots":             []string{wsRoot},
		"excluded_release_workspaces": []string{"legacy-repo", "sandbox-repo"},
		"columns":                     cols,
	})
	if res.IsError || !upd.OK {
		t.Fatalf("seed config update failed: %+v", res)
	}

	res, got := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{"action": "get"})
	if res.IsError || !got.OK || got.Board == nil || got.Settings == nil {
		t.Fatalf("config get failed: %+v %+v", res, got)
	}

	text := resultText(t, res)
	for _, want := range []string{
		"Locked: false",
		"Excluded release workspaces: legacy-repo, sandbox-repo",
		"id: in_progress",
		"label: Execute",
		"mode: automatic",
		"state: play",
		"marks_done: false",
		"requires_approval: false",
		"workflow: in_progress",
		"model: gemini-4-neon",
		"reject_to: ready",
		"max_retries: 5",
		"max_parallel: 3",
		"idle_timeout_sec: 1500",
		"hard_timeout_sec: 5400",
		"require_diff: true",
		"require_clean_git: true",
		"auto_merge: true",
		"name: unit-tests",
		"command: go test ./...",
		"timeout: 90000000000 (1m30s)",
		"name: pipe-check",
		"command: go vet ./... | tee vet.log",
		"timeout: 0",
		"Run unit tests first.",
		"Verify edge cases before finishing.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("tabby_config(action: \"get\") text missing %q\ngot:\n%s", want, text)
		}
	}

	// Structured payload also carries explicit locked and all column settings.
	if got.Board.Locked == nil || *got.Board.Locked != false {
		t.Fatalf("expected structured board.locked=false, got %v", got.Board.Locked)
	}
	if !reflect.DeepEqual(got.Settings.ExcludedReleaseWorkspaces, []string{"legacy-repo", "sandbox-repo"}) {
		t.Fatalf("unexpected excluded_release_workspaces: %+v", got.Settings.ExcludedReleaseWorkspaces)
	}
	gotExec := got.Board.FindColumn("in_progress")
	if gotExec == nil {
		t.Fatal("in_progress column missing")
	}
	wantExec := cols[2]
	if !reflect.DeepEqual(*gotExec, wantExec) {
		t.Fatalf("structured in_progress mismatch:\ngot:  %+v\nwant: %+v", *gotExec, wantExec)
	}

	// Clearing excluded_release_workspaces shows "(none)" again while preserving locked=false and columns.
	res, upd = callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":                      "update",
		"excluded_release_workspaces": []string{},
	})
	if res.IsError || !upd.OK {
		t.Fatalf("clear excluded_release_workspaces failed: %+v", res)
	}
	res, _ = callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{"action": "get"})
	if res.IsError {
		t.Fatalf("config get after clear failed: %+v", res)
	}
	afterClearText := resultText(t, res)
	if !strings.Contains(afterClearText, "Excluded release workspaces: (none)") {
		t.Errorf("expected cleared excluded_release_workspaces to display (none), got:\n%s", afterClearText)
	}
	if !strings.Contains(afterClearText, "Locked: false") {
		t.Errorf("expected Locked: false to persist after updating settings, got:\n%s", afterClearText)
	}
}

func TestConfigGetDefaultShowsLockedAndEmptyExcludedWorkspaces(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	res, got := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{"action": "get"})
	if res.IsError || !got.OK || got.Board == nil {
		t.Fatalf("config get failed: %+v", res)
	}

	text := resultText(t, res)
	for _, want := range []string{
		"Locked: true",
		"Excluded release workspaces: (none)",
		"max_parallel: 0",
		"idle_timeout_sec: 0",
		"hard_timeout_sec: 0",
		"require_diff: true",
		"require_clean_git: true",
		"auto_merge: true",
		"prompt: (none)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("default config get text missing %q\ngot:\n%s", want, text)
		}
	}

	// Structured board.locked should be explicitly populated (default true) even on a fresh board.
	if got.Board.Locked == nil || !*got.Board.Locked {
		t.Fatalf("expected fresh board structured locked to be explicitly true, got %v", got.Board.Locked)
	}
}

func TestConfigGetAndUpdateFullColumnsRoundTripFromTextOnly(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	seeded := domain.DefaultColumns()
	for i := range seeded {
		switch seeded[i].ID {
		case "in_progress":
			seeded[i].Model = "gemini-4-neon"
			seeded[i].MaxRetries = 7
			seeded[i].MaxParallel = 3
			seeded[i].IdleTimeoutSec = 1500
			seeded[i].HardTimeoutSec = 5400
			seeded[i].RequireDiff = true
			seeded[i].RequireCleanGit = true
			seeded[i].AutoMerge = true
			seeded[i].Prompt = "Line 1: run all checks.\n\nLine 3: include - bullets | and pipes."
			seeded[i].Gates = []domain.GateCmd{
				{Name: "unit", Command: "go test ./...", Timeout: 90 * time.Second},
				{Name: "vet", Command: "go vet ./... | tee vet.log"},
			}
		case "qa":
			seeded[i].State = domain.ColumnStatePlay
			seeded[i].MaxParallel = 2
			seeded[i].IdleTimeoutSec = 600
			seeded[i].HardTimeoutSec = 1800
			seeded[i].Prompt = "Verify acceptance criteria directly."
			seeded[i].Gates = []domain.GateCmd{
				{Name: "smoke", Command: "npm test", Timeout: 3 * time.Minute},
			}
		}
	}

	res, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":                      "update",
		"locked":                      true,
		"default_model":               "gemini-4-flash",
		"excluded_release_workspaces": []string{"archive-repo"},
		"columns":                     seeded,
	})
	if res.IsError {
		t.Fatalf("seed update failed: %+v", res)
	}

	// Read config using ONLY the plain-text output of tabby_config(action: "get").
	res, _ = callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{"action": "get"})
	if res.IsError {
		t.Fatalf("config get failed: %+v", res)
	}
	parsedCols := parseColumnsFromConfigText(t, resultText(t, res))
	if !reflect.DeepEqual(parsedCols, seeded) {
		t.Fatalf("columns reconstructed from tabby_config(action: \"get\") text differ from persisted columns:\ngot:  %+v\nwant: %+v", parsedCols, seeded)
	}

	// Change ONE property on in_progress (model) and ONE property on qa (state) and round-trip via update.
	wantCols := make([]domain.Column, len(parsedCols))
	copy(wantCols, parsedCols)
	for i := range wantCols {
		if wantCols[i].ID == "in_progress" {
			wantCols[i].Model = "gemini-4-pro"
		}
		if wantCols[i].ID == "qa" {
			wantCols[i].State = domain.ColumnStatePaused
		}
	}

	res, upd := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":  "update",
		"columns": wantCols,
	})
	if res.IsError || !upd.OK {
		t.Fatalf("round-trip update failed: %+v", res)
	}

	// Verify persisted board and settings on disk match with zero loss.
	persistedBoard, err := h.repo.GetBoard(t.Context())
	if err != nil {
		t.Fatalf("GetBoard: %v", err)
	}
	if !reflect.DeepEqual(persistedBoard.Columns, wantCols) {
		t.Fatalf("persisted columns lost fields after text round-trip:\ngot:  %+v\nwant: %+v", persistedBoard.Columns, wantCols)
	}
	if !persistedBoard.IsLocked() {
		t.Fatal("expected board lock to remain true")
	}
	if persistedBoard.DefaultModel != "gemini-4-flash" {
		t.Fatalf("expected default_model preserved, got %q", persistedBoard.DefaultModel)
	}
	persistedSettings, err := h.repo.GetSettings(t.Context())
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if !reflect.DeepEqual(persistedSettings.ExcludedReleaseWorkspaces, []string{"archive-repo"}) {
		t.Fatalf("expected excluded_release_workspaces preserved, got %+v", persistedSettings.ExcludedReleaseWorkspaces)
	}
}

func TestConfigUpdateColumnPatchLosslessAndFailClosed(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	seeded := domain.DefaultColumns()
	for i := range seeded {
		if seeded[i].ID == "in_progress" {
			seeded[i].Model = "gemini-4-neon"
			seeded[i].MaxRetries = 6
			seeded[i].MaxParallel = 4
			seeded[i].IdleTimeoutSec = 1200
			seeded[i].HardTimeoutSec = 3600
			seeded[i].RequireDiff = true
			seeded[i].RequireCleanGit = true
			seeded[i].AutoMerge = true
			seeded[i].Prompt = "Custom prompt line 1\nCustom prompt line 2"
			seeded[i].Gates = []domain.GateCmd{
				{Name: "unit", Command: "go test ./...", Timeout: 2 * time.Minute},
			}
		}
	}

	res, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":  "update",
		"theme":   "dark",
		"locked":  true,
		"columns": seeded,
	})
	if res.IsError {
		t.Fatalf("seed update failed: %+v", res)
	}

	// 1. Patch ONLY model on in_progress while board is locked: every other field must stay intact.
	res, upd := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update",
		"column_patch": map[string]any{
			"id":    "in_progress",
			"model": "gemini-4-ultra",
		},
	})
	if res.IsError || !upd.OK || upd.Board == nil {
		t.Fatalf("column_patch model failed: %+v", res)
	}
	wantCols := make([]domain.Column, len(seeded))
	copy(wantCols, seeded)
	wantCols[2].Model = "gemini-4-ultra"
	if !reflect.DeepEqual(upd.Board.Columns, wantCols) {
		t.Fatalf("column_patch model did not preserve all other fields:\ngot:  %+v\nwant: %+v", upd.Board.Columns, wantCols)
	}

	// 2. Patch ONLY state on qa: every other column and field stays intact.
	res, upd = callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update",
		"column_patch": map[string]any{
			"id":    "qa",
			"state": "paused",
		},
	})
	if res.IsError || !upd.OK || upd.Board == nil {
		t.Fatalf("column_patch state failed: %+v", res)
	}
	wantCols[3].State = domain.ColumnStatePaused
	if !reflect.DeepEqual(upd.Board.Columns, wantCols) {
		t.Fatalf("column_patch state did not preserve all other fields:\ngot:  %+v\nwant: %+v", upd.Board.Columns, wantCols)
	}

	// 3. Explicit clearing of optional fields via column_patch works cleanly.
	res, upd = callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action": "update",
		"column_patch": map[string]any{
			"id":               "in_progress",
			"model":            "",
			"prompt":           "",
			"workflow":         "",
			"reject_to":        "",
			"gates":            []any{},
			"auto_merge":       false,
			"max_parallel":     0,
			"idle_timeout_sec": 0,
			"hard_timeout_sec": 0,
		},
	})
	if res.IsError || !upd.OK || upd.Board == nil {
		t.Fatalf("column_patch clear failed: %+v", res)
	}
	execCol := upd.Board.FindColumn("in_progress")
	if execCol == nil || execCol.Model != "" || execCol.Prompt != "" || execCol.Workflow != "" ||
		execCol.RejectTo != "" || len(execCol.Gates) != 0 || execCol.AutoMerge ||
		execCol.MaxParallel != 0 || execCol.IdleTimeoutSec != 0 || execCol.HardTimeoutSec != 0 {
		t.Fatalf("expected cleared fields on in_progress, got %+v", execCol)
	}
	// Untouched fields must still be preserved.
	if !execCol.RequireDiff || !execCol.RequireCleanGit || execCol.MaxRetries != 6 {
		t.Fatalf("expected untouched fields preserved on in_progress, got %+v", execCol)
	}

	// 4. Fail-closed validation checks (and atomicity with settings.json).
	res, _ = callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":       "update",
		"columns":      wantCols,
		"column_patch": map[string]any{"id": "in_progress", "model": "x"},
	})
	if !res.IsError || !strings.Contains(resultText(t, res), "both columns and column_patch") {
		t.Fatalf("expected error when passing both columns and column_patch, got %+v", res)
	}

	for _, tc := range []struct {
		name  string
		args  map[string]any
		match string
	}{
		{
			name: "missing_id",
			args: map[string]any{
				"action":       "update",
				"theme":        "light",
				"column_patch": map[string]any{"model": "x"},
			},
			match: `missing properties: ["id"]`,
		},
		{
			name: "blank_id",
			args: map[string]any{
				"action":       "update",
				"theme":        "light",
				"column_patch": map[string]any{"id": "   ", "model": "x"},
			},
			match: "column_patch.id is required",
		},
		{
			name: "unknown_id",
			args: map[string]any{
				"action":       "update",
				"theme":        "light",
				"column_patch": map[string]any{"id": "does_not_exist", "model": "x"},
			},
			match: "unknown column ID",
		},
		{
			name: "empty_state",
			args: map[string]any{
				"action":       "update",
				"theme":        "light",
				"column_patch": map[string]any{"id": "qa", "state": ""},
			},
			match: "state cannot be empty",
		},
		{
			name: "invalid_state",
			args: map[string]any{
				"action":       "update",
				"theme":        "light",
				"column_patch": map[string]any{"id": "qa", "state": "sleeping"},
			},
			match: "Invalid column_patch",
		},
		{
			name: "hard_timeout_below_idle_timeout",
			args: map[string]any{
				"action":       "update",
				"theme":        "light",
				"column_patch": map[string]any{"id": "in_progress", "idle_timeout_sec": 1200, "hard_timeout_sec": 600},
			},
			match: "hard_timeout_sec",
		},
		{
			name: "storage_conflict",
			args: map[string]any{
				"action":       "update",
				"storage":      map[string]any{"mode": "local"},
				"column_patch": map[string]any{"id": "qa", "state": "play"},
			},
			match: "Cannot modify board fields",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", tc.args)
			if !res.IsError || !strings.Contains(resultText(t, res), tc.match) {
				t.Fatalf("expected error containing %q, got isError=%v text=%q", tc.match, res.IsError, resultText(t, res))
			}
			// Verify theme remained "dark" (atomic rejection before SaveSettings).
			settings, err := h.repo.GetSettings(t.Context())
			if err != nil {
				t.Fatalf("GetSettings: %v", err)
			}
			if settings.Theme != "dark" {
				t.Fatalf("failed column_patch mutated theme to %q", settings.Theme)
			}
		})
	}
}

func TestColumnSchemaParityWithConfigGetAndColumnPatch(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	res, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{"action": "get"})
	if res.IsError {
		t.Fatalf("config get failed: %+v", res)
	}
	text := resultText(t, res)

	patchFields := make(map[string]bool)
	patchType := reflect.TypeFor[tabbymcp.ColumnPatch]()
	for i := range patchType.NumField() {
		tag := strings.Split(patchType.Field(i).Tag.Get("json"), ",")[0]
		if tag != "" && tag != "-" {
			patchFields[tag] = true
		}
	}

	colType := reflect.TypeFor[domain.Column]()
	for i := range colType.NumField() {
		tag := strings.Split(colType.Field(i).Tag.Get("json"), ",")[0]
		if tag == "" || tag == "-" {
			continue
		}
		if !patchFields[tag] {
			t.Errorf("ColumnPatch is missing field for domain.Column JSON key %q", tag)
		}
		if !strings.Contains(text, tag+":") {
			t.Errorf("tabby_config(action: \"get\") text is missing domain.Column JSON key %q", tag)
		}
	}

	// Verify column_patch nested schema properties all have jsonschema descriptions.
	listed, err := sess.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	var cfgSchema map[string]any
	for _, tool := range listed.Tools {
		if tool.Name == "tabby_config" {
			raw, err := json.Marshal(tool.InputSchema)
			if err != nil {
				t.Fatalf("marshal tabby_config schema: %v", err)
			}
			if err := json.Unmarshal(raw, &cfgSchema); err != nil {
				t.Fatalf("unmarshal tabby_config schema: %v", err)
			}
		}
	}
	props, _ := cfgSchema["properties"].(map[string]any)
	cpProp, _ := props["column_patch"].(map[string]any)
	cpNested, _ := cpProp["properties"].(map[string]any)
	if len(cpNested) < colType.NumField() {
		t.Fatalf("expected column_patch schema to expose all %d Column fields, got %d (%+v)", colType.NumField(), len(cpNested), cpNested)
	}
	for name, rawProp := range cpNested {
		propMap, _ := rawProp.(map[string]any)
		desc, _ := propMap["description"].(string)
		if strings.TrimSpace(desc) == "" {
			t.Errorf("tabby_config.column_patch property %q is missing a jsonschema description", name)
		}
	}
}

// parseColumnsFromConfigText parses the ## Columns section of tabby_config(action: "get")
// plain-text output back into []domain.Column without consulting structuredContent or board.yaml.
func parseColumnsFromConfigText(t *testing.T, text string) []domain.Column {
	t.Helper()
	lines := strings.Split(text, "\n")

	inColumns := false
	var cols []domain.Column
	var cur *domain.Column
	flush := func() {
		if cur != nil {
			cols = append(cols, *cur)
			cur = nil
		}
	}

	unDash := func(v string) string {
		if v == "-" {
			return ""
		}
		return v
	}
	parseBool := func(k, v string) bool {
		b, err := strconv.ParseBool(v)
		if err != nil {
			t.Fatalf("parse bool %s=%q: %v", k, v, err)
		}
		return b
	}
	parseInt := func(k, v string) int {
		n, err := strconv.Atoi(v)
		if err != nil {
			t.Fatalf("parse int %s=%q: %v", k, v, err)
		}
		return n
	}

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.HasPrefix(line, "## Columns") {
			inColumns = true
			continue
		}
		if !inColumns {
			continue
		}
		if strings.HasPrefix(line, "## ") {
			flush()
			break
		}
		if strings.HasPrefix(line, "### ") {
			flush()
			cur = &domain.Column{}
			continue
		}
		if cur == nil || strings.TrimSpace(line) == "" {
			continue
		}
		switch {
		case line == "- gates: (none)":
			cur.Gates = nil
		case line == "- gates:":
			for i+1 < len(lines) && strings.HasPrefix(lines[i+1], "  - name: ") {
				i++
				g := domain.GateCmd{Name: strings.TrimPrefix(lines[i], "  - name: ")}
				i++
				if i >= len(lines) {
					t.Fatalf("unexpected EOF reading gate command for %q", g.Name)
				}
				if lines[i] == "    command:" {
					var cmdLines []string
					for i+1 < len(lines) && !strings.HasPrefix(lines[i+1], "    timeout: ") {
						i++
						cmdLines = append(cmdLines, strings.TrimPrefix(lines[i], "      "))
					}
					g.Command = strings.Join(cmdLines, "\n")
				} else {
					g.Command = strings.TrimPrefix(lines[i], "    command: ")
				}
				i++
				if i >= len(lines) || !strings.HasPrefix(lines[i], "    timeout: ") {
					t.Fatalf("expected timeout line for gate %q", g.Name)
				}
				rawTimeout := strings.Fields(strings.TrimPrefix(lines[i], "    timeout: "))[0]
				ns, err := strconv.ParseInt(rawTimeout, 10, 64)
				if err != nil {
					t.Fatalf("parse timeout %q: %v", rawTimeout, err)
				}
				g.Timeout = time.Duration(ns)
				cur.Gates = append(cur.Gates, g)
			}
		case line == "- prompt: (none)":
			cur.Prompt = ""
		case strings.HasPrefix(line, "- prompt: "):
			cur.Prompt = strings.TrimPrefix(line, "- prompt: ")
		case line == "- prompt:":
			var promptLines []string
			for i+1 < len(lines) {
				next := lines[i+1]
				if strings.HasPrefix(next, "### ") || strings.HasPrefix(next, "## ") {
					break
				}
				// Stop before the blank separator line immediately preceding the next section.
				if next == "" && i+2 < len(lines) && (strings.HasPrefix(lines[i+2], "### ") || strings.HasPrefix(lines[i+2], "## ")) {
					break
				}
				i++
				if next == "" {
					promptLines = append(promptLines, "")
				} else {
					promptLines = append(promptLines, strings.TrimPrefix(next, "    "))
				}
			}
			cur.Prompt = strings.Join(promptLines, "\n")
		case strings.HasPrefix(line, "- "):
			for part := range strings.SplitSeq(strings.TrimPrefix(line, "- "), " | ") {
				k, v, ok := strings.Cut(part, ": ")
				if !ok {
					t.Fatalf("unexpected column field part %q", part)
				}
				switch k {
				case "id":
					cur.ID = v
				case "label":
					cur.Label = v
				case "mode":
					cur.Mode = domain.ColumnMode(v)
				case "state":
					cur.State = domain.ColumnState(unDash(v))
				case "marks_done":
					cur.MarksDone = parseBool(k, v)
				case "requires_approval":
					cur.RequiresApproval = parseBool(k, v)
				case "workflow":
					cur.Workflow = unDash(v)
				case "model":
					cur.Model = unDash(v)
				case "reject_to":
					cur.RejectTo = unDash(v)
				case "max_retries":
					cur.MaxRetries = parseInt(k, v)
				case "max_parallel":
					cur.MaxParallel = parseInt(k, v)
				case "idle_timeout_sec":
					cur.IdleTimeoutSec = parseInt(k, v)
				case "hard_timeout_sec":
					cur.HardTimeoutSec = parseInt(k, v)
				case "require_diff":
					cur.RequireDiff = parseBool(k, v)
				case "require_clean_git":
					cur.RequireCleanGit = parseBool(k, v)
				case "auto_merge":
					cur.AutoMerge = parseBool(k, v)
				default:
					t.Fatalf("unknown column key %q in config text", k)
				}
			}
		}
	}
	flush()
	return cols
}
