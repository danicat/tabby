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
import { IconCheck, IconClose, IconPlus, TabbyLogo } from '../icons';
import type { TabbyClient } from '../mcp';
import type { PlanBucket, PlanCard, PlanPayload } from '../types';

const PAGE_SIZE = 5;

interface NewDiscussDraft {
  id: string;
  title: string;
}

interface InlinePlannerProps {
  client: TabbyClient;
  payload: PlanPayload;
}

function initialBucketForCard(card: PlanCard, payload: PlanPayload): PlanBucket {
  if (card.column === payload.ready_column_id) return 'ready';
  return 'backlog';
}

function buildInitialBuckets(payload: PlanPayload): Record<string, PlanBucket> {
  const map: Record<string, PlanBucket> = {};
  for (const card of payload.cards) {
    map[card.id] = initialBucketForCard(card, payload);
  }
  for (const id of payload.recommended_discuss ?? []) {
    if (id in map) map[id] = 'discuss';
  }
  for (const id of payload.recommended_ready ?? []) {
    if (id in map) map[id] = 'ready';
  }
  return map;
}

function computeChanges(
  payload: PlanPayload,
  buckets: Record<string, PlanBucket>,
  newItems: NewDiscussDraft[],
) {
  const toReady: PlanCard[] = [];
  const toBacklog: PlanCard[] = [];
  const toDiscuss: PlanCard[] = [];

  for (const card of payload.cards) {
    const start = initialBucketForCard(card, payload);
    const curr = buckets[card.id] ?? start;
    if (curr === 'discuss') {
      toDiscuss.push(card);
    } else if (curr === 'ready' && card.column !== payload.ready_column_id) {
      toReady.push(card);
    } else if (curr === 'backlog' && card.column !== payload.backlog_column_id) {
      toBacklog.push(card);
    }
  }

  return {
    toReady,
    toBacklog,
    toDiscuss,
    newItems,
    totalActions: toReady.length + toBacklog.length + toDiscuss.length + newItems.length,
  };
}

function buildPlanEnvelope(
  payload: PlanPayload,
  buckets: Record<string, PlanBucket>,
  newItems: NewDiscussDraft[],
  note: string,
): string {
  const changes = computeChanges(payload, buckets, newItems);
  const readyLabel = payload.ready_column_label || 'Ready';
  const backlogLabel = payload.backlog_column_label || 'Backlog';

  const lines: string[] = ['[Tabby · Plan]'];
  if (changes.toReady.length > 0) {
    lines.push(`Move to ${readyLabel} (${payload.ready_column_id}) (${changes.toReady.length}):`);
    for (const c of changes.toReady) {
      lines.push(`- ${c.id}: ${c.title}`);
    }
  }
  if (changes.toBacklog.length > 0) {
    lines.push(`Move to ${backlogLabel} (${payload.backlog_column_id}) (${changes.toBacklog.length}):`);
    for (const c of changes.toBacklog) {
      lines.push(`- ${c.id}: ${c.title}`);
    }
  }
  if (changes.toDiscuss.length > 0) {
    lines.push(`Discuss / Refine (${changes.toDiscuss.length}):`);
    for (const c of changes.toDiscuss) {
      lines.push(`- ${c.id}: ${c.title}`);
    }
  }
  if (changes.newItems.length > 0) {
    lines.push(`New cards to discuss / refine (${changes.newItems.length}):`);
    for (const item of changes.newItems) {
      lines.push(`- ${item.title}`);
    }
  }
  const trimmedNote = note.trim();
  if (trimmedNote) {
    lines.push(`Note: ${trimmedNote}`);
  }
  return lines.join('\n');
}

export function InlinePlanner({ client, payload }: InlinePlannerProps): JSX.Element {
  const rootRef = useRef<HTMLDivElement>(null);
  const lastReportedHeightRef = useRef<number>(0);

  const backlogLabel = payload.backlog_column_label || 'Backlog';
  const readyLabel = payload.ready_column_label || 'Ready';

  const [buckets, setBuckets] = useState<Record<string, PlanBucket>>(() =>
    buildInitialBuckets(payload),
  );
  const [activeTab, setActiveTab] = useState<PlanBucket>('backlog');
  const [pages, setPages] = useState<Record<PlanBucket, number>>({
    backlog: 0,
    ready: 0,
    discuss: 0,
  });
  const [newTitle, setNewTitle] = useState('');
  const [newItems, setNewItems] = useState<NewDiscussDraft[]>([]);
  const [note, setNote] = useState('');
  const [sending, setSending] = useState(false);
  const [sentReceipt, setSentReceipt] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  useEffect(() => {
    setBuckets(buildInitialBuckets(payload));
    setActiveTab('backlog');
    setPages({ backlog: 0, ready: 0, discuss: 0 });
    setNewTitle('');
    setNewItems([]);
    setNote('');
    setSentReceipt(null);
    setErrorMsg(null);
  }, [payload]);

  const grouped = useMemo(() => {
    const res: Record<PlanBucket, PlanCard[]> = {
      backlog: [],
      ready: [],
      discuss: [],
    };
    for (const card of payload.cards) {
      const b = buckets[card.id] ?? initialBucketForCard(card, payload);
      res[b].push(card);
    }
    return res;
  }, [payload, buckets]);

  const changes = useMemo(
    () => computeChanges(payload, buckets, newItems),
    [payload, buckets, newItems],
  );

  const tabItems = grouped[activeTab];
  const totalDiscussCount = grouped.discuss.length + newItems.length;
  const totalItemsInTab = activeTab === 'discuss' ? totalDiscussCount : tabItems.length;
  const totalPages = Math.max(1, Math.ceil(totalItemsInTab / PAGE_SIZE));
  const safePage = Math.min(pages[activeTab] ?? 0, totalPages - 1);

  const visibleCards = useMemo(() => {
    const start = safePage * PAGE_SIZE;
    return tabItems.slice(start, start + PAGE_SIZE);
  }, [tabItems, safePage]);

  const visibleNewItems = useMemo(() => {
    if (activeTab !== 'discuss') return [];
    const pageStart = safePage * PAGE_SIZE;
    const pageEnd = pageStart + PAGE_SIZE;
    const newOffset = grouped.discuss.length;
    const sliceStart = Math.max(0, pageStart - newOffset);
    const sliceEnd = Math.max(0, pageEnd - newOffset);
    return newItems.slice(sliceStart, sliceEnd);
  }, [activeTab, safePage, grouped.discuss.length, newItems]);

  const locked = sentReceipt !== null;
  const canSend = client.canSendMessage();

  // Keep iframe tightly sized to outer shell without ratcheting upward on scrollHeight.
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
  }, [client, payload, activeTab, safePage, totalItemsInTab, sentReceipt, errorMsg]);

  const moveCard = (cardId: string, dest: PlanBucket) => {
    if (locked || sending) return;
    setBuckets((prev) => ({ ...prev, [cardId]: dest }));
  };

  const setActivePage = (nextPage: number) => {
    setPages((prev) => ({ ...prev, [activeTab]: nextPage }));
  };

  const handleAddNewIdea = () => {
    if (locked || sending) return;
    const trimmed = newTitle.trim();
    if (!trimmed) return;
    setNewItems((prev) => [
      ...prev,
      { id: `new-${Date.now()}-${prev.length}`, title: trimmed },
    ]);
    setNewTitle('');
    setActiveTab('discuss');
  };

  const handleRemoveNewIdea = (id: string) => {
    if (locked || sending) return;
    setNewItems((prev) => prev.filter((item) => item.id !== id));
  };

  const handleReset = () => {
    if (locked || sending) return;
    setBuckets(buildInitialBuckets(payload));
    setNewItems([]);
  };

  const handleSend = async (e: Event) => {
    e.preventDefault();
    if (locked || sending || (changes.totalActions === 0 && !note.trim())) return;
    setErrorMsg(null);
    setSending(true);
    try {
      const envelope = buildPlanEnvelope(payload, buckets, newItems, note);
      await client.sendMessage(envelope);
      const parts: string[] = [];
      if (changes.toReady.length > 0) parts.push(`${changes.toReady.length} -> ${readyLabel}`);
      if (changes.toBacklog.length > 0) parts.push(`${changes.toBacklog.length} -> ${backlogLabel}`);
      if (changes.toDiscuss.length > 0) parts.push(`${changes.toDiscuss.length} Discuss`);
      if (changes.newItems.length > 0) parts.push(`+${changes.newItems.length} New`);
      setSentReceipt(parts.length > 0 ? `Plan sent · ${parts.join(' · ')}` : 'Plan sent to chat');
    } catch (err) {
      setErrorMsg(
        err instanceof Error
          ? err.message
          : 'Could not send your plan to chat. Try again.',
      );
    } finally {
      setSending(false);
    }
  };

  const pendingSummary: string[] = [];
  if (changes.toReady.length > 0) pendingSummary.push(`${changes.toReady.length} -> ${readyLabel}`);
  if (changes.toBacklog.length > 0) pendingSummary.push(`${changes.toBacklog.length} -> ${backlogLabel}`);
  if (changes.toDiscuss.length > 0) pendingSummary.push(`${changes.toDiscuss.length} Discuss`);
  if (changes.newItems.length > 0) pendingSummary.push(`+${changes.newItems.length} New`);

  const tabs: { id: PlanBucket; label: string; count: number }[] = [
    { id: 'backlog', label: backlogLabel, count: grouped.backlog.length },
    { id: 'ready', label: readyLabel, count: grouped.ready.length },
    { id: 'discuss', label: 'Discuss', count: totalDiscussCount },
  ];

  return (
    <div ref={rootRef} class={`tabby-inline-plan${locked ? ' is-locked' : ''}`}>
      <header class="tabby-inline-head">
        <div class="tabby-inline-brand">
          <TabbyLogo filterId="tabby-inline-halo" size={20} />
          <h1 class="tabby-inline-title">{payload.title}</h1>
        </div>

        <nav class="tabby-inline-tabs" role="tablist" aria-label="Planning tabs">
          {tabs.map((tab) => {
            const selected = activeTab === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                role="tab"
                aria-selected={selected}
                class={`tabby-inline-tab is-${tab.id}${selected ? ' is-active' : ''}`}
                onClick={() => setActiveTab(tab.id)}
              >
                <span>{tab.label}</span>
                <span class="tabby-inline-tab-count">{tab.count}</span>
              </button>
            );
          })}
        </nav>
      </header>

      {payload.prompt && <p class="tabby-inline-prompt">{payload.prompt}</p>}

      <form class="tabby-inline-form" onSubmit={(e) => void handleSend(e)}>
        <div class="tabby-inline-toolbar">
          <span class="tabby-inline-sel-count">
            {pendingSummary.length > 0
              ? pendingSummary.join(' · ')
              : `Move cards between ${backlogLabel}, ${readyLabel}, and Discuss`}
          </span>

          <div class="tabby-inline-toolbar-right">
            {!locked && changes.totalActions > 0 && (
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
              <div class="tabby-inline-pager" aria-label="Card pagination">
                <button
                  type="button"
                  class="tabby-inline-page-btn"
                  disabled={safePage === 0}
                  onClick={() => setActivePage(Math.max(0, safePage - 1))}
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
                  onClick={() => setActivePage(Math.min(totalPages - 1, safePage + 1))}
                >
                  Next
                </button>
              </div>
            )}
          </div>
        </div>

        {/* Cards in the active tab */}
        {visibleCards.length === 0 && !(activeTab === 'discuss' && newItems.length > 0) ? (
          <div class="tabby-inline-empty">
            {activeTab === 'backlog' && `No cards left in ${backlogLabel}.`}
            {activeTab === 'ready' && `No cards staged in ${readyLabel} yet.`}
            {activeTab === 'discuss' && 'No cards marked for discussion yet. Move a card here or add a new idea below.'}
          </div>
        ) : (
          <ul class="tabby-inline-list" role="list">
            {visibleCards.map((card) => {
              const startBucket = initialBucketForCard(card, payload);
              const moved = activeTab !== startBucket;
              const isBlocked = (card.blocked_by?.length ?? 0) > 0;
              return (
                <li
                  key={card.id}
                  class={`tabby-inline-row${moved ? ` is-${activeTab}` : ''}`}
                >
                  <div class="tabby-inline-row-top">
                    <div class="tabby-inline-row-heading">
                      <span class="tabby-inline-card-id">{card.id}</span>
                      <span class="tabby-inline-card-title">{card.title}</span>
                      {moved && (
                        <span class="tabby-inline-moved-badge">
                          {activeTab === 'discuss' ? 'Discuss' : `-> ${activeTab === 'ready' ? readyLabel : backlogLabel}`}
                        </span>
                      )}
                      {isBlocked && (
                        <span
                          class="tabby-inline-blocked-badge"
                          data-kit-tooltip={`Waiting on ${card.blocked_by!.join(', ')}`}
                        >
                          Blocked
                        </span>
                      )}
                    </div>

                    {!locked && (
                      <div class="tabby-inline-row-actions">
                        {activeTab !== 'backlog' && (
                          <button
                            type="button"
                            class="tabby-inline-move-btn is-backlog"
                            disabled={sending}
                            data-kit-tooltip={`Move to ${backlogLabel}`}
                            onClick={() => moveCard(card.id, 'backlog')}
                          >
                            {backlogLabel}
                          </button>
                        )}
                        {activeTab !== 'ready' && (
                          <button
                            type="button"
                            class="tabby-inline-move-btn is-ready"
                            disabled={sending}
                            data-kit-tooltip={`Move to ${readyLabel}`}
                            onClick={() => moveCard(card.id, 'ready')}
                          >
                            {readyLabel}
                          </button>
                        )}
                        {activeTab !== 'discuss' && (
                          <button
                            type="button"
                            class="tabby-inline-move-btn is-discuss"
                            disabled={sending}
                            data-kit-tooltip="Move to Discuss for refinement"
                            onClick={() => moveCard(card.id, 'discuss')}
                          >
                            Discuss
                          </button>
                        )}
                      </div>
                    )}
                  </div>

                  {card.tldr && <p class="tabby-inline-tldr">{card.tldr}</p>}
                </li>
              );
            })}

            {/* New draft items live inside the Discuss tab */}
            {activeTab === 'discuss' &&
              visibleNewItems.map((item) => (
                <li key={item.id} class="tabby-inline-row is-discuss">
                  <div class="tabby-inline-row-top">
                    <div class="tabby-inline-row-heading">
                      <span class="tabby-inline-new-pill">New</span>
                      <span class="tabby-inline-card-title">{item.title}</span>
                    </div>
                    {!locked && (
                      <button
                        type="button"
                        class="tabby-inline-new-rm"
                        aria-label={`Remove ${item.title}`}
                        disabled={sending}
                        onClick={() => handleRemoveNewIdea(item.id)}
                      >
                        <IconClose size={13} />
                      </button>
                    )}
                  </div>
                </li>
              ))}
          </ul>
        )}

        {/* Quick add new idea (always enters Discuss for refinement/discussion) */}
        {!locked && (
          <div class="tabby-inline-add-bar">
            <input
              type="text"
              class="kit-input tabby-inline-add-input"
              placeholder="New idea not on the board (adds to Discuss)..."
              aria-label="New card idea to discuss"
              value={newTitle}
              disabled={sending}
              onInput={(e) => setNewTitle((e.target as HTMLInputElement).value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  handleAddNewIdea();
                }
              }}
            />
            <button
              type="button"
              class="kit-btn tabby-inline-add-btn"
              disabled={sending || !newTitle.trim()}
              onClick={handleAddNewIdea}
            >
              <IconPlus size={13} />
              <span>Add to Discuss</span>
            </button>
          </div>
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
              placeholder="Optional note for the agent..."
              aria-label="Optional planning note"
              value={note}
              disabled={sending}
              onInput={(e) => setNote((e.target as HTMLInputElement).value)}
            />
            <button
              type="submit"
              class="kit-btn kit-btn-primary tabby-inline-send"
              disabled={sending || (changes.totalActions === 0 && !note.trim()) || !canSend}
              data-kit-tooltip={
                !canSend
                  ? 'Chat messaging is unavailable on this surface.'
                  : changes.totalActions === 0 && !note.trim()
                    ? 'Move a card or add an idea first'
                    : 'Send your planning changes to chat'
              }
            >
              {sending
                ? 'Sending...'
                : `Send Plan${changes.totalActions > 0 ? ` (${changes.totalActions})` : ''}`}
            </button>
          </div>
        )}
      </form>
    </div>
  );
}
