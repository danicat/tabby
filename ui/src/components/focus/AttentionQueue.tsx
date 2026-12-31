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
import { useState } from 'preact/hooks';
import {
  IconAlert,
  IconCheck,
  IconClose,
  IconPaperclip,
  IconPlay,
  IconRefresh,
  IconRestore,
} from '../../icons';
import { renderMarkdown } from '../../markdown';
import type { AttentionItem, CardSummary, ColumnState } from '../../types';

interface AttentionQueueProps {
  attention: AttentionItem[];
  cardById: Map<string, CardSummary>;
  busyKey: string | null;
  onAction: (key: string, fn: () => Promise<void>) => Promise<void>;
  onSelectCard: (cardId: string) => void;
  onApproveCard: (card: CardSummary) => Promise<void>;
  onRejectCard: (card: CardSummary, reason: string) => Promise<void>;
  onRetryCard: (cardId: string, targetColumnId?: string) => Promise<void>;
  onSetColumnState: (columnId: string, state: ColumnState) => void;
}

function kindLabel(kind: AttentionItem['kind']): string {
  switch (kind) {
    case 'approval':
      return 'Approval';
    case 'escalated':
      return 'Escalated';
    case 'paused_column':
      return 'Paused column';
  }
}

function isLongDetail(text: string): boolean {
  if (text.length > 260) return true;
  return text.split('\n').filter((l) => l.trim().length > 0).length > 3;
}

export function AttentionQueue({
  attention,
  cardById,
  busyKey,
  onAction,
  onSelectCard,
  onApproveCard,
  onRejectCard,
  onRetryCard,
  onSetColumnState,
}: AttentionQueueProps): JSX.Element {
  const [rejectingKey, setRejectingKey] = useState<string | null>(null);
  const [rejectReason, setRejectReason] = useState('');
  const [expandedKeys, setExpandedKeys] = useState<Set<string>>(new Set());

  const toggleExpanded = (key: string) => {
    setExpandedKeys((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  return (
    <section class="tabby-attention-section" aria-label="Needs your attention">
      <div class="tabby-section-head">
        <h2 class="tabby-section-title">Needs Your Attention</h2>
        <span class="tabby-section-subtitle">
          {attention.length === 0
            ? 'All clear'
            : `${attention.length} ${attention.length === 1 ? 'item needs' : 'items need'} your decision`}
        </span>
      </div>

      {attention.length === 0 ? (
        <div class="tabby-attention-clear">
          <span class="tabby-attention-clear-icon" aria-hidden="true">
            <IconCheck size={14} />
          </span>
          <span>All clear. No approvals, escalations, or paused stages need action right now.</span>
        </div>
      ) : (
        <div class="tabby-attention-list">
          {attention.map((item, idx) => {
            const itemKey = `${item.kind}:${item.card_id ?? item.column_id ?? idx}`;
            const card = item.card_id ? cardById.get(item.card_id) : undefined;
            const isBusy = busyKey === itemKey;
            const isRejecting = rejectingKey === itemKey;
            const mediaCount = card?.media_count ?? 0;
            const longNote = Boolean(item.detail && isLongDetail(item.detail));
            const isExpanded = expandedKeys.has(itemKey);

            return (
              <div key={itemKey} data-attn-kind={item.kind} class="tabby-attention-card">
                <div class="tabby-attention-main">
                  <div class="tabby-attention-meta">
                    <span class={`tabby-attn-badge tabby-attn-${item.kind}`}>
                      <IconAlert size={11} />
                      <span>{kindLabel(item.kind)}</span>
                    </span>
                    {item.card_id && (
                      <button
                        type="button"
                        class="tabby-link-btn tabby-card-id"
                        onClick={() => onSelectCard(item.card_id!)}
                      >
                        {item.card_id}
                      </button>
                    )}
                    {mediaCount > 0 && item.card_id && (
                      <button
                        type="button"
                        class="tabby-proof-pill"
                        data-kit-tooltip="Open card to preview attachments"
                        onClick={() => onSelectCard(item.card_id!)}
                      >
                        <IconPaperclip size={12} />
                        <span>{mediaCount} {mediaCount === 1 ? 'attachment' : 'attachments'}</span>
                      </button>
                    )}
                    {item.diff_stat && (
                      <span class="tabby-attn-diff-pill">{item.diff_stat}</span>
                    )}
                  </div>
                  <h3 class="tabby-attention-title">{item.title}</h3>
                  {item.detail && (
                    <div class="tabby-attention-detail-wrap">
                      <div
                        class={`md tabby-attention-detail${longNote && !isExpanded ? ' is-clamped' : ''}`}
                        dangerouslySetInnerHTML={{ __html: renderMarkdown(item.detail) }}
                      />
                      {longNote && (
                        <button
                          type="button"
                          class="tabby-link-btn tabby-attention-toggle"
                          onClick={() => toggleExpanded(itemKey)}
                        >
                          {isExpanded ? 'Show less' : 'Show more'}
                        </button>
                      )}
                    </div>
                  )}
                </div>

                <div class="tabby-attention-actions">
                  {item.kind === 'approval' && card && (
                    <>
                      <button
                        type="button"
                        class="kit-btn kit-btn-primary tabby-sm-btn"
                        disabled={isBusy}
                        data-kit-tooltip="Approve and move to the next column"
                        onClick={() => void onAction(itemKey, () => onApproveCard(card))}
                      >
                        <IconCheck size={14} />
                        <span>Approve</span>
                      </button>
                      <button
                        type="button"
                        class="kit-btn tabby-sm-btn"
                        disabled={isBusy}
                        data-kit-tooltip="Send back with feedback"
                        onClick={() => {
                          if (isRejecting) {
                            setRejectingKey(null);
                            setRejectReason('');
                          } else {
                            setRejectingKey(itemKey);
                            setRejectReason('');
                          }
                        }}
                      >
                        <IconClose size={14} />
                        <span>Reject</span>
                      </button>
                    </>
                  )}

                  {item.kind === 'escalated' && item.card_id && (
                    item.retry_to_column_id ? (
                      <>
                        <button
                          type="button"
                          class="kit-btn kit-btn-primary tabby-sm-btn"
                          disabled={isBusy}
                          data-kit-tooltip={`Reset retries and send back to ${item.retry_to_column_label || item.retry_to_column_id}`}
                          onClick={() =>
                            void onAction(itemKey, () => onRetryCard(item.card_id!))
                          }
                        >
                          <IconRestore size={14} />
                          <span>Send back to {item.retry_to_column_label || item.retry_to_column_id}</span>
                        </button>
                        <button
                          type="button"
                          class="kit-btn tabby-sm-btn"
                          disabled={isBusy}
                          data-kit-tooltip="Reset retries and run this stage again"
                          onClick={() =>
                            void onAction(itemKey, () => onRetryCard(item.card_id!, item.column_id))
                          }
                        >
                          <IconRefresh size={14} />
                          <span>Retry here</span>
                        </button>
                      </>
                    ) : (
                      <button
                        type="button"
                        class="kit-btn kit-btn-primary tabby-sm-btn"
                        disabled={isBusy}
                        data-kit-tooltip="Reset retry count and run stage again"
                        onClick={() =>
                          void onAction(itemKey, () => onRetryCard(item.card_id!))
                        }
                      >
                        <IconRefresh size={14} />
                        <span>Retry</span>
                      </button>
                    )
                  )}

                  {item.kind === 'paused_column' && item.column_id && (
                    <button
                      type="button"
                      class="kit-btn kit-btn-primary tabby-sm-btn"
                      disabled={isBusy}
                      data-kit-tooltip="Resume automatic runs in this column"
                      onClick={() => onSetColumnState(item.column_id!, 'play')}
                    >
                      <IconPlay size={13} />
                      <span>Resume</span>
                    </button>
                  )}

                  {item.card_id && (
                    <button
                      type="button"
                      class="kit-btn kit-btn-ghost tabby-sm-btn"
                      onClick={() => onSelectCard(item.card_id!)}
                    >
                      Open
                    </button>
                  )}
                </div>

                {isRejecting && card && (
                  <form
                    class="tabby-inline-reject"
                    onSubmit={(e) => {
                      e.preventDefault();
                      const reason = rejectReason.trim();
                      if (!reason) return;
                      void onAction(itemKey, async () => {
                        await onRejectCard(card, reason);
                        setRejectingKey(null);
                        setRejectReason('');
                      });
                    }}
                  >
                    <input
                      type="text"
                      class="kit-input"
                      placeholder="Why is this card being sent back?"
                      value={rejectReason}
                      required
                      disabled={isBusy}
                      onInput={(e) => setRejectReason((e.target as HTMLInputElement).value)}
                    />
                    <button
                      type="submit"
                      class="kit-btn kit-btn-danger tabby-sm-btn"
                      disabled={isBusy || !rejectReason.trim()}
                    >
                      Send Back
                    </button>
                    <button
                      type="button"
                      class="kit-btn kit-btn-ghost tabby-sm-btn"
                      disabled={isBusy}
                      onClick={() => {
                        setRejectingKey(null);
                        setRejectReason('');
                      }}
                    >
                      Cancel
                    </button>
                  </form>
                )}
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}
