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
	MiniAppCanvas   = "tabby_canvas"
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
		{
			ID:          MiniAppCanvas,
			Label:       "Canvas",
			Description: "Render flexible A2UI v1.0 inline surfaces with cards, charts, SVG diagrams, disclosures, forms, and decisions in chat.",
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
