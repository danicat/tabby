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

import type { RetroDecision, RetroProposal, RetroSignal } from './types';

export interface RetroDecisionSummary {
  apply: RetroProposal[];
  discuss: RetroProposal[];
  skip: RetroProposal[];
  decidedCount: number;
}

export function groupRetroDecisions(
  proposals: RetroProposal[],
  decisions: Record<string, RetroDecision | undefined>,
): RetroDecisionSummary {
  const apply: RetroProposal[] = [];
  const discuss: RetroProposal[] = [];
  const skip: RetroProposal[] = [];

  for (const proposal of proposals) {
    const decision = decisions[proposal.id];
    if (decision === 'apply') {
      apply.push(proposal);
    } else if (decision === 'discuss') {
      discuss.push(proposal);
    } else if (decision === 'skip') {
      skip.push(proposal);
    }
  }

  return {
    apply,
    discuss,
    skip,
    decidedCount: apply.length + discuss.length + skip.length,
  };
}

function formatProposalLine(p: RetroProposal): string {
  const target = p.target?.trim() ? ` [${p.target.trim()}]` : '';
  const evidence =
    p.evidence_card_ids && p.evidence_card_ids.length > 0
      ? ` (evidence: ${p.evidence_card_ids.join(', ')})`
      : '';
  return `- ${p.id}${target}: ${p.title}${evidence}`;
}

export function buildRetroEnvelope(
  proposals: RetroProposal[],
  decisions: Record<string, RetroDecision | undefined>,
  note: string,
): string {
  const grouped = groupRetroDecisions(proposals, decisions);
  const lines: string[] = ['[Tabby · Retro]'];

  if (grouped.apply.length > 0) {
    lines.push(`Apply (${grouped.apply.length}):`);
    for (const p of grouped.apply) {
      lines.push(formatProposalLine(p));
    }
  }
  if (grouped.discuss.length > 0) {
    lines.push(`Discuss (${grouped.discuss.length}):`);
    for (const p of grouped.discuss) {
      lines.push(formatProposalLine(p));
    }
  }
  if (grouped.skip.length > 0) {
    lines.push(`Skip (${grouped.skip.length}):`);
    for (const p of grouped.skip) {
      lines.push(formatProposalLine(p));
    }
  }
  const trimmedNote = note.trim();
  if (trimmedNote) {
    lines.push(`Note: ${trimmedNote}`);
  }
  return lines.join('\n');
}

export function buildRetroReceipt(
  proposals: RetroProposal[],
  decisions: Record<string, RetroDecision | undefined>,
): string {
  const grouped = groupRetroDecisions(proposals, decisions);
  const parts: string[] = [];
  if (grouped.apply.length > 0) parts.push(`${grouped.apply.length} Apply`);
  if (grouped.discuss.length > 0) parts.push(`${grouped.discuss.length} Discuss`);
  if (grouped.skip.length > 0) parts.push(`${grouped.skip.length} Skip`);
  if (parts.length === 0) return 'Retro note sent to chat';
  return `Decisions sent · ${parts.join(' · ')}`;
}

export interface SignalBadge {
  label: string;
  tone: 'warning' | 'danger' | 'info';
}

export function signalBadges(sig: RetroSignal): SignalBadge[] {
  const badges: SignalBadge[] = [];
  if ((sig.bounces ?? 0) > 0) {
    const n = sig.bounces ?? 0;
    badges.push({ label: n === 1 ? '1 bounce' : `${n} bounces`, tone: 'warning' });
  }
  if ((sig.escalations ?? 0) > 0) {
    badges.push({ label: 'Escalated', tone: 'danger' });
  }
  if ((sig.env_errors ?? 0) > 0) {
    const n = sig.env_errors ?? 0;
    badges.push({ label: n === 1 ? 'Env error' : `${n} env errors`, tone: 'danger' });
  }
  if (sig.zero_media_qa_pass) {
    badges.push({ label: '0-media QA', tone: 'info' });
  }
  return badges;
}
