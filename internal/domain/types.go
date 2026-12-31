// SPDX-License-Identifier: Apache-2.0

package domain

import (
	"strings"
	"time"
)

type (
	ColumnMode     string
	ColumnState    string
	Author         string
	MediaKind      string
	EnvMode        string
	ArchiveOutcome string
)

const (
	ColumnModeManual    ColumnMode = "manual"
	ColumnModeAutomatic ColumnMode = "automatic"

	ColumnStatePlay    ColumnState = "play"
	ColumnStatePaused  ColumnState = "paused"
	ColumnStateStopped ColumnState = "stopped"

	AuthorHuman Author = "human"
	AuthorAgent Author = "agent"

	MediaImage MediaKind = "image"
	MediaVideo MediaKind = "video"
	MediaAudio MediaKind = "audio"
	MediaFile  MediaKind = "file"

	EnvModeFolder   EnvMode = "folder"
	EnvModeGit      EnvMode = "git"
	EnvModeWorktree EnvMode = "worktree"

	ArchiveCompleted ArchiveOutcome = "completed"
	ArchiveAborted   ArchiveOutcome = "aborted"

	MaxImageBytes = 5 << 20 // 5 MiB cap for inline base64 JSON-RPC payloads
)

// StorageMode selects how Tabby persists board state.
type StorageMode string

const (
	StorageModeLocal  StorageMode = "local"
	StorageModeBackup StorageMode = "backup"
	StorageModeRemote StorageMode = "remote"
)

// StorageConfig configures Tabby's optional Google Cloud Storage backend.
type StorageConfig struct {
	Mode     StorageMode `json:"mode" yaml:"mode"`
	Bucket   string      `json:"bucket,omitempty" yaml:"bucket,omitempty"`
	Prefix   string      `json:"prefix,omitempty" yaml:"prefix,omitempty"`
	Endpoint string      `json:"endpoint,omitempty" yaml:"endpoint,omitempty"`
}

// StorageStatus reports the active storage backend, target bucket/prefix, and live sync status.
type StorageStatus struct {
	Mode         StorageMode `json:"mode"`
	Bucket       string      `json:"bucket,omitempty"`
	Prefix       string      `json:"prefix,omitempty"`
	Endpoint     string      `json:"endpoint,omitempty"`
	SyncState    string      `json:"sync_state"`
	LastSyncedAt *time.Time  `json:"last_synced_at,omitempty"`
	LastError    string      `json:"last_error,omitempty"`
}

// Environment declares how Tabby (the executor) prepares a workspace for the runner.
type Environment struct {
	Path string  `json:"path" yaml:"path"`
	Mode EnvMode `json:"mode" yaml:"mode"`
}

// IsValidEnvMode reports whether mode is one of folder, git, or worktree.
func IsValidEnvMode(mode EnvMode) bool {
	switch mode {
	case EnvModeFolder, EnvModeGit, EnvModeWorktree:
		return true
	default:
		return false
	}
}

// NormalizeEnvironment trims and validates an optional card Environment.
// A nil environment or empty Path clears the environment and returns (nil, nil).
// An empty Mode with a non-empty Path defaults to EnvModeWorktree.
func NormalizeEnvironment(env *Environment) (*Environment, error) {
	if env == nil {
		return nil, nil
	}
	p := strings.TrimSpace(env.Path)
	if p == "" {
		return nil, nil
	}
	mode := EnvMode(strings.ToLower(strings.TrimSpace(string(env.Mode))))
	if mode == "" {
		mode = EnvModeWorktree
	}
	if !IsValidEnvMode(mode) {
		return nil, &InvalidEnvModeError{Mode: string(env.Mode)}
	}
	return &Environment{Path: p, Mode: mode}, nil
}

// InvalidEnvModeError reports an unrecognized Environment.Mode value.
type InvalidEnvModeError struct {
	Mode string
}

func (e *InvalidEnvModeError) Error() string {
	return "invalid environment mode " + `"` + e.Mode + `": must be folder, git, or worktree`
}

// MiniAppID constants identify registered Tabby inline chat mini-apps.
const (
	MiniAppPlan     = "tabby_plan"
	MiniAppReview   = "tabby_review"
	MiniAppRetro    = "tabby_retro"
	MiniAppReleases = "tabby_releases"
)

// MiniAppDef describes a registered Tabby inline chat mini-app.
type MiniAppDef struct {
	ID          string `json:"id" yaml:"id"`
	Label       string `json:"label" yaml:"label"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
}

// RegisteredMiniApps returns all registered Tabby inline chat mini-apps in display order.
func RegisteredMiniApps() []MiniAppDef {
	return []MiniAppDef{
		{
			ID:          MiniAppPlan,
			Label:       "Sprint Planner",
			Description: "Organize Backlog, Ready, and Discuss cards directly in chat.",
		},
		{
			ID:          MiniAppReview,
			Label:       "Review",
			Description: "Approve, reject with a reason, or discuss pending cards directly in chat.",
		},
		{
			ID:          MiniAppRetro,
			Label:       "Retrospective",
			Description: "Review friction signals and apply, discuss, or skip retro proposals directly in chat.",
		},
		{
			ID:          MiniAppReleases,
			Label:       "Releases",
			Description: "Inspect Pending, In Progress, and Released Git snapshots and queue version bumps in chat.",
		},
	}
}

// MiniAppsSettings controls Tabby's inline chat mini-apps.
// Omitted fields default to enabled (true) so fresh and upgraded boards keep
// all inline mini-apps active out of the box.
type MiniAppsSettings struct {
	Enabled *bool           `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Apps    map[string]bool `json:"apps,omitempty" yaml:"apps,omitempty"`
}

// Settings holds host-local UI preferences stored in ${PLUGIN_DATA}/settings.json.
type Settings struct {
	Theme                     string            `json:"theme" yaml:"theme"`
	ShowPrompts               bool              `json:"show_prompts,omitempty" yaml:"show_prompts,omitempty"`
	EnableGCSStorage          bool              `json:"enable_gcs_storage,omitempty" yaml:"enable_gcs_storage,omitempty"`
	Storage                   *StorageConfig    `json:"storage,omitempty" yaml:"storage,omitempty"`
	MiniApps                  *MiniAppsSettings `json:"mini_apps,omitempty" yaml:"mini_apps,omitempty"`
	ExcludedReleaseWorkspaces []string          `json:"excluded_release_workspaces,omitempty" yaml:"excluded_release_workspaces,omitempty"`
}

// IsMiniAppsEnabled reports whether the master inline mini-apps toggle is enabled.
// Defaults to true when omitted.
func (s Settings) IsMiniAppsEnabled() bool {
	return s.MiniApps == nil || s.MiniApps.Enabled == nil || *s.MiniApps.Enabled
}

// IsMiniAppEnabled reports whether a specific inline mini-app is effectively enabled.
// Returns false when the master toggle is off; otherwise defaults to true when omitted.
func (s Settings) IsMiniAppEnabled(id string) bool {
	if !s.IsMiniAppsEnabled() {
		return false
	}
	if s.MiniApps != nil && s.MiniApps.Apps != nil {
		if enabled, ok := s.MiniApps.Apps[id]; ok {
			return enabled
		}
	}
	return true
}

// NormalizeSettings returns a copy of s with default Theme and normalized MiniApps
// (master enabled defaulting to true and every registered mini-app defaulting to true).
func NormalizeSettings(s Settings) Settings {
	if strings.TrimSpace(s.Theme) == "" {
		s.Theme = "system"
	} else {
		s.Theme = strings.TrimSpace(s.Theme)
	}
	master := s.IsMiniAppsEnabled()
	defs := RegisteredMiniApps()
	apps := make(map[string]bool, len(defs))
	for _, def := range defs {
		enabled := true
		if s.MiniApps != nil && s.MiniApps.Apps != nil {
			if v, ok := s.MiniApps.Apps[def.ID]; ok {
				enabled = v
			}
		}
		apps[def.ID] = enabled
	}
	s.MiniApps = &MiniAppsSettings{
		Enabled: &master,
		Apps:    apps,
	}
	if len(s.ExcludedReleaseWorkspaces) > 0 {
		s.ExcludedReleaseWorkspaces = DedupeStrings(s.ExcludedReleaseWorkspaces)
	} else {
		s.ExcludedReleaseWorkspaces = nil
	}
	return s
}

// MergeMiniApps merges an incoming partial MiniAppsSettings patch onto base
// without discarding omitted fields. Unknown keys are retained so ValidateSettings
// can report them cleanly.
func MergeMiniApps(base *MiniAppsSettings, patch *MiniAppsSettings) *MiniAppsSettings {
	if patch == nil {
		return base
	}
	master := true
	if base != nil && base.Enabled != nil {
		master = *base.Enabled
	}
	if patch.Enabled != nil {
		master = *patch.Enabled
	}
	defs := RegisteredMiniApps()
	apps := make(map[string]bool, len(defs)+len(patch.Apps))
	for _, def := range defs {
		apps[def.ID] = true
	}
	if base != nil {
		for k, v := range base.Apps {
			apps[k] = v
		}
	}
	for k, v := range patch.Apps {
		apps[strings.TrimSpace(k)] = v
	}
	return &MiniAppsSettings{
		Enabled: &master,
		Apps:    apps,
	}
}

// DiscoveredWorkspace represents a git repository discovered under configured workspace roots.
type DiscoveredWorkspace struct {
	Name string `json:"name" yaml:"name"`
	Path string `json:"path" yaml:"path"`
}

// GateCmd defines a deterministic command executed outside the LLM before accepting advance.
type GateCmd struct {
	Name    string        `json:"name" yaml:"name"`
	Command string        `json:"command" yaml:"command"`
	Timeout time.Duration `json:"timeout,omitempty" yaml:"timeout,omitempty"`
}

// GateResult records the outcome of executing one GateCmd.
type GateResult struct {
	Name       string `json:"name" yaml:"name"`
	Passed     bool   `json:"passed" yaml:"passed"`
	ExitCode   int    `json:"exit_code" yaml:"exit_code"`
	OutputTail string `json:"output_tail,omitempty" yaml:"output_tail,omitempty"`
}

// FactStrip stores engine-verified execution facts pinned atop approval reviews.
type FactStrip struct {
	HeadSHA     string       `json:"head_sha,omitempty" yaml:"head_sha,omitempty"`
	DiffStat    string       `json:"diff_stat,omitempty" yaml:"diff_stat,omitempty"`
	GateResults []GateResult `json:"gate_results,omitempty" yaml:"gate_results,omitempty"`
	RecordedAt  time.Time    `json:"recorded_at" yaml:"recorded_at,omitempty"`
}

// Workflow stores one named reusable plain-text process rule that columns can attach by name.
type Workflow struct {
	Name      string    `json:"name" yaml:"name"`
	Title     string    `json:"title,omitempty" yaml:"title,omitempty"`
	Body      string    `json:"body" yaml:"body"`
	UpdatedAt time.Time `json:"updated_at" yaml:"updated_at,omitempty"`
}

// TagDef stores optional display metadata (colors, description, and Git gate behavior) for any tag name.
type TagDef struct {
	Name         string    `json:"name" yaml:"name"`
	Color        string    `json:"color,omitempty" yaml:"color,omitempty"`
	Background   string    `json:"background,omitempty" yaml:"background,omitempty"`
	Description  string    `json:"description,omitempty" yaml:"description,omitempty"`
	SkipGitGates bool      `json:"skip_git_gates,omitempty" yaml:"skip_git_gates,omitempty"`
	UpdatedAt    time.Time `json:"updated_at" yaml:"updated_at,omitempty"`
}

// Prompt stores a reusable prompt snippet managed in the Prompts drawer
// and sent or attached to any open Antigravity chat from the Tabby Side Pane.
type Prompt struct {
	Name      string    `json:"name" yaml:"name"`
	Body      string    `json:"body" yaml:"body"`
	UpdatedAt time.Time `json:"updated_at" yaml:"updated_at,omitempty"`
}

// Column declares a board column and its declarative capabilities.
type Column struct {
	ID                string      `json:"id" yaml:"id"`
	Label             string      `json:"label" yaml:"label"`
	Mode              ColumnMode  `json:"mode" yaml:"mode"`
	State             ColumnState `json:"state,omitempty" yaml:"state,omitempty"`
	MarksDone         bool        `json:"marks_done,omitempty" yaml:"marks_done,omitempty"`
	RequiresApproval  bool        `json:"requires_approval,omitempty" yaml:"requires_approval,omitempty"`
	Workflow          string      `json:"workflow,omitempty" yaml:"workflow,omitempty"`
	Prompt           string      `json:"prompt,omitempty" yaml:"prompt,omitempty"`
	Model            string      `json:"model,omitempty" yaml:"model,omitempty"`
	RequireDiff      bool        `json:"require_diff,omitempty" yaml:"require_diff,omitempty"`
	RequireCleanGit  bool        `json:"require_clean_git,omitempty" yaml:"require_clean_git,omitempty"`
	AutoMerge        bool        `json:"auto_merge,omitempty" yaml:"auto_merge,omitempty"`
	Gates             []GateCmd   `json:"gates,omitempty" yaml:"gates,omitempty"`
	MaxRetries        int         `json:"max_retries,omitempty" yaml:"max_retries,omitempty"`
	MaxParallel       int         `json:"max_parallel,omitempty" yaml:"max_parallel,omitempty"`
	IdleTimeoutSec    int         `json:"idle_timeout_sec,omitempty" yaml:"idle_timeout_sec,omitempty"`
	HardTimeoutSec    int         `json:"hard_timeout_sec,omitempty" yaml:"hard_timeout_sec,omitempty"`
	RejectTo          string      `json:"reject_to,omitempty" yaml:"reject_to,omitempty"`
}

// EffectiveMaxParallel returns the configured degree of parallelism (DOP) for an
// automatic column, defaulting to 1 when unset or non-positive.
func (c Column) EffectiveMaxParallel() int {
	if c.MaxParallel <= 0 {
		return 1
	}
	return c.MaxParallel
}

// EffectiveIdleTimeout returns the column's configured idle timeout, falling back
// to fallback when unset or non-positive.
func (c Column) EffectiveIdleTimeout(fallback time.Duration) time.Duration {
	if c.IdleTimeoutSec > 0 {
		return time.Duration(c.IdleTimeoutSec) * time.Second
	}
	return fallback
}

// EffectiveHardTimeout returns the column's configured hard run timeout, falling back
// to fallback when unset or non-positive.
func (c Column) EffectiveHardTimeout(fallback time.Duration) time.Duration {
	if c.HardTimeoutSec > 0 {
		return time.Duration(c.HardTimeoutSec) * time.Second
	}
	return fallback
}

// DefaultColumns returns a starter template for a new board.
// No domain or store rule assumes these column IDs or order exist.
func DefaultColumns() []Column {
	return []Column{
		{ID: "backlog", Label: "Backlog", Mode: ColumnModeManual, State: ColumnStatePlay, Workflow: "backlog"},
		{ID: "ready", Label: "Ready", Mode: ColumnModeManual, State: ColumnStatePlay, RequiresApproval: true},
		{ID: "in_progress", Label: "Execute", Mode: ColumnModeAutomatic, State: ColumnStatePlay, Workflow: "in_progress", RequireDiff: true, RequireCleanGit: true, MaxRetries: 5, RejectTo: "ready"},
		{ID: "qa", Label: "QA", Mode: ColumnModeAutomatic, State: ColumnStatePlay, Workflow: "qa", RequireCleanGit: true, MaxRetries: 5, RejectTo: "in_progress"},
		{ID: "approval", Label: "Approval", Mode: ColumnModeManual, State: ColumnStatePlay, Workflow: "approval"},
		{ID: "deploy", Label: "Deploy", Mode: ColumnModeAutomatic, State: ColumnStatePlay, Workflow: "deploy", RequiresApproval: true, AutoMerge: true, MaxRetries: 5, RejectTo: "ready"},
		{ID: "done", Label: "Done", Mode: ColumnModeManual, State: ColumnStatePlay, Workflow: "done", MarksDone: true},
	}
}

// DefaultWorkflows returns the starter global workflows for a single-board Tabby setup.
func DefaultWorkflows() []Workflow {
	return []Workflow{
		{
			Name:  "backlog",
			Title: "Task Refinement",
			Body: strings.Join([]string{
				"You are a technical planner turning the provided rough request into a clear, self-contained engineering specification.",
				"",
				"Inspect the target workspace or repository if it already exists here so you can verify feasibility. If the request calls for cloning a repository or initializing a new directory, state that setup explicitly instead of assuming files already exist.",
				"",
				"Produce a standalone specification with an outcome-focused title, clear in-scope and out-of-scope boundaries, and concrete, testable acceptance criteria. State clearly if no code changes are expected, and for read-only research or spike cards on Git repositories recommend `Folder` environment mode or the `no-code` tag so Git diff gates do not block completion.",
				"",
				"In your final summary (as concise as possible, plain English, verdict first):",
				"- Pass with the refined specification ready for an engineer with no prior context.",
				"- Report blocked only if missing access or critical unknowns make the request impossible to specify.",
			}, "\n"),
		},
		{
			Name:  "in_progress",
			Title: "Implementation",
			Body: strings.Join([]string{
				"You are a software engineer implementing the assigned task in this workspace.",
				"",
				"Work strictly from the task description, acceptance criteria, prior feedback (if any), and the workspace. If the workspace is empty or uninitialized, clone or initialize the repository named in the task first.",
				"",
				"Implement only the requested scope and satisfy every acceptance criterion. Validate your work by running the project's own checks (build, tests, linters, static analysis, and any existing smoke or E2E suites). If none are configured, run sensible language defaults such as `go vet ./...` and `go test ./...`. Exercise any newly added or modified interactive UI controls directly, and verify newly created source or script files include the repository's license header when the repository uses license headers.",
				"",
				"When attaching deliverables via `task_attachment`, use `showcase.mp4` for showcase videos and reuse the exact existing filename when updating a showcase, report, or screenshot (never add `_v2`, `_qa`, `_final`, `_verified`, or `_fixed` suffixes) so revisions stack into version lineage.",
				"",
				"If this workspace is a Git repository, commit all verified changes cleanly so `git status` is clean.",
				"",
				"In your final summary (2 to 4 plain-English lines, verdict first, no walls of text or redundant detail already in attached reports):",
				"- Pass with a brief TL;DR of what changed and the check result.",
				"- Report blocked only if missing access, contradictory requirements, or a broken environment prevents completion; name the exact blocker.",
			}, "\n"),
		},
		{
			Name:  "qa",
			Title: "Quality Review",
			Body: strings.Join([]string{
				"You are an independent QA engineer reviewing work completed in this workspace against the provided task description.",
				"",
				"Audit the work directly from the workspace and Git history (`git status`, `git log`, `git diff` against the base branch, or changed files if Git is not used).",
				"",
				"Verify every acceptance criterion by running the project's own checks (build, tests, linters, static analysis, and any existing smoke or E2E suites). If none are configured, run sensible language defaults such as `go vet ./...` and `go test ./...`. Also verify newly created source or script files include the repository's license header when the repository uses license headers. Do not trust claims from prior notes unless you observe passing output or inspect the code yourself.",
				"",
				"Visual and media proof rules (when all checks pass):",
				"- Attach direct visual or media evidence via `task_attachment` whenever the task touches UI, interactive web views, games, brand assets, HTML/Markdown previews, or media-generating tools (for example screenshots, a short demo clip, or sample generated media).",
				"- Use the canonical filename `showcase.mp4` for showcase videos, and always reuse the exact existing attachment filename when re-recording a showcase or updating a report or screenshot (never add `_v2`, `_qa`, `_final`, `_verified`, or `_fixed` suffixes) so revisions stack cleanly into version lineage.",
				"- Never excuse missing visual proof because a user-facing feature lacks a UI; if the task requires UI parity and shipped without the UI surface, request rework back to Execute.",
				"- Pure backend, library, or refactor tasks with zero user-visible surface do not need visual media, but must cite observed passing test or CLI output directly in the verdict.",
				"",
				"In your final summary (2 to 4 plain-English lines, verdict first; never repeat earlier step details, commit lists, or attached report contents):",
				"- Pass with a concise TL;DR confirming what you verified, that checks passed cleanly, and any visual or media proof attached.",
				"- Request rework if you find defects, failing checks, missing UI parity or visual proof, missing coverage, or avoidable bloat; list only the concrete fixes needed.",
				"- Report blocked only if a missing tool, credential, or broken environment stops you from running the audit.",
			}, "\n"),
		},
		{
			Name:  "approval",
			Title: "Acceptance Review",
			Body: strings.Join([]string{
				"You are a reviewer deciding whether the work in this workspace satisfies the provided task description from a user's point of view.",
				"",
				"Compare the actual implementation line by line against the task goal, scope, and acceptance criteria. Exercise the changed behavior directly where possible, inspect test output, and verify visual or user-facing behavior directly when your environment supports it. When updating or attaching a showcase, report, or screenshot, use `showcase.mp4` for showcase videos and reuse the exact existing filename (never add `_v2`, `_qa`, `_final`, `_verified`, or `_fixed` suffixes) so revisions stack cleanly into version lineage.",
				"",
				"Flag any place where real behavior diverges from what was requested or lacks direct evidence.",
				"",
				"In your final summary (2 to 4 plain-English lines, verdict first; crisp decision TL;DR with no repeated step details):",
				"- Pass stating the user-visible outcome and key verification evidence.",
				"- Request rework if behavioral gaps or unverified criteria remain; list only the specific fixes needed.",
				"- Report blocked only if missing access or environment limits prevent you from verifying the work.",
			}, "\n"),
		},
		{
			Name:  "deploy",
			Title: "Deployment",
			Body: strings.Join([]string{
				"You are a release engineer shipping verified work from this workspace. You have standing authorization to commit and push changes for this task.",
				"",
				"Confirm the workspace matches the task, no secrets or unintended files are staged, license headers and compliance checks pass, and the project's build and test checks are green.",
				"",
				"If this workspace is a Git repository, commit verified changes cleanly. When a Git remote is configured, push, confirm CI passes, and fast-forward the primary local checkout if running from a local worktree. When no remote exists, keep the local commit and note it. For normal cards, never create version tags or cut public releases.",
				"",
				"Only when the card carries the `release` tag: verify the default branch is clean, synced with origin, and green; create the approved annotated Git version tag matching the repository's existing tag convention (for example `vX.Y.Z`); push both the commit and the tag (`git push && git push origin <tag>`); confirm CI and any tag-triggered release workflow pass; and create a GitHub Release with the approved plain-English release notes only if no tag-triggered release workflow already creates one.",
				"",
				"If the repository builds an installed CLI, service, or plugin on this machine, rebuild and restart or reload it so the running process matches the committed code, and verify it responds cleanly. Never disable the process running your own session; verify the rebuilt binary directly and include the reload command in your summary.",
				"",
				"In your final summary (2 to 4 plain-English lines, verdict first):",
				"- Pass once shipped and verified; include the commit hash (if Git), version tag and release URL (when tagged), CI/test status, and reload confirmation when applicable.",
				"- Report blocked only for real technical, security, compliance, or environment failures. Never block citing missing commit or push permission.",
			}, "\n"),
		},
		{
			Name:  "done",
			Title: "Closure Audit",
			Body: strings.Join([]string{
				"You are auditing this workspace to confirm the completed task has no loose ends.",
				"",
				"Inspect the workspace and Git state (`git status` and recent commits when Git is present) to confirm no uncommitted temporary files, leftover debug artifacts, or unresolved errors remain. Note any concrete follow-up work that warrants a separate task. Never create version tags, cut public releases, or alter repository history.",
				"",
				"In your final summary (2 to 4 plain-English lines, verdict first):",
				"- Pass confirming the workspace is clean, citing the latest commit hash (if Git) and any follow-up items.",
				"- Report blocked only if leftover broken files or unresolved errors still require cleanup.",
			}, "\n"),
		},
	}
}

// DefaultTags returns the starter tag styles and worker prompt definitions
// shipped with a fresh Tabby board. Users can edit or delete any tag freely.
func DefaultTags() []TagDef {
	return []TagDef{
		{
			Name:        "blocked",
			Color:       "#8a2542",
			Background:  "#fce9ee",
			Description: "This card should not be executed until the blocking condition is lifted.",
		},
		{
			Name:        "bug",
			Color:       "#fff5f5",
			Background:  "#fa0000",
			Description: "Reproduce the bug first (prefer a failing automated test when practical), isolate the root cause, and apply the smallest clean fix without unrelated refactors. Verify the reproduction passes and existing checks stay green.",
		},
		{
			Name:        "feature",
			Color:       "#1d4ed8",
			Background:  "#dbeafe",
			Description: "Implement strictly what the acceptance criteria require without scope creep or unrelated refactors. Cover new behavior with automated tests where appropriate and keep existing checks green.",
		},
		{
			Name:         "no-code",
			Color:        "#4c1d95",
			Background:   "#ede9fe",
			Description:  "Non-code task (writing, planning, editorial, or operational work). Deliver the requested written artifact, outline, or decision directly in the card notes or target workspace files; do not require code diffs, build checks, or Git commits unless the card explicitly asks for them.",
			SkipGitGates: true,
		},
		{
			Name:        "release",
			Color:       "#065f46",
			Background:  "#d1fae5",
			Description: "Release bundle task targeting the repository's default branch. In Execute: inspect git log since the last tag, confirm the requested patch or minor version bump matches the repository's existing tag convention, update version manifests and CHANGELOG.md if present, post concise plain-English release notes in the card comments, run project and compliance checks, and commit release-prep changes locally without creating a tag or pushing yet. If unrelated uncommitted files exist in the working tree, stop and report blocked instead of committing or discarding them. In QA: audit every item in the release notes against actual commits since the last tag, verify version manifests match the target version, verify no tag was created prematurely, and confirm all checks pass. In Deploy: push the verified commit, create and push the annotated Git tag, confirm CI passes, and create a GitHub Release with the approved notes only if no tag-triggered release workflow already creates one.",
		},
		{
			Name:        "spike",
			Color:       "#6b4d0c",
			Background:  "#fcf5d6",
			Description: "Spikes are exploratory tasks designed to reduce the uncertainty of a given problem space by answering questions, proposing options, and weighing tradeoffs (including mockups or prototypes when helpful). Deliver clear written findings and recommendations; code changes and Git commits are optional unless the acceptance criteria explicitly ask for them. For read-only spikes on Git repositories, use Folder environment mode or also tag no-code so Git diff gates do not block advancement.",
		},
	}
}

// Board holds the single board's columns, card ordering, workspace roots, and monotonic revision.
type Board struct {
	Columns        []Column            `json:"columns" yaml:"columns"`
	ColumnOrder    map[string][]string `json:"column_order,omitempty" yaml:"column_order,omitempty"`
	NextCardNum    int                 `json:"next_card_num" yaml:"next_card_num"`
	Revision       uint64              `json:"revision" yaml:"revision"`
	WorkspaceRoots []string            `json:"workspace_roots,omitempty" yaml:"workspace_roots,omitempty"`
	DefaultModel   string              `json:"default_model,omitempty" yaml:"default_model,omitempty"`
	Locked         *bool               `json:"locked,omitempty" yaml:"locked,omitempty"`
	UpdatedAt      time.Time           `json:"updated_at" yaml:"updated_at"`
}

// IsLocked reports whether the board layout is locked against creating, deleting,
// or reordering columns. Boards default to locked until explicitly unlocked.
func (b Board) IsLocked() bool {
	return b.Locked == nil || *b.Locked
}

func (b *Board) FindColumn(id string) *Column {
	for i := range b.Columns {
		if b.Columns[i].ID == id {
			return &b.Columns[i]
		}
	}
	return nil
}

func (b Board) ColumnIndex(id string) int {
	for i := range b.Columns {
		if b.Columns[i].ID == id {
			return i
		}
	}
	return -1
}

func (b *Board) NextColumn(id string) *Column {
	if idx := b.ColumnIndex(id); idx >= 0 && idx+1 < len(b.Columns) {
		return &b.Columns[idx+1]
	}
	return nil
}

func (b Board) MarksDoneSet() map[string]bool {
	out := make(map[string]bool)
	for _, c := range b.Columns {
		if c.MarksDone {
			out[c.ID] = true
		}
	}
	return out
}

func (b Board) EffectiveModel(colID string) string {
	if c := (&b).FindColumn(colID); c != nil && strings.TrimSpace(c.Model) != "" {
		return strings.TrimSpace(c.Model)
	}
	return strings.TrimSpace(b.DefaultModel)
}

type RunLease struct {
	RunID        string    `json:"run_id" yaml:"run_id"`
	BackendRunID string    `json:"backend_run_id,omitempty" yaml:"backend_run_id,omitempty"`
	ColumnID     string    `json:"column_id" yaml:"column_id"`
	Backend      string    `json:"backend" yaml:"backend"`
	ClaimedAt    time.Time `json:"claimed_at" yaml:"claimed_at"`
	ExpiresAt    time.Time `json:"expires_at" yaml:"expires_at"`
}

func (l *RunLease) IsActive(now time.Time) bool {
	return l != nil && l.RunID != "" && (l.ExpiresAt.IsZero() || now.Before(l.ExpiresAt))
}

// LiveRun summarizes an active automated run on a card.
type LiveRun struct {
	RunID          string    `json:"run_id"`
	CardID         string    `json:"card_id"`
	ColumnID       string    `json:"column_id"`
	StartedAt      time.Time `json:"started_at"`
	LastActivityAt time.Time `json:"last_activity_at"`
	LastMessage    string    `json:"last_message"`
}

// ConversationEntry represents one readable block in an agent run's conversation stream.
type ConversationEntry struct {
	Kind      string    `json:"kind"` // thought | assistant | tool | system
	Text      string    `json:"text"`
	Timestamp time.Time `json:"timestamp"`
}

// RunDetail carries full diagnostic telemetry for an active or recent automated run.
type RunDetail struct {
	RunID        string              `json:"run_id"`
	CardID       string              `json:"card_id"`
	ColumnID     string              `json:"column_id"`
	Prompt       string              `json:"prompt,omitempty"`
	Log          string              `json:"log,omitempty"`
	Conversation []ConversationEntry `json:"conversation,omitempty"`
}

type MediaRef struct {
	BlobID    string    `json:"blob_id" yaml:"blob_id"`
	Kind      MediaKind `json:"kind" yaml:"kind"`
	FileName  string    `json:"file_name" yaml:"file_name"`
	MimeType  string    `json:"mime_type" yaml:"mime_type"`
	SizeBytes int64     `json:"size_bytes" yaml:"size_bytes"`
	BlobPath  string    `json:"blob_path,omitempty" yaml:"-"`
}

// BlobGCResult summarizes one ref-counted garbage collection sweep of blobs/.
type BlobGCResult struct {
	ScannedBlobs    int      `json:"scanned_blobs"`
	ReferencedBlobs int      `json:"referenced_blobs"`
	GraceSkipped    int      `json:"grace_skipped"`
	DeletedBlobs    int      `json:"deleted_blobs"`
	ReclaimedBytes  int64    `json:"reclaimed_bytes"`
	DeletedIDs      []string `json:"deleted_ids,omitempty"`
}

type Event struct {
	ID        string     `json:"id"`
	CardID    string     `json:"card_id"`
	Author    Author     `json:"author"`
	Kind      string     `json:"kind"`
	Timestamp time.Time  `json:"timestamp"`
	FromCol   string     `json:"from_col,omitempty"`
	ToCol     string     `json:"to_col,omitempty"`
	Body      string     `json:"body,omitempty"`
	Media     []MediaRef `json:"media,omitempty"`
	RunURI    string     `json:"run_uri,omitempty"`
	FactStrip *FactStrip `json:"fact_strip,omitempty"`
}

type Card struct {
	ID             string         `json:"id" yaml:"id"`
	Title          string         `json:"title" yaml:"title"`
	Description    string         `json:"description,omitempty" yaml:"-"`
	Column         string         `json:"column" yaml:"column"`
	Environment    *Environment   `json:"environment,omitempty" yaml:"environment,omitempty"`
	Tags           []string       `json:"tags,omitempty" yaml:"tags,omitempty"`
	DependsOn      []string       `json:"depends_on,omitempty" yaml:"depends_on,omitempty"`
	Paired         bool           `json:"paired,omitempty" yaml:"paired,omitempty"`
	CreatedAt      time.Time      `json:"created_at" yaml:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at" yaml:"updated_at"`
	Archived       bool           `json:"archived,omitempty" yaml:"archived,omitempty"`
	ArchivedAt     *time.Time     `json:"archived_at,omitempty" yaml:"archived_at,omitempty"`
	ArchiveOutcome ArchiveOutcome `json:"archive_outcome,omitempty" yaml:"archive_outcome,omitempty"`
	Revision       uint64         `json:"revision" yaml:"revision"`
	ActiveRun      *RunLease      `json:"active_run,omitempty" yaml:"active_run,omitempty"`
	FactStrip      *FactStrip     `json:"fact_strip,omitempty" yaml:"fact_strip,omitempty"`
	Media          []MediaRef     `json:"media,omitempty" yaml:"media,omitempty"`
	Events         []Event        `json:"events,omitempty" yaml:"-"`
	Position       int            `json:"position,omitempty" yaml:"-"`
	BlockedBy      []string       `json:"blocked_by,omitempty" yaml:"-"`
	EventCount     int            `json:"event_count,omitempty" yaml:"-"`
	Bounces        int            `json:"bounces,omitempty" yaml:"-"`
	Escalated      bool           `json:"escalated,omitempty" yaml:"-"`
}

// EnvPath returns the trimmed environment path, or empty string when unassigned.
func (c Card) EnvPath() string {
	if c.Environment == nil {
		return ""
	}
	return strings.TrimSpace(c.Environment.Path)
}

// EnvMode returns the card's execution mode (defaulting to worktree when a path is set).
func (c Card) EnvMode() EnvMode {
	if c.Environment == nil || strings.TrimSpace(c.Environment.Path) == "" {
		return ""
	}
	if c.Environment.Mode == "" {
		return EnvModeWorktree
	}
	return c.Environment.Mode
}

type CardSummary struct {
	ID             string         `json:"id"`
	Title          string         `json:"title"`
	Column         string         `json:"column"`
	Environment    *Environment   `json:"environment,omitempty"`
	Tags           []string       `json:"tags,omitempty"`
	DependsOn      []string       `json:"depends_on,omitempty"`
	BlockedBy      []string       `json:"blocked_by,omitempty"`
	Paired         bool           `json:"paired,omitempty"`
	Position       int            `json:"position,omitempty"`
	Revision       uint64         `json:"revision"`
	ActiveRun      *RunLease      `json:"active_run,omitempty"`
	FactStrip      *FactStrip     `json:"fact_strip,omitempty"`
	MediaCount     int            `json:"media_count,omitempty"`
	EventCount     int            `json:"event_count,omitempty"`
	Bounces        int            `json:"bounces,omitempty"`
	Escalated      bool           `json:"escalated,omitempty"`
	StageStatus    string         `json:"stage_status,omitempty"`
	Archived       bool           `json:"archived,omitempty"`
	ArchivedAt     *time.Time     `json:"archived_at,omitempty"`
	ArchiveOutcome ArchiveOutcome `json:"archive_outcome,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

// EnvPath returns the trimmed environment path, or empty string when unassigned.
func (c CardSummary) EnvPath() string {
	if c.Environment == nil {
		return ""
	}
	return strings.TrimSpace(c.Environment.Path)
}

// EnvMode returns the card's execution mode (defaulting to worktree when a path is set).
func (c CardSummary) EnvMode() EnvMode {
	if c.Environment == nil || strings.TrimSpace(c.Environment.Path) == "" {
		return ""
	}
	if c.Environment.Mode == "" {
		return EnvModeWorktree
	}
	return c.Environment.Mode
}

func (c Card) Summary() CardSummary {
	kind, _, _ := CardStageStatus(c, c.Column)
	var envCopy *Environment
	if c.Environment != nil && strings.TrimSpace(c.Environment.Path) != "" {
		cp := *c.Environment
		envCopy = &cp
	}
	return CardSummary{
		ID:             c.ID,
		Title:          c.Title,
		Column:         c.Column,
		Environment:    envCopy,
		Tags:           c.Tags,
		DependsOn:      c.DependsOn,
		BlockedBy:      c.BlockedBy,
		Paired:         c.Paired,
		Position:       c.Position,
		Revision:       c.Revision,
		ActiveRun:      c.ActiveRun,
		FactStrip:      c.FactStrip,
		MediaCount:     len(c.Media),
		EventCount:     c.EventCount,
		Bounces:        c.Bounces,
		Escalated:      c.Escalated,
		StageStatus:    kind,
		Archived:       c.Archived,
		ArchivedAt:     c.ArchivedAt,
		ArchiveOutcome: c.ArchiveOutcome,
		CreatedAt:      c.CreatedAt,
		UpdatedAt:      c.UpdatedAt,
	}
}

type CreateCard struct {
	Title          string       `json:"title"`
	Description    string       `json:"description,omitempty"`
	Column         string       `json:"column,omitempty"`
	Position       int          `json:"position,omitempty"`
	Environment    *Environment `json:"environment,omitempty"`
	Tags           []string     `json:"tags,omitempty"`
	DependsOn   []string     `json:"depends_on,omitempty"`
	Paired      bool         `json:"paired,omitempty"`
	Media       []MediaRef   `json:"media,omitempty"`
	Author         Author       `json:"author,omitempty"`
	Approved       bool         `json:"approved,omitempty"`
}

type UpdateCard struct {
	ID             string       `json:"id"`
	BaseRevision   *uint64      `json:"base_revision,omitempty"`
	Title          *string      `json:"title,omitempty"`
	Description    *string      `json:"description,omitempty"`
	Environment    *Environment `json:"environment,omitempty"`
	Tags           *[]string    `json:"tags,omitempty"`
	DependsOn     *[]string    `json:"depends_on,omitempty"`
	Paired        *bool        `json:"paired,omitempty"`
	Media         *[]MediaRef  `json:"media,omitempty"`
	FactStrip      *FactStrip   `json:"fact_strip,omitempty"`
	Author         Author       `json:"author,omitempty"`
	OverrideLease  bool         `json:"override_lease,omitempty"`
}

type MoveCards struct {
	CardIDs       []string   `json:"card_ids"`
	ToColumn      string     `json:"to_column"`
	Position      int        `json:"position,omitempty"`
	Author        Author     `json:"author,omitempty"`
	Reason        string     `json:"reason,omitempty"`
	Approved      bool       `json:"approved,omitempty"`
	OverrideLease bool       `json:"override_lease,omitempty"`
	FactStrip     *FactStrip `json:"fact_strip,omitempty"`
	Media         []MediaRef `json:"media,omitempty"`
	RunURI        string     `json:"run_uri,omitempty"`
	ResetBounces  bool       `json:"reset_bounces,omitempty"`
}

type CardFilter struct {
	Column   string `json:"column,omitempty"`
	Tag      string `json:"tag,omitempty"`
	Query    string `json:"query,omitempty"`
	Archived string `json:"archived,omitempty"` // exclude (default) | only | include
	Limit    int    `json:"limit,omitempty"`
	Offset   int    `json:"offset,omitempty"`
}
