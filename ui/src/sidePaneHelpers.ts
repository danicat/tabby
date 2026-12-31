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

import type { Card, CardSummary, Event as TabbyEvent, LiveRun, MediaRef } from './types';

export type LayoutMode = 'sidepane' | 'full';
export type LayoutOverride = 'auto' | LayoutMode;
export type SidePaneDetailTab = 'attachments' | 'highlights' | 'spec';

/**
 * Resolves whether Tabby should render the compact Side Pane or the Full Board.
 * Non-chat hosts always render the Full Board. Chat-capable hosts default to
 * Side Pane on narrow viewports (< 1024px) and Full Board on wide viewports,
 * while honoring an explicit user toggle override in either direction.
 */
export function resolveLayoutMode(opts: {
  canPairWithChat: boolean;
  isCompactViewport: boolean;
  override: LayoutOverride;
}): LayoutMode {
  if (!opts.canPairWithChat) return 'full';
  if (opts.override !== 'auto') return opts.override;
  return opts.isCompactViewport ? 'sidepane' : 'full';
}

/**
 * Returns the active live run metadata and running state for a card.
 */
export function getCardRunState(
  card: Pick<CardSummary | Card, 'id' | 'column' | 'active_run'>,
  liveRunByCardId: Map<string, LiveRun>,
): { isRunning: boolean; liveRun: LiveRun | null; columnId: string; statusText: string } {
  const liveRun = liveRunByCardId.get(card.id) ?? null;
  const isRunning = Boolean(liveRun || card.active_run);
  const columnId = liveRun?.column_id || card.active_run?.column_id || card.column;
  const rawMsg = liveRun?.last_message?.replace(/\s+/g, ' ').trim() ?? '';
  const cleaned = rawMsg.replace(/^\[[a-z_ -]+\]\s*/i, '');
  const statusText = cleaned || 'Running automated stage...';
  return { isRunning, liveRun, columnId, statusText };
}

const SIDE_PANE_COMMENT_KINDS = new Set([
  'commented',
  'completed',
  'rejected',
  'bounced',
  'escalated',
  'failed',
  'env_error',
]);

/**
 * Returns recent human/agent comments and notable outcomes (newest first)
 * for display in the Side Pane card detail view.
 */
export function getRecentSidePaneComments(events?: TabbyEvent[], limit = 8): TabbyEvent[] {
  if (!events || events.length === 0) return [];
  const out: TabbyEvent[] = [];
  for (let i = events.length - 1; i >= 0 && out.length < limit; i--) {
    const ev = events[i];
    if (
      SIDE_PANE_COMMENT_KINDS.has(ev.kind) ||
      (ev.kind === 'moved' && Boolean(ev.body?.trim()))
    ) {
      out.push(ev);
    }
  }
  return out;
}

/**
 * Returns high-signal activity highlights (newest first) for the Side Pane:
 * comments, QA/stage verdicts, rejections, bounces, escalations, failures,
 * environment blockers, and move notes. Noisy lifecycle churn (created,
 * claimed, released, updated, un-noted moves) is omitted.
 */
export function getSidePaneHighlights(events?: TabbyEvent[], limit = 25): TabbyEvent[] {
  return getRecentSidePaneComments(events, limit);
}

/**
 * Chooses the initial Side Pane detail tab for a card:
 * - Attachments when the card has media/files (keeps showcase videos & screenshots above the fold)
 * - Highlights when the card needs attention and has highlights (e.g. QA verdict or escalation)
 * - Spec otherwise
 */
export function resolveDefaultSidePaneTab(opts: {
  attachmentCount: number;
  highlightCount: number;
  needsAttention: boolean;
}): SidePaneDetailTab {
  if (opts.attachmentCount > 0) return 'attachments';
  if (opts.needsAttention && opts.highlightCount > 0) return 'highlights';
  return 'spec';
}

function attachmentKindRank(ref: Pick<MediaRef, 'kind' | 'mime_type'>): number {
  if (ref.kind === 'video' || ref.mime_type?.startsWith('video/')) return 0;
  if (ref.kind === 'image' || ref.mime_type?.startsWith('image/')) return 1;
  if (ref.kind === 'audio' || ref.mime_type?.startsWith('audio/')) return 2;
  return 3;
}

/**
 * Orders attachment groups for the narrow Side Pane so showcase videos and
 * screenshots sit above the fold ahead of audio and compact file rows,
 * preserving relative newest-first order within each media type.
 */
export function orderSidePaneAttachments<T extends { latest: Pick<MediaRef, 'kind' | 'mime_type'> }>(
  groups: readonly T[],
): T[] {
  return groups
    .map((group, index) => ({ group, index, rank: attachmentKindRank(group.latest) }))
    .sort((a, b) => (a.rank !== b.rank ? a.rank - b.rank : a.index - b.index))
    .map((entry) => entry.group);
}
