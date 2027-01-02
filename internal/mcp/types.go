// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"time"

	"github.com/danicat/tabby/internal/a2ui"
	"github.com/danicat/tabby/internal/backend"
	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
)

const (
	AppResourceURI           = "ui://tabby/app.html"
	PlanResourceURI          = "ui://tabby/plan.html"
	ReviewResourceURI        = "ui://tabby/review.html"
	RetroResourceURI         = "ui://tabby/retro.html"
	ReleasesResourceURI      = "ui://tabby/releases.html"
	CanvasResourceURI        = "ui://tabby/canvas.html"
	CanvasCatalogResourceURI = "tabby://canvas/catalog"
	defaultMediaChunk   = 524288  // 512 KiB
	maxMediaChunkBytes  = 1048576 // 1 MiB
	maxUploadChunkBytes = 524288  // 512 KiB
	maxInlineMediaBytes = domain.MaxImageBytes
)

// Orchestrator is the decoupled subset of the background orchestrator needed by the MCP server.
type Orchestrator interface {
	Notify()
	LiveRuns() []domain.LiveRun
	RunLog(runID string) string
	RunDetail(runID, cardID string) (domain.RunDetail, bool)
	CancelRun(ctx context.Context, cardID string) error
}

// StorageController exposes live storage status, reconfiguration, and GCS backup/restore actions.
type StorageController interface {
	Status() domain.StorageStatus
	Configure(ctx context.Context, cfg domain.StorageConfig) (domain.StorageStatus, error)
	BackupNow(ctx context.Context) (domain.StorageStatus, error)
	RestoreBackup(ctx context.Context) (domain.StorageStatus, error)
}

// Config configures a Tabby MCP server.
type Config struct {
	Repo         store.Repository
	Storage      StorageController
	Backend      backend.Backend
	Orchestrator Orchestrator
	AppHTML      []byte
	AppHTMLPath  string
	UploadDir    string
	Version      string
}

// AttentionItem describes one actionable item waiting on human review or recovery.
type AttentionItem struct {
	Kind               string    `json:"kind"`
	CardID             string    `json:"card_id,omitempty"`
	ColumnID           string    `json:"column_id,omitempty"`
	RetryToColumnID    string    `json:"retry_to_column_id,omitempty"`
	RetryToColumnLabel string    `json:"retry_to_column_label,omitempty"`
	Title              string    `json:"title"`
	Detail             string    `json:"detail"`
	DiffStat           string    `json:"diff_stat,omitempty"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type OpenTabbyInput struct {
	CardID string `json:"card_id,omitempty" jsonschema:"Optional card ID (for example T-0001) to open focused in the Tabby UI."`
}

type OpenTabbyOutput struct {
	Backend           string                       `json:"backend"`
	Storage           domain.StorageStatus         `json:"storage"`
	ReloadRecommended bool                         `json:"reload_recommended,omitempty"`
	Settings          domain.Settings              `json:"settings"`
	Board            domain.Board                 `json:"board"`
	Cards            []domain.CardSummary         `json:"cards"`
	Workspaces       []domain.DiscoveredWorkspace `json:"workspaces"`
	Workflows        []domain.Workflow            `json:"workflows"`
	Tags             []domain.TagDef              `json:"tags"`
	Prompts          []domain.Prompt              `json:"prompts"`
	Attention        []AttentionItem              `json:"attention"`
	LiveRuns         []domain.LiveRun             `json:"live_runs"`
	ArchivedCount    int                          `json:"archived_count"`
	SelectedCardID   string                       `json:"selected_card_id,omitempty"`
	Revision         uint64                       `json:"revision"`
	SettingsRevision uint64                       `json:"settings_revision"`
}

type PlanInput struct {
	Title              string   `json:"title,omitempty" jsonschema:"Optional heading for the inline planning card (defaults to Sprint Plan)."`
	Prompt             string   `json:"prompt,omitempty" jsonschema:"Optional one-sentence question or planning guidance shown above the tabs."`
	Columns            []string `json:"columns,omitempty" jsonschema:"Optional list of source column IDs to load candidate cards from (defaults to the first two manual non-done columns)."`
	CardIDs            []string `json:"card_ids,omitempty" jsonschema:"Optional explicit list of card IDs to include in order."`
	Tag                string   `json:"tag,omitempty" jsonschema:"Optional tag filter for candidate cards."`
	Query              string   `json:"query,omitempty" jsonschema:"Optional case-insensitive text search across candidate cards."`
	RecommendedReady   []string `json:"recommended_ready,omitempty" jsonschema:"Optional card IDs pre-staged in the Ready tab."`
	RecommendedDiscuss []string `json:"recommended_discuss,omitempty" jsonschema:"Optional card IDs pre-staged in the Discuss tab."`
	Limit              int      `json:"limit,omitempty" jsonschema:"Maximum candidate cards to include across the planner tabs (default 30, max 60)."`
}

type PlanCard struct {
	domain.CardSummary
	TLDR string `json:"tldr,omitempty"`
}

type PlanOutput struct {
	Surface            string          `json:"surface"`
	Title              string          `json:"title"`
	Prompt             string          `json:"prompt,omitempty"`
	Settings           domain.Settings `json:"settings"`
	BacklogColumnID    string          `json:"backlog_column_id"`
	BacklogColumnLabel string          `json:"backlog_column_label"`
	ReadyColumnID      string          `json:"ready_column_id"`
	ReadyColumnLabel   string          `json:"ready_column_label"`
	Cards              []PlanCard      `json:"cards"`
	TotalMatching      int             `json:"total_matching"`
	RecommendedReady   []string        `json:"recommended_ready,omitempty"`
	RecommendedDiscuss []string        `json:"recommended_discuss,omitempty"`
	Revision           uint64          `json:"revision"`
}

type ReviewInput struct {
	Title   string   `json:"title,omitempty" jsonschema:"Optional heading for the inline review card (defaults to Pending Decisions)."`
	Prompt  string   `json:"prompt,omitempty" jsonschema:"Optional one-sentence review prompt or context shown above the cards."`
	CardIDs []string `json:"card_ids,omitempty" jsonschema:"Optional explicit list of card IDs to include in order."`
	Tag     string   `json:"tag,omitempty" jsonschema:"Optional tag filter for pending decision cards."`
	Query   string   `json:"query,omitempty" jsonschema:"Optional case-insensitive text search across pending decision cards."`
	Limit   int      `json:"limit,omitempty" jsonschema:"Maximum pending decision cards to include (default 30, max 60)."`
}

type ReviewCard struct {
	domain.CardSummary
	ColumnLabel   string `json:"column_label"`
	AttentionKind string `json:"attention_kind"`
	Summary       string `json:"summary,omitempty"`
	DiffStat      string `json:"diff_stat,omitempty"`
}

type ReviewOutput struct {
	Surface       string          `json:"surface"`
	Title         string          `json:"title"`
	Prompt        string          `json:"prompt,omitempty"`
	Settings      domain.Settings `json:"settings"`
	Tags          []domain.TagDef `json:"tags,omitempty"`
	Cards         []ReviewCard    `json:"cards"`
	TotalMatching int             `json:"total_matching"`
	Revision      uint64          `json:"revision"`
}

type RetroProposal struct {
	ID              string   `json:"id,omitempty" jsonschema:"Short unique proposal identifier (for example P-1). Auto-assigned when omitted."`
	Title           string   `json:"title" jsonschema:"Short plain-English title for the proposed improvement."`
	Target          string   `json:"target,omitempty" jsonschema:"Target config surface (for example Workflow: qa, Column: in_progress, Tag: no-code, or Backlog card)."`
	EvidenceCardIDs []string `json:"evidence_card_ids,omitempty" jsonschema:"Card IDs supporting this proposal (for example [\"T-0123\", \"T-0128\"])."`
	Summary         string   `json:"summary,omitempty" jsonschema:"Concise plain-English explanation of the proposed change and why it helps."`
}

type RetroInput struct {
	Title     string          `json:"title,omitempty" jsonschema:"Optional heading for the inline retrospective card (defaults to Board Retrospective)."`
	Prompt    string          `json:"prompt,omitempty" jsonschema:"Optional one-sentence guidance or verdict shown above the tabs."`
	Tag       string          `json:"tag,omitempty" jsonschema:"Optional tag filter applied when scanning active and archived cards for friction signals."`
	CardIDs   []string        `json:"card_ids,omitempty" jsonschema:"Optional explicit list of active or archived card IDs to inspect for friction signals."`
	Limit     int             `json:"limit,omitempty" jsonschema:"Maximum recent active and archived cards to scan for friction signals (default 30, max 100)."`
	Proposals []RetroProposal `json:"proposals,omitempty" jsonschema:"Optional structured retro proposals for the user to mark Apply, Discuss, or Skip."`
}

type RetroSignal struct {
	CardID          string   `json:"card_id"`
	Title           string   `json:"title"`
	Column          string   `json:"column"`
	ColumnLabel     string   `json:"column_label,omitempty"`
	Archived        bool     `json:"archived,omitempty"`
	Reasons         []string `json:"reasons"`
	Bounces         int      `json:"bounces,omitempty"`
	Escalations     int      `json:"escalations,omitempty"`
	EnvErrors       int      `json:"env_errors,omitempty"`
	ZeroMediaQAPass bool     `json:"zero_media_qa_pass,omitempty"`
	Summary         string   `json:"summary,omitempty"`
}

type RetroSignalStats struct {
	ScannedCards     int `json:"scanned_cards"`
	SignalCards      int `json:"signal_cards"`
	BouncedCards     int `json:"bounced_cards"`
	EscalatedCards   int `json:"escalated_cards"`
	ZeroMediaQACards int `json:"zero_media_qa_cards"`
}

type RetroOutput struct {
	Surface   string           `json:"surface"`
	Title     string           `json:"title"`
	Prompt    string           `json:"prompt,omitempty"`
	Settings  domain.Settings  `json:"settings"`
	Stats     RetroSignalStats `json:"stats"`
	Signals   []RetroSignal    `json:"signals"`
	Proposals []RetroProposal  `json:"proposals"`
	Revision  uint64           `json:"revision"`
}

type ReleasesInput struct {
	Title           string   `json:"title,omitempty" jsonschema:"Optional heading for the inline releases card (defaults to Releases or the scoped project/wave title)."`
	Prompt          string   `json:"prompt,omitempty" jsonschema:"Optional one-sentence guidance shown above the tabs."`
	Workspace       string   `json:"workspace,omitempty" jsonschema:"Optional single workspace name or path to open a focused single-project Release Workbench."`
	Workspaces      []string `json:"workspaces,omitempty" jsonschema:"Optional workspace names or paths to open the Release Workbench (1 project = focused workbench; 2+ projects = multi-project wave with one tab per project). Omit for Portfolio Snapshot mode."`
	CardID          string   `json:"card_id,omitempty" jsonschema:"Optional single release card ID (for example T-0447) to open a focused single-project Release Workbench."`
	CardIDs         []string `json:"card_ids,omitempty" jsonschema:"Optional release card IDs to open the Release Workbench (one tab per project/release when 2+)."`
	Query           string   `json:"query,omitempty" jsonschema:"Optional case-insensitive text search across workspace names, tags, commit highlights, and release cards."`
	IncludeUntagged bool     `json:"include_untagged,omitempty" jsonschema:"Include Git repositories with no semver tags yet in Pending (default false)."`
}

type ReleaseRepo struct {
	Name             string   `json:"name"`
	Path             string   `json:"path"`
	LatestTag        string   `json:"latest_tag,omitempty"`
	ReleasedAt       string   `json:"released_at,omitempty"`
	AheadCount       int      `json:"ahead_count"`
	SuggestedBump    string   `json:"suggested_bump,omitempty"`
	SuggestedVersion string   `json:"suggested_version,omitempty"`
	DirtyCount       int      `json:"dirty_count"`
	Highlights       []string `json:"highlights,omitempty"`
	Untagged         bool     `json:"untagged,omitempty"`
	NonSemverTag     bool     `json:"non_semver_tag,omitempty"`
}

type InProgressRelease struct {
	CardID        string   `json:"card_id"`
	Title         string   `json:"title"`
	WorkspaceName string   `json:"workspace_name,omitempty"`
	WorkspacePath string   `json:"workspace_path,omitempty"`
	TargetVersion string   `json:"target_version,omitempty"`
	ColumnID      string   `json:"column_id"`
	ColumnLabel   string   `json:"column_label"`
	Stage         string   `json:"stage,omitempty"`
	Escalated     bool     `json:"escalated,omitempty"`
	IsRunning     bool     `json:"is_running,omitempty"`
	NeedsAction   bool     `json:"needs_action,omitempty"`
	Summary       string   `json:"summary,omitempty"`
	MediaCount    int      `json:"media_count,omitempty"`
	MediaNames    []string `json:"media_names,omitempty"`
	BlockedBy     []string `json:"blocked_by,omitempty"`
}

type ReleaseComposingCard struct {
	CardID      string `json:"card_id"`
	Title       string `json:"title"`
	ColumnID    string `json:"column_id"`
	ColumnLabel string `json:"column_label"`
	Done        bool   `json:"done"`
	Selected    bool   `json:"selected"`
}

type ReleaseChecklist struct {
	WorkingTreeClean bool     `json:"working_tree_clean"`
	DirtyCount       int      `json:"dirty_count"`
	TotalCards       int      `json:"total_cards"`
	DoneCards        int      `json:"done_cards"`
	OpenCards        int      `json:"open_cards"`
	HasChangelog     bool     `json:"has_changelog"`
	HasReleaseNotes  bool     `json:"has_release_notes"`
	Attachments      []string `json:"attachments,omitempty"`
	HasVisualProof   bool     `json:"has_visual_proof"`
	MissingCount     int      `json:"missing_count"`
}

type ReleaseWorkbenchItem struct {
	Key              string                 `json:"key"`
	Name             string                 `json:"name"`
	Path             string                 `json:"path,omitempty"`
	LatestTag        string                 `json:"latest_tag,omitempty"`
	Untagged         bool                   `json:"untagged,omitempty"`
	AheadCount       int                    `json:"ahead_count"`
	DirtyCount       int                    `json:"dirty_count"`
	SuggestedBump    string                 `json:"suggested_bump,omitempty"`
	SuggestedVersion string                 `json:"suggested_version,omitempty"`
	PatchVersion     string                 `json:"patch_version,omitempty"`
	MinorVersion     string                 `json:"minor_version,omitempty"`
	MajorVersion     string                 `json:"major_version,omitempty"`
	TargetVersion    string                 `json:"target_version,omitempty"`
	ActiveCard       *InProgressRelease     `json:"active_card,omitempty"`
	ComposingCards   []ReleaseComposingCard `json:"composing_cards"`
	Checklist        ReleaseChecklist       `json:"checklist"`
}

type ReleasesOutput struct {
	Surface    string                 `json:"surface"`
	Mode       string                 `json:"mode"`
	Title      string                 `json:"title"`
	Prompt     string                 `json:"prompt,omitempty"`
	Settings   domain.Settings        `json:"settings"`
	Workbench  []ReleaseWorkbenchItem `json:"workbench,omitempty"`
	Pending    []ReleaseRepo          `json:"pending"`
	InProgress []InProgressRelease    `json:"in_progress"`
	Released   []ReleaseRepo          `json:"released"`
	Revision   uint64                 `json:"revision"`
}

type QueryInput struct {
	View          string `json:"view" jsonschema:"View to read: board (summary, columns, attention queue, live runs, and cards), card (full card with description, facts, media, and event history; requires card_id), or runs (active automated runs and optional worker log via run_id or card_id). Defaults to board."`
	CardID        string `json:"card_id,omitempty" jsonschema:"Card ID (for example T-0001). Required for view card; optional for view runs to fetch the active run log for that card."`
	RunID         string `json:"run_id,omitempty" jsonschema:"Run ID to fetch live worker log output when view is runs."`
	Column        string `json:"column,omitempty" jsonschema:"Optional column ID filter when view is board."`
	Tag           string `json:"tag,omitempty" jsonschema:"Optional tag filter when view is board."`
	Query         string `json:"query,omitempty" jsonschema:"Optional case-insensitive text search across card title, description, tags, and workspace when view is board."`
	Archived      string `json:"archived,omitempty" jsonschema:"Optional archive filter when view is board: exclude (default, active board cards only), only (archived cards only), or include (both)."`
	SinceRevision uint64 `json:"since_revision,omitempty" jsonschema:"Optional board revision from a previous call; returns changed=false when nothing has changed."`
	Limit         int    `json:"limit,omitempty" jsonschema:"Maximum number of cards to return when view is board (0 returns all matched cards; text output summarizes up to 50)."`
	Offset        int    `json:"offset,omitempty" jsonschema:"Zero-based starting index for paging cards when view is board."`
	EventLimit    int    `json:"event_limit,omitempty" jsonschema:"Optional maximum number of most recent events to return when view is card (0 returns all events)."`
}

type QueryOutput struct {
	Changed           *bool                         `json:"changed,omitempty"`
	Revision          uint64                        `json:"revision,omitempty"`
	ReloadRecommended bool                          `json:"reload_recommended,omitempty"`
	Board             *domain.Board                 `json:"board,omitempty"`
	Cards         *[]domain.CardSummary         `json:"cards,omitempty"`
	Workspaces    *[]domain.DiscoveredWorkspace `json:"workspaces,omitempty"`
	Workflows     *[]domain.Workflow            `json:"workflows,omitempty"`
	Tags          *[]domain.TagDef              `json:"tags,omitempty"`
	Prompts       *[]domain.Prompt              `json:"prompts,omitempty"`
	Card          *domain.Card                  `json:"card,omitempty"`
	Attention     *[]AttentionItem              `json:"attention,omitempty"`
	LiveRuns      *[]domain.LiveRun             `json:"live_runs,omitempty"`
	ArchivedCount *int                          `json:"archived_count,omitempty"`
	Log           string                        `json:"log,omitempty"`
	Prompt        string                        `json:"prompt,omitempty"`
	Conversation  *[]domain.ConversationEntry   `json:"conversation,omitempty"`
	Total         *int                          `json:"total,omitempty"`
	TotalEvents   *int                          `json:"total_events,omitempty"`
	OmittedEvents *int                          `json:"omitted_events,omitempty"`
}

type CardInput struct {
	Action        string        `json:"action" jsonschema:"Action to perform: create, update, move, reorder, archive, unarchive, archive_column, delete, clear_column, remove_media, cancel_run, or retry_run."`
	CardID        string        `json:"card_id,omitempty" jsonschema:"Target card ID (for example T-0001). Required for update, archive, unarchive, delete, remove_media, cancel_run, and retry_run; accepted with or instead of card_ids for move."`
	CardIDs       []string      `json:"card_ids,omitempty" jsonschema:"List of card IDs. Required for reorder (desired column order) and accepted for batch move."`
	BaseRevision  *uint64       `json:"base_revision,omitempty" jsonschema:"Optional optimistic-concurrency card revision for update; fails with a revision conflict if the card changed."`
	Title         *string             `json:"title,omitempty" jsonschema:"Card title. Required for create; optional for update."`
	Description   *string             `json:"description,omitempty" jsonschema:"Markdown card description and acceptance checklist. Optional for create and update."`
	Environment   *domain.Environment `json:"environment,omitempty" jsonschema:"Optional execution environment {path, mode} where mode is folder, git, or worktree (pass {path: \"\"} on update to clear)."`
	Tags           *[]string           `json:"tags,omitempty" jsonschema:"Tag names attached to the card (for example bug, no-code, or project:demo). Optional for create and update."`
	DependsOn      *[]string           `json:"depends_on,omitempty" jsonschema:"Optional list of prerequisite card IDs (for example [\"T-0001\"]) that must reach a marks_done column or be archived as completed before automatic columns run this card."`
	Paired         *bool               `json:"paired,omitempty" jsonschema:"Flag card for interactive human-agent pairing (true) so automatic columns skip it instead of running a cold worker."`
	Column         string              `json:"column,omitempty" jsonschema:"Column ID. Optional target for create (defaults to first column), unarchive (defaults to previous column), and retry_run (defaults to reject_to on retry-limit escalations or current column otherwise); required for move, reorder, archive_column, and clear_column (marks_done columns only)."`
	Position      int           `json:"position,omitempty" jsonschema:"Optional zero-based insert position in the target column for create or move."`
	Reason        string        `json:"reason,omitempty" jsonschema:"Optional plain-English explanation recorded on move, archive, or retry_run events."`
	Outcome       string        `json:"outcome,omitempty" jsonschema:"Archive outcome for action archive: completed or aborted (defaults to completed for marks_done columns and aborted otherwise)."`
	MediaBlobIDs  []string      `json:"media_blob_ids,omitempty" jsonschema:"Optional existing stored blob IDs to attach to a move event alongside reason, or blob IDs to remove for action remove_media."`
	Author        domain.Author `json:"author,omitempty" jsonschema:"Actor recording the change: agent (default) or human."`
	Approved      bool          `json:"approved,omitempty" jsonschema:"Set true only after explicit human approval when moving into a requires_approval column or deleting a card as agent."`
	OverrideLease bool          `json:"override_lease,omitempty" jsonschema:"Set true to force update or move on a card locked by an active automated run."`
}

type CardOutput struct {
	OK       bool                 `json:"ok"`
	Revision uint64               `json:"revision"`
	Card     *domain.CardSummary  `json:"card,omitempty"`
	Cards    []domain.CardSummary `json:"cards,omitempty"`
	Cleared  *int                 `json:"cleared,omitempty"`
	Archived *int                 `json:"archived,omitempty"`
}

type NoteInput struct {
	CardID       string        `json:"card_id" jsonschema:"Target card ID (for example T-0001) to append the note or media to."`
	Body         string        `json:"body" jsonschema:"Plain-English comment text to record on the card. May be empty when attaching media."`
	Author       domain.Author `json:"author,omitempty" jsonschema:"Actor recording the note: agent (default) or human."`
	RunURI       string        `json:"run_uri,omitempty" jsonschema:"Optional URI linking this note to an external or automated run."`
	MediaBlobIDs []string      `json:"media_blob_ids,omitempty" jsonschema:"Existing stored blob IDs to attach to this note."`
	MediaName    string        `json:"media_name,omitempty" jsonschema:"Optional display file name (including extension) for media_base64 or media_path. Use showcase.mp4 for showcase videos and reuse the exact existing filename when updating a deliverable (never add _v2, _qa, _final, _verified, or _fixed suffixes)."`
	MediaBase64  string        `json:"media_base64,omitempty" jsonschema:"Optional base64-encoded file payload up to 5 MiB (data URL prefix accepted). For larger files, use media_path."`
	MediaPath    string        `json:"media_path,omitempty" jsonschema:"Optional absolute path to a local file to stream and attach."`
}

type NoteOutput struct {
	OK       bool         `json:"ok"`
	Revision uint64       `json:"revision"`
	Event    domain.Event `json:"event"`
}

// ColumnPatch updates a subset of fields on one existing column without overwriting omitted fields.
type ColumnPatch struct {
	ID               string              `json:"id" jsonschema:"Existing column ID to update (required). Only supplied fields are changed; omitted fields are preserved."`
	Label            *string             `json:"label,omitempty" jsonschema:"Optional new display label for the column."`
	Mode             *domain.ColumnMode  `json:"mode,omitempty" jsonschema:"Optional new column mode: manual or automatic."`
	State            *domain.ColumnState `json:"state,omitempty" jsonschema:"Optional new column state: play, paused, or stopped."`
	MarksDone        *bool               `json:"marks_done,omitempty" jsonschema:"Optional toggle marking this column as a completed stage."`
	RequiresApproval *bool               `json:"requires_approval,omitempty" jsonschema:"Optional toggle requiring explicit human approval for AI moves into this column."`
	Workflow         *string             `json:"workflow,omitempty" jsonschema:"Optional workflow slug to attach (pass empty string to detach)."`
	Prompt           *string             `json:"prompt,omitempty" jsonschema:"Optional inline column prompt override (pass empty string to clear)."`
	Model            *string             `json:"model,omitempty" jsonschema:"Optional model override for automatic runs (pass empty string to inherit default_model)."`
	RequireDiff      *bool               `json:"require_diff,omitempty" jsonschema:"Optional toggle requiring Git diff before advancing."`
	RequireCleanGit  *bool               `json:"require_clean_git,omitempty" jsonschema:"Optional toggle requiring clean git status before advancing."`
	AutoMerge        *bool               `json:"auto_merge,omitempty" jsonschema:"Optional toggle enabling automatic merge on advance."`
	Gates            *[]domain.GateCmd   `json:"gates,omitempty" jsonschema:"Optional replacement list of deterministic command gates (pass empty array [] to clear)."`
	MaxRetries       *int                `json:"max_retries,omitempty" jsonschema:"Optional maximum automatic retry bounces before escalation."`
	MaxParallel      *int                `json:"max_parallel,omitempty" jsonschema:"Optional maximum concurrent automatic runs (degree of parallelism; 0 defaults to 1)."`
	IdleTimeoutSec   *int                `json:"idle_timeout_sec,omitempty" jsonschema:"Optional idle timeout in seconds for automatic runs (0 uses default)."`
	HardTimeoutSec   *int                `json:"hard_timeout_sec,omitempty" jsonschema:"Optional hard run timeout in seconds for automatic runs (0 uses default)."`
	RejectTo         *string             `json:"reject_to,omitempty" jsonschema:"Optional target column ID when rejecting a card (pass empty string to clear)."`
}

type ConfigInput struct {
	Action             string                   `json:"action" jsonschema:"Action to perform: get, update, health, backup_now, restore_backup, gc_blobs, create_column, reorder_columns, list_workflows, save_workflow, delete_workflow, list_tags, save_tag, delete_tag, list_prompts, save_prompt, or delete_prompt."`
	Theme              string                   `json:"theme,omitempty" jsonschema:"UI theme preference for action update: system, light, or dark."`
	ShowPrompts        *bool                    `json:"show_prompts,omitempty" jsonschema:"Show (true) or hide (false, default) the reusable Prompts drawer tab in Tabby and the Side Pane."`
	MiniApps                  *domain.MiniAppsSettings `json:"mini_apps,omitempty" jsonschema:"Enable or disable Tabby inline chat mini-apps (master enabled toggle and per-app overrides such as tabby_plan, tabby_review, tabby_retro, tabby_releases, and tabby_canvas; all default to true)."`
	ExcludedReleaseWorkspaces *[]string                `json:"excluded_release_workspaces,omitempty" jsonschema:"Workspace names or paths hidden from the Releases Portfolio Pending list (persisted ignore list). Pass an empty list to unhide all."`
	EnableGCSStorage   *bool                    `json:"enable_gcs_storage,omitempty" jsonschema:"Enable (true) or disable (false, default) the optional Google Cloud Storage backup and remote board feature."`
	Storage            *domain.StorageConfig    `json:"storage,omitempty" jsonschema:"Optional storage backend configuration for action update: {mode: local|backup|remote, bucket, prefix, endpoint}."`
	Approved           bool                     `json:"approved,omitempty" jsonschema:"Set true only after explicit human approval when running destructive actions such as restore_backup."`
	DefaultModel       *string         `json:"default_model,omitempty" jsonschema:"Default model identifier for automatic columns when action is update (pass empty string to clear)."`
	WorkspaceRoots     *[]string       `json:"workspace_roots,omitempty" jsonschema:"List of local directory paths scanned for git workspaces when action is update."`
	Locked             *bool           `json:"locked,omitempty" jsonschema:"Lock (true) or unlock (false) board layout reconfiguration (creating, deleting, or reordering columns) when action is update."`
	Columns            []domain.Column `json:"columns,omitempty" jsonschema:"Full ordered column definitions replacing the board columns when action is update. Include every persisted column field returned by action get (id, label, mode, state, marks_done, requires_approval, workflow, prompt, model, require_diff, require_clean_git, auto_merge, gates, max_retries, max_parallel, idle_timeout_sec, hard_timeout_sec, reject_to), or use column_patch for lossless single-column edits."`
	ColumnPatch        *ColumnPatch    `json:"column_patch,omitempty" jsonschema:"Partial update for one existing column by id when action is update; only supplied fields change while omitted fields and all other columns are preserved losslessly. Cannot be combined with columns."`
	Column             *domain.Column  `json:"column,omitempty" jsonschema:"New column definition to insert when action is create_column."`
	ColumnPosition     *int            `json:"column_position,omitempty" jsonschema:"Optional zero-based insert index for create_column (appends to end when omitted or past the last column)."`
	ColumnIDs          []string        `json:"column_ids,omitempty" jsonschema:"Full ordered list of existing column IDs when action is reorder_columns."`
	WorkflowName       string          `json:"workflow_name,omitempty" jsonschema:"Workflow slug identifier (lowercase letters, digits, hyphens, underscores). Required for save_workflow and delete_workflow."`
	WorkflowTitle      string          `json:"workflow_title,omitempty" jsonschema:"Human-readable workflow title for save_workflow."`
	WorkflowBody       string          `json:"workflow_body,omitempty" jsonschema:"Plain-text workflow instructions attached to columns for save_workflow."`
	TagName            string          `json:"tag_name,omitempty" jsonschema:"Tag name to define or remove. Required for save_tag and delete_tag."`
	TagColor           string          `json:"tag_color,omitempty" jsonschema:"Optional 6-digit hex text color (for example #ffffff) for save_tag."`
	TagBackground      string          `json:"tag_background,omitempty" jsonschema:"Optional 6-digit hex background color (for example #2563eb) for save_tag."`
	TagDescription     string          `json:"tag_description,omitempty" jsonschema:"Optional plain-English description or mini-prompt (no length limit) for save_tag. Shown on hover and injected into automated runner task prompts when a card has this tag."`
	TagSkipGitGates    bool            `json:"tag_skip_git_gates,omitempty" jsonschema:"When true for save_tag, cards carrying this tag skip automatic Git quality gates (require_diff, require_clean_git, and auto_merge) while still running column verification commands."`
	PromptName         string          `json:"prompt_name,omitempty" jsonschema:"Reusable prompt name (for example PO: Game Studio). Required for save_prompt and delete_prompt."`
	PromptPreviousName string          `json:"prompt_previous_name,omitempty" jsonschema:"Optional previous prompt name when renaming an existing prompt via save_prompt."`
	PromptBody         string          `json:"prompt_body,omitempty" jsonschema:"Reusable prompt text to store for save_prompt."`
	GraceWindowSec     *int            `json:"grace_window_sec,omitempty" jsonschema:"Optional grace window in seconds for action gc_blobs (defaults to 900 seconds; pass 0 to reclaim all currently unreferenced blobs immediately)."`
}

type HealthStatus struct {
	Backend string `json:"backend"`
	Healthy bool   `json:"healthy"`
	Message string `json:"message,omitempty"`
}

type ConfigOutput struct {
	OK                bool                          `json:"ok"`
	Storage           *domain.StorageStatus         `json:"storage,omitempty"`
	ReloadRecommended bool                          `json:"reload_recommended,omitempty"`
	Settings          *domain.Settings              `json:"settings,omitempty"`
	SettingsRevision uint64                        `json:"settings_revision,omitempty"`
	Board            *domain.Board                 `json:"board,omitempty"`
	Workspaces       *[]domain.DiscoveredWorkspace `json:"workspaces,omitempty"`
	Workflow         *domain.Workflow              `json:"workflow,omitempty"`
	Workflows        *[]domain.Workflow            `json:"workflows,omitempty"`
	Tag              *domain.TagDef                `json:"tag,omitempty"`
	Tags             *[]domain.TagDef              `json:"tags,omitempty"`
	Prompt           *domain.Prompt                `json:"prompt,omitempty"`
	Prompts          *[]domain.Prompt              `json:"prompts,omitempty"`
	Health           *HealthStatus                 `json:"health,omitempty"`
	BlobGC           *domain.BlobGCResult          `json:"blob_gc,omitempty"`
}

type AppSyncInput struct {
	SinceRevision         uint64 `json:"since_revision,omitempty"`
	SinceSettingsRevision uint64 `json:"since_settings_revision,omitempty"`
}

type AppSyncOutput struct {
	Changed           bool                          `json:"changed"`
	SettingsChanged   bool                          `json:"settings_changed"`
	Revision          uint64                        `json:"revision"`
	SettingsRevision  uint64                        `json:"settings_revision"`
	Backend           string                        `json:"backend"`
	Storage           *domain.StorageStatus         `json:"storage,omitempty"`
	ReloadRecommended bool                          `json:"reload_recommended,omitempty"`
	Settings          *domain.Settings              `json:"settings,omitempty"`
	Board            *domain.Board                 `json:"board,omitempty"`
	Cards            *[]domain.CardSummary         `json:"cards,omitempty"`
	Workspaces       *[]domain.DiscoveredWorkspace `json:"workspaces,omitempty"`
	Workflows        *[]domain.Workflow            `json:"workflows,omitempty"`
	Tags             *[]domain.TagDef              `json:"tags,omitempty"`
	Prompts          *[]domain.Prompt              `json:"prompts,omitempty"`
	Attention        *[]AttentionItem              `json:"attention,omitempty"`
	LiveRuns         *[]domain.LiveRun             `json:"live_runs,omitempty"`
	ArchivedCount    *int                          `json:"archived_count,omitempty"`
}

type AppFetchMediaInput struct {
	BlobID string `json:"blob_id"`
	Offset int64  `json:"offset,omitempty"`
	Length int64  `json:"length,omitempty"`
}

type AppFetchMediaOutput struct {
	BlobID      string `json:"blob_id"`
	Mime        string `json:"mime"`
	TotalBytes  int64  `json:"total_bytes"`
	Offset      int64  `json:"offset"`
	ChunkBase64 string `json:"chunk_base64"`
	Done        bool   `json:"done"`
}

type AppUploadMediaInput struct {
	FileName    string `json:"file_name"`
	UploadID    string `json:"upload_id,omitempty"`
	ChunkIndex  int    `json:"chunk_index"`
	TotalChunks int    `json:"total_chunks"`
	ChunkBase64 string `json:"chunk_base64"`
}

type AppUploadMediaOutput struct {
	UploadID string           `json:"upload_id"`
	Done     bool             `json:"done"`
	Media    *domain.MediaRef `json:"media,omitempty"`
}

type AppSaveMediaInput struct {
	BlobID   string `json:"blob_id"`
	FileName string `json:"file_name,omitempty"`
	SaveDir  string `json:"save_dir,omitempty"`
}

type AppSaveMediaOutput struct {
	SavedPath string `json:"saved_path"`
	SizeBytes int64  `json:"size_bytes"`
}

type DirEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type AppListDirsInput struct {
	Dir string `json:"dir,omitempty"`
}

type AppListDirsOutput struct {
	CurrentDir string     `json:"current_dir"`
	ParentDir  string     `json:"parent_dir,omitempty"`
	HomeDir    string     `json:"home_dir"`
	Dirs       []DirEntry `json:"dirs"`
}

type CanvasInput struct {
	Express  string         `json:"express,omitempty" jsonschema:"Compact line-oriented Express syntax compiled into validated A2UI v1.0 wire envelopes (mutually exclusive with messages)."`
	Messages []a2ui.Message `json:"messages,omitempty" jsonschema:"Ordered A2UI v1.0 raw wire envelopes (createSurface, updateComponents, updateDataModel; mutually exclusive with express)."`
}

type CanvasOutput struct {
	Surface  string          `json:"surface"`
	Settings domain.Settings `json:"settings"`
	Tags     []domain.TagDef `json:"tags,omitempty"`
	Canvas   *a2ui.Surface   `json:"canvas"`
	Revision uint64          `json:"revision"`
}
