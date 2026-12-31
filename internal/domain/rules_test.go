// SPDX-License-Identifier: Apache-2.0

package domain_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/danicat/tabby/internal/domain"
)

func TestValidateColumnsGeneric(t *testing.T) {
	cols := []domain.Column{
		{ID: "intake", Label: "Intake", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
		{ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, RequireDiff: true, MaxRetries: 3, RejectTo: "intake", Gates: []domain.GateCmd{{Name: "unit", Command: "go test ./...", Timeout: time.Minute}}},
		{ID: "shipped", Label: "Shipped", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	}
	if err := domain.ValidateColumns(cols); err != nil {
		t.Fatalf("expected custom generic columns to validate, got: %v", err)
	}

	cases := []struct {
		name string
		cols []domain.Column
	}{
		{"empty", nil},
		{"duplicate_id", []domain.Column{{ID: "a", Label: "A", Mode: domain.ColumnModeManual}, {ID: "a", Label: "A2", Mode: domain.ColumnModeManual}}},
		{"reserved_all", []domain.Column{{ID: "all", Label: "All", Mode: domain.ColumnModeManual}}},
		{"bad_mode", []domain.Column{{ID: "a", Label: "A", Mode: "job"}}},
		{"bad_state", []domain.Column{{ID: "a", Label: "A", Mode: domain.ColumnModeManual, State: "running"}}},
		{"bad_reject_target", []domain.Column{{ID: "a", Label: "A", Mode: domain.ColumnModeAutomatic, RejectTo: "missing"}}},
		{"self_reject", []domain.Column{{ID: "a", Label: "A", Mode: domain.ColumnModeAutomatic, RejectTo: "a"}}},
		{"bad_gate", []domain.Column{{ID: "a", Label: "A", Mode: domain.ColumnModeAutomatic, Gates: []domain.GateCmd{{Name: "x"}}}}},
		{"negative_retries", []domain.Column{{ID: "a", Label: "A", Mode: domain.ColumnModeAutomatic, MaxRetries: -1}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := domain.ValidateColumns(tc.cols); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestHydrateCardBouncesAndEscalation(t *testing.T) {
	now := time.Now().UTC()
	c := domain.Card{
		ID:     "T-0001",
		Column: "build",
		Events: []domain.Event{
			{Kind: "bounced", Author: domain.AuthorAgent, FromCol: "build", Timestamp: now},
			{Kind: "bounced", Author: domain.AuthorHuman, FromCol: "build", Timestamp: now.Add(time.Second)},
			{Kind: "bounces_reset", Author: domain.AuthorHuman, Timestamp: now.Add(2 * time.Second)},
			{Kind: "bounced", Author: domain.AuthorAgent, FromCol: "build", Timestamp: now.Add(3 * time.Second)},
			{Kind: "bounced", Author: domain.AuthorAgent, FromCol: "build", Timestamp: now.Add(4 * time.Second)},
			{Kind: "escalated", Author: domain.AuthorAgent, FromCol: "build", Body: "Retry limit reached", Timestamp: now.Add(5 * time.Second)},
		},
	}
	domain.HydrateCard(&c)

	if c.Bounces != 2 {
		t.Fatalf("want 2 post-reset agent bounces, got %d", c.Bounces)
	}
	if !c.Escalated {
		t.Fatal("expected Escalated=true")
	}
	if !domain.ShouldEscalate(domain.Column{ID: "build", MaxRetries: 2}, c.Events) {
		t.Fatal("expected ShouldEscalate=true at limit 2")
	}
	if domain.ShouldEscalate(domain.Column{ID: "build", MaxRetries: 3}, c.Events) {
		t.Fatal("expected ShouldEscalate=false below limit 3")
	}
	if sum := c.Summary(); !sum.Escalated || sum.StageStatus != "escalated" || sum.Bounces != 2 {
		t.Fatalf("unexpected CardSummary: %+v", sum)
	}

	// Human comment clears escalation.
	c.Events = append(c.Events, domain.Event{Kind: "commented", Author: domain.AuthorHuman, Body: "Try again", Timestamp: now.Add(6 * time.Second)})
	domain.HydrateCard(&c)
	if c.Escalated {
		t.Fatal("expected human comment to clear Escalated")
	}
}

func TestBoardHelpersCheckboxesAndPaths(t *testing.T) {
	b := domain.Board{
		DefaultModel: "board-model",
		Columns: []domain.Column{
			{ID: "stage_a", Label: "A", Mode: domain.ColumnModeManual},
			{ID: "stage_b", Label: "B", Mode: domain.ColumnModeAutomatic, Model: "col-model"},
			{ID: "stage_c", Label: "C", Mode: domain.ColumnModeManual, MarksDone: true},
		},
	}
	if err := domain.ValidateBoard(b); err != nil {
		t.Fatalf("ValidateBoard: %v", err)
	}
	if got := b.EffectiveModel("stage_b"); got != "col-model" {
		t.Fatalf("got %q, want col-model", got)
	}
	if got := b.EffectiveModel("stage_a"); got != "board-model" {
		t.Fatalf("got %q, want board-model", got)
	}
	if next := b.NextColumn("stage_a"); next == nil || next.ID != "stage_b" {
		t.Fatalf("unexpected NextColumn: %+v", next)
	}
	if next := b.NextColumn("stage_c"); next != nil {
		t.Fatalf("expected nil NextColumn at end, got %+v", next)
	}
	if !b.MarksDoneSet()["stage_c"] {
		t.Fatal("expected stage_c in MarksDoneSet")
	}

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir: %v", err)
	}
	if got, err := domain.ExpandHomePath("~"); err != nil || got != home {
		t.Fatalf("ExpandHomePath(~) = %q, %v; want %q", got, err, home)
	}
	if got, err := domain.ExpandHomePath("~/projects/demo"); err != nil || got != filepath.Join(home, "projects", "demo") {
		t.Fatalf("ExpandHomePath(~/projects/demo) = %q, %v", got, err)
	}
	if got, err := domain.ExpandHomePath("/tmp/plain"); err != nil || got != "/tmp/plain" {
		t.Fatalf("ExpandHomePath(/tmp/plain) = %q, %v", got, err)
	}

	if err := domain.ValidateSettings(domain.Settings{Theme: "neon"}); err == nil {
		t.Fatal("expected invalid theme error")
	}
}

func TestWorkflowValidationAndDefaults(t *testing.T) {
	defs := domain.DefaultWorkflows()
	if len(defs) != 6 {
		t.Fatalf("expected 6 default workflows, got %d", len(defs))
	}
	wantNames := []string{"backlog", "in_progress", "qa", "approval", "deploy", "done"}
	for i, w := range defs {
		if w.Name != wantNames[i] {
			t.Fatalf("default workflow[%d] = %q, want %q", i, w.Name, wantNames[i])
		}
		if err := domain.ValidateWorkflow(w); err != nil {
			t.Fatalf("default workflow %q failed validation: %v", w.Name, err)
		}
		if w.Title == "" {
			t.Fatalf("default workflow %q missing title", w.Name)
		}
		if containsKungFuNotation(w.Body) {
			t.Fatalf("default workflow %q leaked :: notation", w.Name)
		}
		for _, forbidden := range []string{"kungfu", "cat-verse-design", "google-oss", "uno-reverse", "qa-session", "agy plugin disable"} {
			if strings.Contains(strings.ToLower(w.Body), forbidden) {
				t.Fatalf("default workflow %q leaked private reference %q", w.Name, forbidden)
			}
		}
	}

	cols := domain.DefaultColumns()
	wantColWF := map[string]string{
		"backlog":     "backlog",
		"ready":       "",
		"in_progress": "in_progress",
		"qa":          "qa",
		"approval":    "approval",
		"deploy":      "deploy",
		"done":        "done",
	}
	for _, c := range cols {
		if c.Workflow != wantColWF[c.ID] {
			t.Fatalf("default column %q workflow = %q, want %q", c.ID, c.Workflow, wantColWF[c.ID])
		}
	}

	if got, err := domain.NormalizeWorkflowName("  My_Flow-1 "); err != nil || got != "my_flow-1" {
		t.Fatalf("NormalizeWorkflowName got %q err=%v", got, err)
	}
	for _, bad := range []string{"", "   ", "-leading", "_leading", "bad space", "bad/slash", "a:b"} {
		if _, err := domain.NormalizeWorkflowName(bad); err == nil {
			t.Fatalf("expected invalid workflow name %q to fail", bad)
		}
	}
	if err := domain.ValidateWorkflow(domain.Workflow{Name: "valid", Body: "   "}); err == nil {
		t.Fatal("expected empty workflow body to fail")
	}
	if err := domain.ValidateColumns([]domain.Column{{ID: "a", Label: "A", Mode: domain.ColumnModeManual, Workflow: "bad name!"}}); err == nil {
		t.Fatal("expected column with invalid workflow name to fail")
	}
}

func containsKungFuNotation(s string) bool {
	for i := 0; i+1 < len(s); i++ {
		if s[i] == ':' && s[i+1] == ':' {
			return true
		}
	}
	return false
}

func TestTagDefValidationAndNormalization(t *testing.T) {
	validNames := []struct {
		in   string
		want string
	}{
		{"  Project:Tabby  ", "Project:Tabby"},
		{"area/ui.v1_alpha-2", "area/ui.v1_alpha-2"},
		{"  idea 💡 ", "idea 💡"},
		{"Needs Review!", "Needs Review!"},
		{"#priority", "#priority"},
		{strings.Repeat("a", 64), strings.Repeat("a", 64)},
	}
	for _, tc := range validNames {
		got, err := domain.NormalizeTagName(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("NormalizeTagName(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}

	invalidNames := []string{
		"",
		"   ",
		"has\ttab",
		"has\nnewline",
		"ctrl\x00char",
		strings.Repeat("a", 65),
	}
	for _, bad := range invalidNames {
		if _, err := domain.NormalizeTagName(bad); err == nil {
			t.Fatalf("expected invalid tag name %q to fail", bad)
		}
	}

	if got, err := domain.NormalizeHexColor("  #A1b2C3 "); err != nil || got != "#a1b2c3" {
		t.Fatalf("NormalizeHexColor got %q err=%v", got, err)
	}
	if got, err := domain.NormalizeHexColor("   "); err != nil || got != "" {
		t.Fatalf("NormalizeHexColor empty got %q err=%v", got, err)
	}
	for _, bad := range []string{"#fff", "aabbcc", "#12345g", "red", "#1234567"} {
		if _, err := domain.NormalizeHexColor(bad); err == nil {
			t.Fatalf("expected invalid hex color %q to fail", bad)
		}
	}

	if err := domain.ValidateTagDef(domain.TagDef{Name: "custom/tag"}); err != nil {
		t.Fatalf("minimal tag should validate: %v", err)
	}
	if err := domain.ValidateTagDef(domain.TagDef{
		Name:        "team:ops",
		Color:       "#FFFFFF",
		Background:  "#1a2b3c",
		Description: strings.Repeat("x", 1200) + "\n\nSecond paragraph of mini-prompt instructions.",
	}); err != nil {
		t.Fatalf("full valid tag with long multi-paragraph description should validate: %v", err)
	}
	for _, bad := range []domain.TagDef{
		{Name: "bad\nline"},
		{Name: "ok", Color: "#fff"},
		{Name: "ok", Background: "blue"},
	} {
		if err := domain.ValidateTagDef(bad); err == nil {
			t.Fatalf("expected invalid TagDef %+v to fail", bad)
		}
	}
}

func TestMiniAppsSettingsDefaultsMergeAndValidation(t *testing.T) {
	// Zero-value settings default all inline mini-apps to enabled.
	var zero domain.Settings
	if !zero.IsMiniAppsEnabled() {
		t.Fatal("expected IsMiniAppsEnabled to default to true")
	}
	if !zero.IsMiniAppEnabled(domain.MiniAppPlan) {
		t.Fatal("expected tabby_plan to default to enabled")
	}

	norm := domain.NormalizeSettings(zero)
	if norm.Theme != "system" {
		t.Fatalf("norm.Theme = %q, want system", norm.Theme)
	}
	if norm.MiniApps == nil || norm.MiniApps.Enabled == nil || !*norm.MiniApps.Enabled {
		t.Fatalf("expected normalized MiniApps.Enabled=true, got %+v", norm.MiniApps)
	}
	if !norm.MiniApps.Apps[domain.MiniAppPlan] {
		t.Fatalf("expected normalized Apps[tabby_plan]=true, got %+v", norm.MiniApps.Apps)
	}

	// Master toggle off gates individual mini-apps without losing per-app preferences.
	f := false
	merged := domain.MergeMiniApps(norm.MiniApps, &domain.MiniAppsSettings{Enabled: &f})
	s := domain.Settings{Theme: "dark", MiniApps: merged}
	if s.IsMiniAppsEnabled() {
		t.Fatal("expected master toggle off")
	}
	if s.IsMiniAppEnabled(domain.MiniAppPlan) {
		t.Fatal("expected tabby_plan disabled while master toggle is off")
	}
	if !s.MiniApps.Apps[domain.MiniAppPlan] {
		t.Fatal("expected per-app tabby_plan preference to remain true")
	}

	// Partial per-app patch preserves master toggle.
	tr := true
	reEnabled := domain.MergeMiniApps(merged, &domain.MiniAppsSettings{
		Enabled: &tr,
		Apps:    map[string]bool{domain.MiniAppPlan: false},
	})
	s2 := domain.Settings{Theme: "light", MiniApps: reEnabled}
	if !s2.IsMiniAppsEnabled() || s2.IsMiniAppEnabled(domain.MiniAppPlan) {
		t.Fatalf("expected master on and tabby_plan off, got %+v", s2.MiniApps)
	}

	// Unknown mini-app IDs are rejected by ValidateSettings.
	if err := domain.ValidateSettings(domain.Settings{
		Theme: "system",
		MiniApps: &domain.MiniAppsSettings{
			Apps: map[string]bool{"tabby_unknown": false},
		},
	}); err == nil {
		t.Fatal("expected ValidateSettings to reject unknown mini-app ID")
	}
}

func TestCardSkipsGitGatesAndDefaultTags(t *testing.T) {
	defaults := domain.DefaultTags()
	var foundNoCode, foundSpike bool
	for _, td := range defaults {
		switch td.Name {
		case "no-code":
			foundNoCode = true
			if !td.SkipGitGates {
				t.Fatal("expected default no-code tag to have SkipGitGates=true")
			}
		case "spike":
			foundSpike = true
			if td.SkipGitGates {
				t.Fatal("expected default spike tag to have SkipGitGates=false")
			}
		}
	}
	if !foundNoCode || !foundSpike {
		t.Fatalf("expected no-code and spike in DefaultTags, got %+v", defaults)
	}

	if !domain.CardSkipsGitGates([]string{"NO-CODE"}, defaults) {
		t.Fatal("expected case-insensitive match for no-code")
	}
	if domain.CardSkipsGitGates([]string{"spike", "feature"}, defaults) {
		t.Fatal("expected spike+feature not to skip git gates by default")
	}
	custom := append(defaults, domain.TagDef{Name: "research", SkipGitGates: true})
	if !domain.CardSkipsGitGates([]string{"feature", " Research "}, custom) {
		t.Fatal("expected custom research tag with SkipGitGates=true to match")
	}
	// Explicitly disabling skip_git_gates on no-code is honored.
	noCodeDisabled := []domain.TagDef{{Name: "no-code", SkipGitGates: false}}
	if domain.CardSkipsGitGates([]string{"no-code"}, noCodeDisabled) {
		t.Fatal("expected no-code with SkipGitGates=false not to skip git gates")
	}
	if domain.CardSkipsGitGates(nil, custom) || domain.CardSkipsGitGates([]string{"no-code"}, nil) {
		t.Fatal("expected empty tags or empty tagDefs to return false")
	}
}
