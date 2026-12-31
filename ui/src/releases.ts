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

import type {
  InProgressRelease,
  InProgressReleaseAction,
  PendingReleaseAction,
  ReleaseRepo,
  ReleasesPayload,
  ReleaseStage,
  ReleaseTab,
  ReleaseWorkbenchItem,
  WorkbenchReleaseAction,
} from './types';

const SEMVER_TAG_RE = /^(v?)(\d+)\.(\d+)\.(\d+)(?:[-+].*)?$/;

export function isWorkbenchPayload(payload: ReleasesPayload): boolean {
  return payload.mode === 'workbench' || (payload.workbench?.length ?? 0) > 0;
}

export function resolveCardStage(card: InProgressRelease): ReleaseStage {
  if (card.stage) return card.stage;
  if (card.escalated) return 'escalated';
  const col = card.column_id.toLowerCase();
  if (col === 'approval') return 'approval';
  if (col === 'ready') return 'ready';
  return 'execute';
}

export function cardNeedsAction(card: InProgressRelease): boolean {
  if (typeof card.needs_action === 'boolean') return card.needs_action;
  const stage = resolveCardStage(card);
  return stage === 'approval' || stage === 'escalated' || stage === 'ready';
}

export function defaultReleaseTab(payload: ReleasesPayload): ReleaseTab {
  if (payload.in_progress.some((card) => cardNeedsAction(card))) {
    return 'in_progress';
  }
  if (payload.pending.length > 0) return 'pending';
  if (payload.in_progress.length > 0) return 'in_progress';
  if (payload.released.length > 0) return 'released';
  return 'pending';
}

export function computeNextVersion(
  latestTag: string | undefined,
  bump: 'patch' | 'minor' | 'major',
  untagged?: boolean,
): string {
  if (untagged || !latestTag) {
    if (bump === 'major') return 'v1.0.0';
    return bump === 'minor' ? 'v0.1.0' : 'v0.0.1';
  }
  const m = SEMVER_TAG_RE.exec(latestTag.trim());
  if (!m) return '';
  const prefix = m[1] ?? '';
  const major = Number.parseInt(m[2], 10);
  const minor = Number.parseInt(m[3], 10);
  const patch = Number.parseInt(m[4], 10);
  if (bump === 'major') {
    return `${prefix}${major + 1}.0.0`;
  }
  if (bump === 'minor') {
    return `${prefix}${major}.${minor + 1}.0`;
  }
  return `${prefix}${major}.${minor}.${patch + 1}`;
}

export interface WorkbenchSelection {
  action?: WorkbenchReleaseAction;
  bump: 'patch' | 'minor' | 'major' | 'custom';
  customVersion: string;
  selectedCardIds: string[];
  requireShowcase: boolean;
  requireChangelog: boolean;
  reworkReason: string;
}

export function initWorkbenchSelections(
  items: ReleaseWorkbenchItem[],
): Record<string, WorkbenchSelection> {
  const out: Record<string, WorkbenchSelection> = {};
  for (const item of items) {
    let bump: WorkbenchSelection['bump'] = 'patch';
    let customVersion = '';
    if (item.target_version) {
      if (item.target_version === item.patch_version) bump = 'patch';
      else if (item.target_version === item.minor_version) bump = 'minor';
      else if (item.target_version === item.major_version) bump = 'major';
      else {
        bump = 'custom';
        customVersion = item.target_version;
      }
    } else if (item.suggested_bump === 'minor' || item.suggested_bump === 'major') {
      bump = item.suggested_bump;
    }

    const selectedCardIds = (item.composing_cards ?? [])
      .filter((c) => c.selected)
      .map((c) => c.card_id);

    out[item.key] = {
      bump,
      customVersion,
      selectedCardIds,
      requireShowcase: false,
      requireChangelog: !item.checklist.has_changelog,
      reworkReason: '',
    };
  }
  return out;
}

export function resolveWorkbenchTargetVersion(
  item: ReleaseWorkbenchItem,
  sel?: WorkbenchSelection,
): string {
  if (!sel) {
    return item.target_version || item.suggested_version || item.minor_version || item.patch_version || '';
  }
  if (sel.bump === 'custom') {
    return sel.customVersion.trim() || item.target_version || item.suggested_version || '';
  }
  if (sel.bump === 'major') {
    return item.major_version || computeNextVersion(item.latest_tag, 'major', item.untagged);
  }
  if (sel.bump === 'minor') {
    return item.minor_version || computeNextVersion(item.latest_tag, 'minor', item.untagged);
  }
  return item.patch_version || computeNextVersion(item.latest_tag, 'patch', item.untagged);
}

export function workbenchActionLabel(action: WorkbenchReleaseAction): string {
  switch (action) {
    case 'start_now':
      return 'Start release now';
    case 'stage_ready':
      return 'Stage in Ready';
    case 'update_scope':
      return 'Update scope';
    case 'cancel':
      return 'Cancel release';
    case 'stop_run':
      return 'Stop run';
    case 'retry':
      return 'Retry';
    case 'ship':
      return 'Ship (Deploy)';
    case 'rework':
      return 'Request rework';
    case 'discuss':
      return 'Discuss';
    case 'hold':
      return 'Hold';
  }
}

export function inProgressActionLabel(action: InProgressReleaseAction): string {
  switch (action) {
    case 'ship':
      return 'Ship (Deploy)';
    case 'rework':
      return 'Rework';
    case 'start':
      return 'Start';
    case 'cancel':
      return 'Cancel';
    case 'retry':
      return 'Retry';
    case 'stop':
      return 'Stop';
    case 'discuss':
      return 'Discuss';
    case 'hold':
      return 'Hold';
    case 'inspect':
      return 'Inspect';
  }
}

export interface LiveChecklistState {
  totalCards: number;
  doneCards: number;
  openCards: number;
  missingCount: number;
}

export function computeWorkbenchChecklist(
  item: ReleaseWorkbenchItem,
  sel?: WorkbenchSelection,
): LiveChecklistState {
  const editableScope = !item.active_card || resolveCardStage(item.active_card) === 'ready';
  let totalCards = item.checklist.total_cards;
  let doneCards = item.checklist.done_cards;
  let openCards = item.checklist.open_cards;

  if (editableScope && sel) {
    const selectedSet = new Set(sel.selectedCardIds);
    const chosen = (item.composing_cards ?? []).filter((c) => selectedSet.has(c.card_id));
    totalCards = chosen.length;
    doneCards = chosen.filter((c) => c.done).length;
    openCards = totalCards - doneCards;
  }

  let missingCount = 0;
  if (!item.checklist.working_tree_clean) missingCount++;
  if (openCards > 0) missingCount++;
  if (!item.checklist.has_release_notes) missingCount++;
  if (item.active_card && !item.checklist.has_visual_proof) missingCount++;

  return { totalCards, doneCards, openCards, missingCount };
}

export interface WorkbenchPlanSummary {
  totalActions: number;
  missingReworkReason: boolean;
  parts: string[];
}

export function computeWorkbenchSummary(
  items: ReleaseWorkbenchItem[],
  selections: Record<string, WorkbenchSelection>,
): WorkbenchPlanSummary {
  const counts = new Map<WorkbenchReleaseAction, number>();
  let totalActions = 0;
  let missingReworkReason = false;

  for (const item of items) {
    const sel = selections[item.key];
    if (!sel?.action) continue;
    totalActions++;
    counts.set(sel.action, (counts.get(sel.action) ?? 0) + 1);
    if (sel.action === 'rework' && !sel.reworkReason.trim()) {
      missingReworkReason = true;
    }
  }

  const order: WorkbenchReleaseAction[] = [
    'ship',
    'start_now',
    'stage_ready',
    'update_scope',
    'retry',
    'rework',
    'stop_run',
    'cancel',
    'discuss',
    'hold',
  ];
  const parts: string[] = [];
  for (const act of order) {
    const n = counts.get(act) ?? 0;
    if (n > 0) parts.push(`${n} ${workbenchActionLabel(act)}`);
  }

  return { totalActions, missingReworkReason, parts };
}

export function buildWorkbenchEnvelope(
  payload: ReleasesPayload,
  selections: Record<string, WorkbenchSelection>,
  note: string,
): string {
  const items = payload.workbench ?? [];
  const lines: string[] = ['[Tabby · Releases]'];
  if (items.length >= 2) {
    lines.push(`Release Wave (${items.length} projects):`);
  }

  for (const item of items) {
    const sel = selections[item.key];
    if (!sel?.action) continue;

    const from = item.untagged || !item.latest_tag ? 'untagged' : item.latest_tag;
    const target = resolveWorkbenchTargetVersion(item, sel);
    const ver = target ? `${from} -> ${target}` : from;
    const commits = `${item.ahead_count} ${item.ahead_count === 1 ? 'commit' : 'commits'}`;
    const tree = item.dirty_count > 0 ? `, ${item.dirty_count} dirty` : '';
    const pathPart = item.path ? ` [${item.path}]` : '';
    const cardPart = item.active_card
      ? ` · ${item.active_card.card_id} (${item.active_card.column_label})`
      : '';

    lines.push(
      `- ${item.name}: ${workbenchActionLabel(sel.action)} (${ver}, ${commits}${tree})${cardPart}${pathPart}`,
    );

    const editableScope =
      !item.active_card || resolveCardStage(item.active_card) === 'ready';
    if (editableScope && sel.selectedCardIds.length > 0 && sel.action !== 'cancel' && sel.action !== 'hold') {
      lines.push(`  Cards: ${sel.selectedCardIds.join(', ')}`);
    }
    if (editableScope && (sel.action === 'start_now' || sel.action === 'stage_ready' || sel.action === 'update_scope')) {
      const reqs: string[] = [];
      if (sel.requireShowcase) reqs.push('Record narrated showcase video');
      if (sel.requireChangelog) reqs.push('Update README / CHANGELOG');
      if (reqs.length > 0) {
        lines.push(`  Requirements: ${reqs.join(', ')}`);
      }
    }
    if (sel.action === 'rework' && sel.reworkReason.trim()) {
      lines.push(`  Reason: ${sel.reworkReason.trim()}`);
    }
  }

  const trimmedNote = note.trim();
  if (trimmedNote) {
    lines.push(`Note: ${trimmedNote}`);
  }
  return lines.join('\n');
}

export interface ReleasePlanSummary {
  ship: InProgressRelease[];
  rework: InProgressRelease[];
  start: InProgressRelease[];
  retry: InProgressRelease[];
  stop: InProgressRelease[];
  cancel: InProgressRelease[];
  patch: ReleaseRepo[];
  minor: ReleaseRepo[];
  major: ReleaseRepo[];
  inspectRepos: ReleaseRepo[];
  inspectCards: InProgressRelease[];
  hideRepos: ReleaseRepo[];
  discussRepos: ReleaseRepo[];
  discussCards: InProgressRelease[];
  holdRepos: ReleaseRepo[];
  holdCards: InProgressRelease[];
  totalActions: number;
  missingReworkReason: boolean;
  parts: string[];
}

export function computeReleaseSummary(
  payload: ReleasesPayload,
  pendingActions: Record<string, PendingReleaseAction>,
  inProgressActions: Record<string, InProgressReleaseAction>,
  reworkReasons: Record<string, string> = {},
): ReleasePlanSummary {
  const patch: ReleaseRepo[] = [];
  const minor: ReleaseRepo[] = [];
  const major: ReleaseRepo[] = [];
  const inspectRepos: ReleaseRepo[] = [];
  const hideRepos: ReleaseRepo[] = [];
  const discussRepos: ReleaseRepo[] = [];
  const holdRepos: ReleaseRepo[] = [];

  for (const repo of payload.pending) {
    const action = pendingActions[repo.path];
    if (action === 'patch') patch.push(repo);
    else if (action === 'minor') minor.push(repo);
    else if (action === 'major') major.push(repo);
    else if (action === 'inspect') inspectRepos.push(repo);
    else if (action === 'hide') hideRepos.push(repo);
    else if (action === 'discuss') discussRepos.push(repo);
    else if (action === 'hold') holdRepos.push(repo);
  }
  for (const repo of payload.released) {
    const action = pendingActions[repo.path];
    if (action === 'inspect') inspectRepos.push(repo);
    else if (action === 'hide') hideRepos.push(repo);
  }

  const ship: InProgressRelease[] = [];
  const rework: InProgressRelease[] = [];
  const start: InProgressRelease[] = [];
  const retry: InProgressRelease[] = [];
  const stop: InProgressRelease[] = [];
  const cancel: InProgressRelease[] = [];
  const inspectCards: InProgressRelease[] = [];
  const discussCards: InProgressRelease[] = [];
  const holdCards: InProgressRelease[] = [];
  let missingReworkReason = false;

  for (const card of payload.in_progress) {
    const action = inProgressActions[card.card_id];
    if (action === 'ship') ship.push(card);
    else if (action === 'rework') {
      rework.push(card);
      if (!(reworkReasons[card.card_id] ?? '').trim()) {
        missingReworkReason = true;
      }
    } else if (action === 'start') start.push(card);
    else if (action === 'retry') retry.push(card);
    else if (action === 'stop') stop.push(card);
    else if (action === 'cancel') cancel.push(card);
    else if (action === 'inspect') inspectCards.push(card);
    else if (action === 'discuss') discussCards.push(card);
    else if (action === 'hold') holdCards.push(card);
  }

  const discussTotal = discussRepos.length + discussCards.length;
  const holdTotal = holdRepos.length + holdCards.length;
  const inspectTotal = inspectRepos.length + inspectCards.length;

  const parts: string[] = [];
  if (ship.length > 0) parts.push(`${ship.length} Ship`);
  if (rework.length > 0) parts.push(`${rework.length} Rework`);
  if (start.length > 0) parts.push(`${start.length} Start`);
  if (retry.length > 0) parts.push(`${retry.length} Retry`);
  if (stop.length > 0) parts.push(`${stop.length} Stop`);
  if (cancel.length > 0) parts.push(`${cancel.length} Cancel`);
  if (patch.length > 0) parts.push(`${patch.length} Patch`);
  if (minor.length > 0) parts.push(`${minor.length} Minor`);
  if (major.length > 0) parts.push(`${major.length} Major`);
  if (inspectTotal > 0) parts.push(`${inspectTotal} Inspect`);
  if (hideRepos.length > 0) parts.push(`${hideRepos.length} Hide`);
  if (discussTotal > 0) parts.push(`${discussTotal} Discuss`);
  if (holdTotal > 0) parts.push(`${holdTotal} Hold`);

  const totalActions =
    ship.length +
    rework.length +
    start.length +
    retry.length +
    stop.length +
    cancel.length +
    patch.length +
    minor.length +
    major.length +
    inspectTotal +
    hideRepos.length +
    discussTotal +
    holdTotal;

  return {
    ship,
    rework,
    start,
    retry,
    stop,
    cancel,
    patch,
    minor,
    major,
    inspectRepos,
    inspectCards,
    hideRepos,
    discussRepos,
    discussCards,
    holdRepos,
    holdCards,
    totalActions,
    missingReworkReason,
    parts,
  };
}

function formatRepoLine(repo: ReleaseRepo, bump?: 'patch' | 'minor' | 'major'): string {
  const from = repo.untagged ? 'untagged' : repo.latest_tag || 'untagged';
  const commits = `${repo.ahead_count} ${repo.ahead_count === 1 ? 'commit' : 'commits'}`;
  const tree = repo.dirty_count > 0 ? `, ${repo.dirty_count} dirty` : '';
  if (bump) {
    const target = computeNextVersion(repo.latest_tag, bump, repo.untagged || repo.non_semver_tag);
    const ver = target ? `${from} -> ${target}` : from;
    return `- ${repo.name} (${ver}, ${commits}${tree}) [${repo.path}]`;
  }
  return `- ${repo.name} (${from}, ${commits}${tree}) [${repo.path}]`;
}

function formatCardLine(card: InProgressRelease): string {
  const ver =
    card.target_version && !card.title.includes(card.target_version)
      ? ` (${card.target_version})`
      : '';
  return `- ${card.card_id}: ${card.title}${ver} (In Progress · ${card.column_label})`;
}

export function buildReleaseEnvelope(
  payload: ReleasesPayload,
  pendingActions: Record<string, PendingReleaseAction>,
  inProgressActions: Record<string, InProgressReleaseAction>,
  note: string,
  reworkReasons: Record<string, string> = {},
): string {
  const summary = computeReleaseSummary(payload, pendingActions, inProgressActions, reworkReasons);
  const lines: string[] = ['[Tabby · Releases]'];

  if (summary.ship.length > 0) {
    lines.push(`Ship (Deploy) (${summary.ship.length}):`);
    for (const card of summary.ship) lines.push(formatCardLine(card));
  }
  if (summary.rework.length > 0) {
    lines.push(`Request rework (${summary.rework.length}):`);
    for (const card of summary.rework) {
      lines.push(formatCardLine(card));
      const reason = (reworkReasons[card.card_id] ?? '').trim();
      if (reason) lines.push(`  Reason: ${reason}`);
    }
  }
  if (summary.start.length > 0) {
    lines.push(`Start release (${summary.start.length}):`);
    for (const card of summary.start) lines.push(formatCardLine(card));
  }
  if (summary.retry.length > 0) {
    lines.push(`Retry release (${summary.retry.length}):`);
    for (const card of summary.retry) lines.push(formatCardLine(card));
  }
  if (summary.stop.length > 0) {
    lines.push(`Stop run (${summary.stop.length}):`);
    for (const card of summary.stop) lines.push(formatCardLine(card));
  }
  if (summary.cancel.length > 0) {
    lines.push(`Cancel release (${summary.cancel.length}):`);
    for (const card of summary.cancel) lines.push(formatCardLine(card));
  }
  if (summary.patch.length > 0) {
    lines.push(`Patch release (${summary.patch.length}):`);
    for (const repo of summary.patch) lines.push(formatRepoLine(repo, 'patch'));
  }
  if (summary.minor.length > 0) {
    lines.push(`Minor release (${summary.minor.length}):`);
    for (const repo of summary.minor) lines.push(formatRepoLine(repo, 'minor'));
  }
  if (summary.major.length > 0) {
    lines.push(`Major release (${summary.major.length}):`);
    for (const repo of summary.major) lines.push(formatRepoLine(repo, 'major'));
  }
  const inspectTotal = summary.inspectRepos.length + summary.inspectCards.length;
  if (inspectTotal > 0) {
    lines.push(`Inspect in Workbench (${inspectTotal}):`);
    for (const repo of summary.inspectRepos) lines.push(formatRepoLine(repo));
    for (const card of summary.inspectCards) lines.push(formatCardLine(card));
  }
  if (summary.hideRepos.length > 0) {
    lines.push(`Hide from Releases (${summary.hideRepos.length}):`);
    for (const repo of summary.hideRepos) {
      lines.push(`- ${repo.name} [${repo.path}]`);
    }
  }
  const discussTotal = summary.discussRepos.length + summary.discussCards.length;
  if (discussTotal > 0) {
    lines.push(`Discuss (${discussTotal}):`);
    for (const repo of summary.discussRepos) lines.push(formatRepoLine(repo));
    for (const card of summary.discussCards) lines.push(formatCardLine(card));
  }
  const holdTotal = summary.holdRepos.length + summary.holdCards.length;
  if (holdTotal > 0) {
    lines.push(`Hold (${holdTotal}):`);
    for (const repo of summary.holdRepos) lines.push(formatRepoLine(repo));
    for (const card of summary.holdCards) lines.push(formatCardLine(card));
  }

  const trimmedNote = note.trim();
  if (trimmedNote) {
    lines.push(`Note: ${trimmedNote}`);
  }
  return lines.join('\n');
}
