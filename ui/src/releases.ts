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
  PendingReleaseAction,
  ReleaseRepo,
  ReleasesPayload,
  ReleaseTab,
} from './types';

const SEMVER_TAG_RE = /^(v?)(\d+)\.(\d+)\.(\d+)(?:[-+].*)?$/;

export function defaultReleaseTab(payload: ReleasesPayload): ReleaseTab {
  if (payload.pending.length > 0) return 'pending';
  if (payload.in_progress.length > 0) return 'in_progress';
  if (payload.released.length > 0) return 'released';
  return 'pending';
}

export function computeNextVersion(latestTag: string | undefined, bump: 'patch' | 'minor', untagged?: boolean): string {
  if (untagged || !latestTag) {
    return bump === 'minor' ? 'v0.1.0' : 'v0.0.1';
  }
  const m = SEMVER_TAG_RE.exec(latestTag.trim());
  if (!m) return '';
  const prefix = m[1] ?? '';
  const major = Number.parseInt(m[2], 10);
  const minor = Number.parseInt(m[3], 10);
  const patch = Number.parseInt(m[4], 10);
  if (bump === 'minor') {
    return `${prefix}${major}.${minor + 1}.0`;
  }
  return `${prefix}${major}.${minor}.${patch + 1}`;
}

export interface ReleasePlanSummary {
  patch: ReleaseRepo[];
  minor: ReleaseRepo[];
  discussRepos: ReleaseRepo[];
  discussCards: InProgressRelease[];
  hold: ReleaseRepo[];
  totalActions: number;
  parts: string[];
}

export function computeReleaseSummary(
  payload: ReleasesPayload,
  pendingActions: Record<string, PendingReleaseAction>,
  discussCardIds: Record<string, boolean>,
): ReleasePlanSummary {
  const patch: ReleaseRepo[] = [];
  const minor: ReleaseRepo[] = [];
  const discussRepos: ReleaseRepo[] = [];
  const hold: ReleaseRepo[] = [];

  for (const repo of payload.pending) {
    const action = pendingActions[repo.path];
    if (action === 'patch') patch.push(repo);
    else if (action === 'minor') minor.push(repo);
    else if (action === 'discuss') discussRepos.push(repo);
    else if (action === 'hold') hold.push(repo);
  }

  const discussCards: InProgressRelease[] = payload.in_progress.filter(
    (card) => Boolean(discussCardIds[card.card_id]),
  );

  const discussTotal = discussRepos.length + discussCards.length;
  const parts: string[] = [];
  if (patch.length > 0) parts.push(`${patch.length} Patch`);
  if (minor.length > 0) parts.push(`${minor.length} Minor`);
  if (discussTotal > 0) parts.push(`${discussTotal} Discuss`);
  if (hold.length > 0) parts.push(`${hold.length} Hold`);

  return {
    patch,
    minor,
    discussRepos,
    discussCards,
    hold,
    totalActions: patch.length + minor.length + discussTotal + hold.length,
    parts,
  };
}

function formatRepoLine(repo: ReleaseRepo, bump?: 'patch' | 'minor'): string {
  const from = repo.untagged ? 'untagged' : repo.latest_tag || 'untagged';
  const commits = `${repo.ahead_count} ${repo.ahead_count === 1 ? 'commit' : 'commits'}`;
  const tree = repo.dirty_count > 0 ? `, ${repo.dirty_count} dirty` : '';
  if (bump) {
    const target = computeNextVersion(repo.latest_tag, bump, repo.untagged);
    const ver = target ? `${from} -> ${target}` : from;
    return `- ${repo.name} (${ver}, ${commits}${tree}) [${repo.path}]`;
  }
  return `- ${repo.name} (${from}, ${commits}${tree}) [${repo.path}]`;
}

export function buildReleaseEnvelope(
  payload: ReleasesPayload,
  pendingActions: Record<string, PendingReleaseAction>,
  discussCardIds: Record<string, boolean>,
  note: string,
): string {
  const summary = computeReleaseSummary(payload, pendingActions, discussCardIds);
  const lines: string[] = ['[Tabby · Releases]'];

  if (summary.patch.length > 0) {
    lines.push(`Patch release (${summary.patch.length}):`);
    for (const repo of summary.patch) {
      lines.push(formatRepoLine(repo, 'patch'));
    }
  }
  if (summary.minor.length > 0) {
    lines.push(`Minor release (${summary.minor.length}):`);
    for (const repo of summary.minor) {
      lines.push(formatRepoLine(repo, 'minor'));
    }
  }
  const discussTotal = summary.discussRepos.length + summary.discussCards.length;
  if (discussTotal > 0) {
    lines.push(`Discuss (${discussTotal}):`);
    for (const repo of summary.discussRepos) {
      lines.push(formatRepoLine(repo));
    }
    for (const card of summary.discussCards) {
      const ver =
        card.target_version && !card.title.includes(card.target_version)
          ? ` (${card.target_version})`
          : '';
      lines.push(`- ${card.card_id}: ${card.title}${ver} (In Progress · ${card.column_label})`);
    }
  }
  if (summary.hold.length > 0) {
    lines.push(`Hold (${summary.hold.length}):`);
    for (const repo of summary.hold) {
      lines.push(formatRepoLine(repo));
    }
  }
  const trimmedNote = note.trim();
  if (trimmedNote) {
    lines.push(`Note: ${trimmedNote}`);
  }
  return lines.join('\n');
}
