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

import type { ReviewCard, ReviewDecision } from './types';

export interface RejectedCardDecision {
  card: ReviewCard;
  reason: string;
}

export interface ReviewDecisionSummary {
  approved: ReviewCard[];
  rejected: RejectedCardDecision[];
  discussed: ReviewCard[];
  held: ReviewCard[];
  missingRejectReasonIds: string[];
  totalDecided: number;
}

export function buildInitialDecisions(cards: readonly ReviewCard[]): Record<string, ReviewDecision> {
  const map: Record<string, ReviewDecision> = {};
  for (const card of cards) {
    map[card.id] = 'hold';
  }
  return map;
}

export function computeReviewDecisions(
  cards: readonly ReviewCard[],
  decisions: Readonly<Record<string, ReviewDecision>>,
  reasons: Readonly<Record<string, string>>,
): ReviewDecisionSummary {
  const approved: ReviewCard[] = [];
  const rejected: RejectedCardDecision[] = [];
  const discussed: ReviewCard[] = [];
  const held: ReviewCard[] = [];
  const missingRejectReasonIds: string[] = [];

  for (const card of cards) {
    const decision = decisions[card.id] ?? 'hold';
    switch (decision) {
      case 'approve':
        approved.push(card);
        break;
      case 'reject': {
        const reason = (reasons[card.id] ?? '').trim();
        if (!reason) {
          missingRejectReasonIds.push(card.id);
        }
        rejected.push({ card, reason });
        break;
      }
      case 'discuss':
        discussed.push(card);
        break;
      default:
        held.push(card);
        break;
    }
  }

  return {
    approved,
    rejected,
    discussed,
    held,
    missingRejectReasonIds,
    totalDecided: approved.length + rejected.length + discussed.length,
  };
}

export function buildReviewEnvelope(
  cards: readonly ReviewCard[],
  decisions: Readonly<Record<string, ReviewDecision>>,
  reasons: Readonly<Record<string, string>>,
  note: string,
): string {
  const summary = computeReviewDecisions(cards, decisions, reasons);
  const lines: string[] = ['[Tabby · Review]'];

  if (summary.approved.length > 0) {
    lines.push(`Approve (${summary.approved.length}):`);
    for (const c of summary.approved) {
      lines.push(`- ${c.id}: ${c.title}`);
    }
  }

  if (summary.rejected.length > 0) {
    lines.push(`Reject (${summary.rejected.length}):`);
    for (const { card, reason } of summary.rejected) {
      const cleanReason = reason.replace(/\s+/g, ' ').trim();
      lines.push(`- ${card.id}: ${card.title} — Reason: ${cleanReason}`);
    }
  }

  if (summary.discussed.length > 0) {
    lines.push(`Discuss (${summary.discussed.length}):`);
    for (const c of summary.discussed) {
      lines.push(`- ${c.id}: ${c.title}`);
    }
  }

  const trimmedNote = note.trim();
  if (trimmedNote) {
    lines.push(`Note: ${trimmedNote}`);
  }

  return lines.join('\n');
}

export function formatReviewSummaryParts(summary: ReviewDecisionSummary): string[] {
  const parts: string[] = [];
  if (summary.approved.length > 0) parts.push(`${summary.approved.length} Approved`);
  if (summary.rejected.length > 0) parts.push(`${summary.rejected.length} Rejected`);
  if (summary.discussed.length > 0) parts.push(`${summary.discussed.length} Discuss`);
  return parts;
}

export function formatReviewReceipt(summary: ReviewDecisionSummary): string {
  const parts = formatReviewSummaryParts(summary);
  return parts.length > 0 ? `Decisions sent · ${parts.join(' · ')}` : 'Review note sent to chat';
}
