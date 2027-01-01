/**
 * Copyright 2026 Daniela Petruzalek
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import type { CanvasSurface } from './canvas';

export type ColumnMode = 'manual' | 'automatic';
export type ColumnState = 'play' | 'paused' | 'stopped';
export type Author = 'human' | 'agent';
export type MediaKind = 'image' | 'video' | 'audio' | 'file';
export type ThemePreference = 'system' | 'light' | 'dark';
export type ViewMode = 'board' | 'focus' | 'prompts' | 'workflows' | 'tags' | 'archive';
export type AttentionKind = 'approval' | 'escalated' | 'paused_column';
export type ArchiveOutcome = 'completed' | 'aborted';
export type StorageMode = 'local' | 'backup' | 'remote';

export interface StorageConfig {
  mode: StorageMode;
  bucket?: string;
  prefix?: string;
  endpoint?: string;
}

export interface StorageStatus {
  mode: StorageMode;
  bucket?: string;
  prefix?: string;
  endpoint?: string;
  sync_state: string;
  last_synced_at?: string;
  last_error?: string;
}

export interface MiniAppsSettings {
  enabled?: boolean;
  apps?: Record<string, boolean>;
}

export interface Settings {
  theme: ThemePreference | '';
  show_prompts?: boolean;
  enable_gcs_storage?: boolean;
  storage?: StorageConfig;
  mini_apps?: MiniAppsSettings;
  excluded_release_workspaces?: string[];
}

export interface DiscoveredWorkspace {
  name: string;
  path: string;
}

export interface GateCmd {
  name: string;
  command: string;
  /** Go time.Duration in nanoseconds on the wire. */
  timeout?: number;
}

export interface GateResult {
  name: string;
  passed: boolean;
  exit_code: number;
  output_tail?: string;
}

export interface FactStrip {
  head_sha?: string;
  diff_stat?: string;
  gate_results?: GateResult[];
  recorded_at?: string;
}

export interface Workflow {
  name: string;
  title?: string;
  body: string;
  updated_at?: string;
}

export interface TagDef {
  name: string;
  color?: string;
  background?: string;
  description?: string;
  skip_git_gates?: boolean;
  updated_at?: string;
}

export interface PromptDef {
  name: string;
  body: string;
  updated_at?: string;
}

export interface Column {
  id: string;
  label: string;
  mode: ColumnMode;
  state?: ColumnState;
  marks_done?: boolean;
  requires_approval?: boolean;
  workflow?: string;
  prompt?: string;
  model?: string;
  require_diff?: boolean;
  require_clean_git?: boolean;
  auto_merge?: boolean;
  gates?: GateCmd[];
  max_retries?: number;
  max_parallel?: number;
  idle_timeout_sec?: number;
  hard_timeout_sec?: number;
  reject_to?: string;
}

export interface Board {
  columns: Column[];
  column_order?: Record<string, string[]>;
  next_card_num: number;
  revision: number;
  workspace_roots?: string[];
  default_model?: string;
  locked?: boolean;
  updated_at: string;
}

export interface RunLease {
  run_id: string;
  backend_run_id?: string;
  column_id: string;
  backend: string;
  claimed_at: string;
  expires_at: string;
}

export interface MediaRef {
  blob_id: string;
  kind: MediaKind;
  file_name: string;
  mime_type: string;
  size_bytes: number;
}

export interface Event {
  id: string;
  card_id: string;
  author: Author;
  kind: string;
  timestamp: string;
  from_col?: string;
  to_col?: string;
  body?: string;
  media?: MediaRef[];
  run_uri?: string;
  fact_strip?: FactStrip;
}

export type EnvMode = 'folder' | 'git' | 'worktree';

export interface CardEnvironment {
  path: string;
  mode: EnvMode;
}

export interface CardSummary {
  id: string;
  title: string;
  column: string;
  environment?: CardEnvironment | null;
  tags?: string[];
  depends_on?: string[];
  blocked_by?: string[];
  paired?: boolean;
  position?: number;
  revision: number;
  active_run?: RunLease | null;
  fact_strip?: FactStrip | null;
  media_count?: number;
  event_count?: number;
  bounces?: number;
  escalated?: boolean;
  stage_status?: string;
  archived?: boolean;
  archived_at?: string;
  archive_outcome?: ArchiveOutcome;
  created_at: string;
  updated_at: string;
}

export interface Card {
  id: string;
  title: string;
  description?: string;
  column: string;
  environment?: CardEnvironment | null;
  tags?: string[];
  depends_on?: string[];
  blocked_by?: string[];
  paired?: boolean;
  created_at: string;
  updated_at: string;
  archived?: boolean;
  archived_at?: string;
  archive_outcome?: ArchiveOutcome;
  revision: number;
  active_run?: RunLease | null;
  fact_strip?: FactStrip | null;
  media?: MediaRef[];
  events?: Event[];
  position?: number;
  event_count?: number;
  bounces?: number;
  escalated?: boolean;
}

export interface AttentionItem {
  kind: AttentionKind;
  card_id?: string;
  column_id?: string;
  retry_to_column_id?: string;
  retry_to_column_label?: string;
  title: string;
  detail: string;
  diff_stat?: string;
  updated_at: string;
}

export interface LiveRun {
  run_id: string;
  card_id: string;
  column_id: string;
  started_at: string;
  last_activity_at: string;
  last_message: string;
}

export interface OpenTabbyPayload {
  backend: string;
  storage?: StorageStatus;
  reload_recommended?: boolean;
  settings: Settings;
  board: Board;
  cards: CardSummary[];
  workspaces: DiscoveredWorkspace[];
  workflows?: Workflow[];
  tags?: TagDef[];
  prompts?: PromptDef[];
  attention: AttentionItem[];
  live_runs: LiveRun[];
  archived_count?: number;
  selected_card_id?: string;
  revision: number;
  settings_revision: number;
}

export type PlanBucket = 'backlog' | 'ready' | 'discuss';

export interface PlanCard extends CardSummary {
  tldr?: string;
}

export interface PlanPayload {
  surface: 'plan';
  title: string;
  prompt?: string;
  settings: Settings;
  backlog_column_id: string;
  backlog_column_label: string;
  ready_column_id: string;
  ready_column_label: string;
  cards: PlanCard[];
  total_matching: number;
  recommended_ready?: string[];
  recommended_discuss?: string[];
  revision: number;
}

export type ReviewDecision = 'hold' | 'approve' | 'reject' | 'discuss';
export type ReviewAttentionKind = 'approval' | 'escalated';

export interface ReviewCard extends CardSummary {
  column_label: string;
  attention_kind: ReviewAttentionKind;
  summary?: string;
  diff_stat?: string;
}

export interface ReviewPayload {
  surface: 'review';
  title: string;
  prompt?: string;
  settings: Settings;
  tags?: TagDef[];
  cards: ReviewCard[];
  total_matching: number;
  revision: number;
}

export type RetroTab = 'signals' | 'proposals';
export type RetroDecision = 'apply' | 'discuss' | 'skip';

export interface RetroProposal {
  id: string;
  title: string;
  target?: string;
  evidence_card_ids?: string[];
  summary?: string;
}

export interface RetroSignal {
  card_id: string;
  title: string;
  column: string;
  column_label?: string;
  archived?: boolean;
  reasons: string[];
  bounces?: number;
  escalations?: number;
  env_errors?: number;
  zero_media_qa_pass?: boolean;
  summary?: string;
}

export interface RetroSignalStats {
  scanned_cards: number;
  signal_cards: number;
  bounced_cards: number;
  escalated_cards: number;
  zero_media_qa_cards: number;
}

export interface RetroPayload {
  surface: 'retro';
  title: string;
  prompt?: string;
  settings: Settings;
  stats: RetroSignalStats;
  signals: RetroSignal[];
  proposals: RetroProposal[];
  revision: number;
}

export type ReleasesMode = 'portfolio' | 'workbench';
export type ReleaseTab = 'in_progress' | 'pending' | 'released';
export type PendingReleaseAction = 'patch' | 'minor' | 'major' | 'discuss' | 'hold' | 'hide' | 'inspect';
export type InProgressReleaseAction =
  | 'ship'
  | 'rework'
  | 'start'
  | 'cancel'
  | 'retry'
  | 'stop'
  | 'discuss'
  | 'hold'
  | 'inspect';
export type WorkbenchReleaseAction =
  | 'start_now'
  | 'stage_ready'
  | 'update_scope'
  | 'cancel'
  | 'stop_run'
  | 'retry'
  | 'ship'
  | 'rework'
  | 'discuss'
  | 'hold';
export type ReleaseStage = 'ready' | 'execute' | 'approval' | 'escalated';

export interface ReleaseRepo {
  name: string;
  path: string;
  latest_tag?: string;
  released_at?: string;
  ahead_count: number;
  suggested_bump?: 'patch' | 'minor' | 'major' | '';
  suggested_version?: string;
  dirty_count: number;
  highlights?: string[];
  untagged?: boolean;
  non_semver_tag?: boolean;
}

export interface InProgressRelease {
  card_id: string;
  title: string;
  workspace_name?: string;
  workspace_path?: string;
  target_version?: string;
  column_id: string;
  column_label: string;
  stage?: ReleaseStage;
  escalated?: boolean;
  is_running?: boolean;
  needs_action?: boolean;
  summary?: string;
  media_count?: number;
  media_names?: string[];
  blocked_by?: string[];
}

export interface ReleaseComposingCard {
  card_id: string;
  title: string;
  column_id: string;
  column_label: string;
  done: boolean;
  selected: boolean;
}

export interface ReleaseChecklist {
  working_tree_clean: boolean;
  dirty_count: number;
  total_cards: number;
  done_cards: number;
  open_cards: number;
  has_changelog: boolean;
  has_release_notes: boolean;
  attachments?: string[];
  has_visual_proof: boolean;
  missing_count: number;
}

export interface ReleaseWorkbenchItem {
  key: string;
  name: string;
  path?: string;
  latest_tag?: string;
  untagged?: boolean;
  ahead_count: number;
  dirty_count: number;
  suggested_bump?: 'patch' | 'minor' | 'major' | '';
  suggested_version?: string;
  patch_version?: string;
  minor_version?: string;
  major_version?: string;
  target_version?: string;
  active_card?: InProgressRelease;
  composing_cards: ReleaseComposingCard[];
  checklist: ReleaseChecklist;
}

export interface ReleasesPayload {
  surface: 'releases';
  mode?: ReleasesMode;
  title: string;
  prompt?: string;
  settings: Settings;
  workbench?: ReleaseWorkbenchItem[];
  pending: ReleaseRepo[];
  in_progress: InProgressRelease[];
  released: ReleaseRepo[];
  revision: number;
}

export interface CanvasPayload {
  surface: 'canvas';
  settings: Settings;
  tags?: TagDef[];
  canvas: CanvasSurface;
  revision: number;
}

export type InlinePayload = PlanPayload | ReviewPayload | RetroPayload | ReleasesPayload | CanvasPayload;
export interface AppSyncPayload {
  changed: boolean;
  settings_changed: boolean;
  revision: number;
  settings_revision: number;
  backend: string;
  storage?: StorageStatus;
  reload_recommended?: boolean;
  settings?: Settings;
  board?: Board;
  cards?: CardSummary[];
  workspaces?: DiscoveredWorkspace[];
  workflows?: Workflow[];
  tags?: TagDef[];
  prompts?: PromptDef[];
  attention?: AttentionItem[];
  live_runs?: LiveRun[];
  archived_count?: number;
}

export interface FetchMediaPayload {
  blob_id: string;
  mime: string;
  total_bytes: number;
  offset: number;
  chunk_base64: string;
  done: boolean;
}

export interface UploadMediaPayload {
  upload_id: string;
  done: boolean;
  media?: MediaRef;
}

export interface SaveMediaPayload {
  saved_path: string;
  size_bytes: number;
}

export interface DirEntry {
  name: string;
  path: string;
}

export interface ListDirsPayload {
  current_dir: string;
  parent_dir?: string;
  home_dir: string;
  dirs: DirEntry[];
}

export interface QueryCardPayload {
  revision: number;
  card: Card;
}

export interface ConversationEntry {
  kind: 'thought' | 'assistant' | 'tool' | 'system';
  text: string;
  timestamp: string;
}

export interface QueryRunsPayload {
  live_runs: LiveRun[];
  log?: string;
  prompt?: string;
  conversation?: ConversationEntry[];
}

export interface CardMutationPayload {
  ok: true;
  revision: number;
  card?: CardSummary;
  cards?: CardSummary[];
  cleared?: number;
  archived?: number;
}

export interface NotePayload {
  ok: true;
  revision: number;
  event: Event;
}

export interface ConfigPayload {
  ok: true;
  storage?: StorageStatus;
  reload_recommended?: boolean;
  settings?: Settings;
  settings_revision?: number;
  board?: Board;
  workspaces?: DiscoveredWorkspace[];
  workflow?: Workflow;
  workflows?: Workflow[];
  tag?: TagDef;
  tags?: TagDef[];
  prompt?: PromptDef;
  prompts?: PromptDef[];
  health?: {
    backend: string;
    healthy: boolean;
    message?: string;
  };
}

export function workspaceBasename(raw?: string): string {
  if (!raw) return '';
  const trimmed = raw.trim().replace(/[\\/]+$/, '');
  if (!trimmed) return '';
  const parts = trimmed.split(/[\\/]/);
  const last = parts[parts.length - 1] ?? trimmed;
  return last.endsWith('.git') && last.length > 4 ? last.slice(0, -4) : last;
}

/**
 * Deterministically maps a card's workspace basename to one of
 * the 8 harmonized Cat-Verse Palette B accent hues (`0`..`7`).
 */
export function cardAccentIndex(workspace?: string): number | null {
  const normalized = workspaceBasename(workspace).trim().toLowerCase();
  if (!normalized) return null;
  let hash = 2166136261;
  for (let i = 0; i < normalized.length; i++) {
    hash ^= normalized.charCodeAt(i);
    hash = Math.imul(hash, 16777619);
  }
  return (hash >>> 0) % 8;
}
