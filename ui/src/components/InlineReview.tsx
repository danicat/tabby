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

import type { JSX } from 'preact';
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { IconCheck, IconFolder, IconPaperclip, TabbyLogo } from '../icons';
import type { TabbyClient } from '../mcp';
import {
  buildInitialDecisions,
  buildReviewEnvelope,
  computeReviewDecisions,
  formatReviewReceipt,
  formatReviewSummaryParts,
} from '../reviewEnvelope';
import { buildTagMap, renderTagPill } from '../tags';
import {
  workspaceBasename,
  type ReviewCard,
  type ReviewDecision,
  type ReviewPayload,
} from '../types';

const PAGE_SIZE = 4;
const MAX_INLINE_TAGS = 4;

interface InlineReviewProps {
  client: TabbyClient;
  payload: ReviewPayload;
}

const DECISION_OPTIONS: readonly { id: ReviewDecision; label: string }[] = [
  { id: 'approve', label: 'Approve' },
  { id: 'reject', label: 'Reject' },
  { id: 'discuss', label: 'Discuss' },
  { id: 'hold', label: 'Hold' },
];

function attentionBadgeText(card: ReviewCard): string {
  const kindLabel = card.attention_kind === 'escalated' ? 'Escalated' : 'Approval';
  const colLabel = card.column_label?.trim();
  if (colLabel && colLabel.toLowerCase() !== kindLabel.toLowerCase()) {
    return `${kindLabel} · ${colLabel}`;
  }
  return kindLabel;
}

export function InlineReview({ client, payload }: InlineReviewProps): JSX.Element {
  const rootRef = useRef<HTMLDivElement>(null);
  const lastReportedHeightRef = useRef<number>(0);

  const [decisions, setDecisions] = useState<Record<string, ReviewDecision>>(() =>
    buildInitialDecisions(payload.cards),
  );
  const [reasons, setReasons] = useState<Record<string, string>>({});
  const [page, setPage] = useState(0);
  const [note, setNote] = useState('');
  const [sending, setSending] = useState(false);
  const [sentReceipt, setSentReceipt] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  useEffect(() => {
    setDecisions(buildInitialDecisions(payload.cards));
    setReasons({});
    setPage(0);
    setNote('');
    setSentReceipt(null);
    setErrorMsg(null);
  }, [payload]);

  const tagMap = useMemo(() => buildTagMap(payload.tags ?? []), [payload.tags]);

  const summary = useMemo(
    () => computeReviewDecisions(payload.cards, decisions, reasons),
    [payload.cards, decisions, reasons],
  );

  const summaryParts = useMemo(() => formatReviewSummaryParts(summary), [summary]);

  const totalPages = Math.max(1, Math.ceil(payload.cards.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages - 1);

  const visibleCards = useMemo(() => {
    const start = safePage * PAGE_SIZE;
    return payload.cards.slice(start, start + PAGE_SIZE);
  }, [payload.cards, safePage]);

  const locked = sentReceipt !== null;
  const canSend = client.canSendMessage();
  const hasMissingReason = summary.missingRejectReasonIds.length > 0;
  const nothingToSend = summary.totalDecided === 0 && !note.trim();

  // Keep iframe tightly sized to outer shell without inner scrollboxes.
  useEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    const report = () => {
      const target = el.parentElement ?? el;
      const measured = Math.ceil(target.getBoundingClientRect().height);
      const nextHeight = measured > 0 ? measured + 4 : 0;
      if (nextHeight > 0 && nextHeight !== lastReportedHeightRef.current) {
        lastReportedHeightRef.current = nextHeight;
        client.reportInlineHeight(nextHeight);
      }
    };
    report();
    const raf = window.requestAnimationFrame(report);
    const ro = new ResizeObserver(report);
    ro.observe(el);
    return () => {
      window.cancelAnimationFrame(raf);
      ro.disconnect();
    };
  }, [client, payload, safePage, decisions, sentReceipt, errorMsg]);

  const setCardDecision = (cardId: string, next: ReviewDecision) => {
    if (locked || sending) return;
    setDecisions((prev) => ({ ...prev, [cardId]: next }));
    setErrorMsg(null);
  };

  const setCardReason = (cardId: string, value: string) => {
    if (locked || sending) return;
    setReasons((prev) => ({ ...prev, [cardId]: value }));
    setErrorMsg(null);
  };

  const handleReset = () => {
    if (locked || sending) return;
    setDecisions(buildInitialDecisions(payload.cards));
    setReasons({});
    setErrorMsg(null);
  };

  const handleSend = async (e: Event) => {
    e.preventDefault();
    if (locked || sending || nothingToSend) return;
    if (hasMissingReason) {
      setErrorMsg(
        `Add a rejection reason for ${summary.missingRejectReasonIds.join(', ')} before sending.`,
      );
      return;
    }
    setErrorMsg(null);
    setSending(true);
    try {
      const envelope = buildReviewEnvelope(payload.cards, decisions, reasons, note);
      await client.sendMessage(envelope);
      setSentReceipt(formatReviewReceipt(summary));
    } catch (err) {
      setErrorMsg(
        err instanceof Error
          ? err.message
          : 'Could not send your decisions to chat. Try again.',
      );
    } finally {
      setSending(false);
    }
  };

  const sendTooltip = !canSend
    ? 'Chat messaging is unavailable on this surface.'
    : hasMissingReason
      ? `Add a rejection reason for ${summary.missingRejectReasonIds.join(', ')}`
      : nothingToSend
        ? 'Choose a decision or add a note first'
        : 'Send your review decisions to chat';

  return (
    <div ref={rootRef} class="tabby-inline-plan tabby-inline-review">
      <header class="tabby-inline-head">
        <div class="tabby-inline-brand">
          <TabbyLogo filterId="tabby-review-halo" size={20} />
          <h1 class="tabby-inline-title">{payload.title}</h1>
        </div>
        {payload.total_matching > payload.cards.length && (
          <span class="tabby-review-cap">
            Showing {payload.cards.length} of {payload.total_matching}
          </span>
        )}
      </header>

      {payload.prompt && <p class="tabby-inline-prompt">{payload.prompt}</p>}

      <form class="tabby-inline-form" onSubmit={(e) => void handleSend(e)}>
        <div class="tabby-inline-toolbar">
          <span class="tabby-inline-sel-count">
            {summaryParts.length > 0
              ? summaryParts.join(' · ')
              : 'Pick Approve, Reject, Discuss, or Hold per card'}
          </span>

          <div class="tabby-inline-toolbar-right">
            {!locked && summary.totalDecided > 0 && (
              <button
                type="button"
                class="tabby-inline-link-btn"
                onClick={handleReset}
                disabled={sending}
              >
                Reset
              </button>
            )}
            {totalPages > 1 && (
              <div class="tabby-inline-pager" aria-label="Review pagination">
                <button
                  type="button"
                  class="tabby-inline-page-btn"
                  disabled={safePage === 0}
                  onClick={() => setPage(Math.max(0, safePage - 1))}
                >
                  Prev
                </button>
                <span class="tabby-inline-page-info">
                  {safePage + 1}/{totalPages}
                </span>
                <button
                  type="button"
                  class="tabby-inline-page-btn"
                  disabled={safePage >= totalPages - 1}
                  onClick={() => setPage(Math.min(totalPages - 1, safePage + 1))}
                >
                  Next
                </button>
              </div>
            )}
          </div>
        </div>

        {visibleCards.length === 0 ? (
          <div class="tabby-inline-empty">
            No cards are waiting on approval or escalation right now.
          </div>
        ) : (
          <ul class="tabby-inline-list" role="list">
            {visibleCards.map((card) => {
              const decision = decisions[card.id] ?? 'hold';
              const repoName = workspaceBasename(card.environment?.path);
              const cardTags = card.tags ?? [];
              const visibleTags = cardTags.slice(0, MAX_INLINE_TAGS);
              const extraTagCount = Math.max(0, cardTags.length - visibleTags.length);
              const mediaCount = card.media_count ?? 0;
              const reasonText = reasons[card.id] ?? '';
              const showMeta =
                Boolean(repoName) ||
                visibleTags.length > 0 ||
                mediaCount > 0 ||
                Boolean(card.diff_stat);
              const missingReason = decision === 'reject' && !reasonText.trim();

              return (
                <li
                  key={card.id}
                  class={`tabby-inline-row tabby-review-row is-${decision}`}
                >
                  <div class="tabby-inline-row-top">
                    <div class="tabby-inline-row-heading">
                      <span class="tabby-inline-card-id">{card.id}</span>
                      <span class="tabby-inline-card-title">{card.title}</span>
                      <span
                        class={`tabby-review-badge is-${card.attention_kind}`}
                      >
                        {attentionBadgeText(card)}
                      </span>
                    </div>

                    <div
                      class="tabby-review-seg"
                      role="group"
                      aria-label={`Decision for ${card.id}`}
                    >
                      {DECISION_OPTIONS.map((opt) => {
                        const active = decision === opt.id;
                        return (
                          <button
                            key={opt.id}
                            type="button"
                            aria-pressed={active}
                            disabled={locked || sending}
                            class={`tabby-review-seg-btn is-${opt.id}${active ? ' is-active' : ''}`}
                            onClick={() => setCardDecision(card.id, opt.id)}
                          >
                            {opt.label}
                          </button>
                        );
                      })}
                    </div>
                  </div>

                  {showMeta && (
                    <div class="tabby-review-meta">
                      {repoName && (
                        <span class="tabby-review-meta-item">
                          <IconFolder size={12} />
                          <span>{repoName}</span>
                        </span>
                      )}
                      {visibleTags.map((tag) =>
                        renderTagPill({
                          name: tag,
                          tagMap,
                          class: 'tabby-review-tag',
                        }),
                      )}
                      {extraTagCount > 0 && (
                        <span class="tabby-review-meta-more">+{extraTagCount}</span>
                      )}
                      {mediaCount > 0 && (
                        <span
                          class="tabby-review-meta-item"
                          data-kit-tooltip={`${mediaCount} attachment${mediaCount === 1 ? '' : 's'}`}
                        >
                          <IconPaperclip size={12} />
                          <span>{mediaCount}</span>
                        </span>
                      )}
                      {card.diff_stat && (
                        <span class="tabby-review-diffstat">{card.diff_stat}</span>
                      )}
                    </div>
                  )}

                  {card.summary && (
                    <p class="tabby-review-summary">{card.summary}</p>
                  )}

                  {decision === 'reject' && (
                    <div class="tabby-review-reason-row">
                      {locked ? (
                        <p class="tabby-review-reason-locked">
                          Reason: {reasonText.trim()}
                        </p>
                      ) : (
                        <input
                          type="text"
                          class={`kit-input tabby-review-reason-input${missingReason ? ' is-required' : ''}`}
                          placeholder="Reason for rejecting this card (required)..."
                          aria-label={`Rejection reason for ${card.id}`}
                          value={reasonText}
                          disabled={sending}
                          onInput={(e) =>
                            setCardReason(card.id, (e.target as HTMLInputElement).value)
                          }
                        />
                      )}
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
        )}

        {errorMsg && (
          <div class="kit-notice-banner kit-notice-banner-danger tabby-inline-notice" role="alert">
            <span class="kit-notice-banner-text">{errorMsg}</span>
          </div>
        )}

        {sentReceipt ? (
          <div class="tabby-inline-receipt" role="status">
            <IconCheck size={14} />
            <span>{sentReceipt}</span>
          </div>
        ) : (
          <div class="tabby-inline-controls">
            <input
              type="text"
              class="kit-input tabby-inline-note"
              placeholder="Optional overall note..."
              aria-label="Optional overall review note"
              value={note}
              disabled={sending}
              onInput={(e) => setNote((e.target as HTMLInputElement).value)}
            />
            <button
              type="submit"
              class="kit-btn kit-btn-primary tabby-inline-send"
              disabled={sending || nothingToSend || hasMissingReason || !canSend}
              data-kit-tooltip={sendTooltip}
            >
              {sending
                ? 'Sending...'
                : `Send decisions${summary.totalDecided > 0 ? ` (${summary.totalDecided})` : ''}`}
            </button>
          </div>
        )}
      </form>
    </div>
  );
}
