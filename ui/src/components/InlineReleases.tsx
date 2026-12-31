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
import { IconCheck, TabbyLogo } from '../icons';
import type { TabbyClient } from '../mcp';
import {
  buildReleaseEnvelope,
  computeReleaseSummary,
  defaultReleaseTab,
} from '../releases';
import type {
  PendingReleaseAction,
  ReleasesPayload,
  ReleaseTab,
} from '../types';

const PAGE_SIZE = 5;

const PENDING_ACTIONS: { id: PendingReleaseAction; label: string }[] = [
  { id: 'patch', label: 'Patch' },
  { id: 'minor', label: 'Minor' },
  { id: 'discuss', label: 'Discuss' },
  { id: 'hold', label: 'Hold' },
];

interface InlineReleasesProps {
  client: TabbyClient;
  payload: ReleasesPayload;
}

export function InlineReleases({ client, payload }: InlineReleasesProps): JSX.Element {
  const rootRef = useRef<HTMLDivElement>(null);
  const lastReportedHeightRef = useRef<number>(0);

  const [activeTab, setActiveTab] = useState<ReleaseTab>(() => defaultReleaseTab(payload));
  const [pages, setPages] = useState<Record<ReleaseTab, number>>({
    pending: 0,
    in_progress: 0,
    released: 0,
  });
  const [pendingActions, setPendingActions] = useState<Record<string, PendingReleaseAction>>({});
  const [discussCards, setDiscussCards] = useState<Record<string, boolean>>({});
  const [note, setNote] = useState('');
  const [sending, setSending] = useState(false);
  const [sentReceipt, setSentReceipt] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  useEffect(() => {
    setActiveTab(defaultReleaseTab(payload));
    setPages({ pending: 0, in_progress: 0, released: 0 });
    setPendingActions({});
    setDiscussCards({});
    setNote('');
    setSentReceipt(null);
    setErrorMsg(null);
  }, [payload]);

  const summary = useMemo(
    () => computeReleaseSummary(payload, pendingActions, discussCards),
    [payload, pendingActions, discussCards],
  );

  const totalItemsInTab =
    activeTab === 'pending'
      ? payload.pending.length
      : activeTab === 'in_progress'
        ? payload.in_progress.length
        : payload.released.length;

  const totalPages = Math.max(1, Math.ceil(totalItemsInTab / PAGE_SIZE));
  const safePage = Math.min(pages[activeTab] ?? 0, totalPages - 1);

  const visiblePending = useMemo(() => {
    const start = safePage * PAGE_SIZE;
    return payload.pending.slice(start, start + PAGE_SIZE);
  }, [payload.pending, safePage]);

  const visibleInProgress = useMemo(() => {
    const start = safePage * PAGE_SIZE;
    return payload.in_progress.slice(start, start + PAGE_SIZE);
  }, [payload.in_progress, safePage]);

  const visibleReleased = useMemo(() => {
    const start = safePage * PAGE_SIZE;
    return payload.released.slice(start, start + PAGE_SIZE);
  }, [payload.released, safePage]);

  const locked = sentReceipt !== null;
  const canSend = client.canSendMessage();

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
  }, [client, payload, activeTab, safePage, totalItemsInTab, sentReceipt, errorMsg]);

  const setActivePage = (nextPage: number) => {
    setPages((prev) => ({ ...prev, [activeTab]: nextPage }));
  };

  const togglePendingAction = (repoPath: string, action: PendingReleaseAction) => {
    if (locked || sending) return;
    setPendingActions((prev) => {
      const next = { ...prev };
      if (next[repoPath] === action) {
        delete next[repoPath];
      } else {
        next[repoPath] = action;
      }
      return next;
    });
  };

  const toggleDiscussCard = (cardId: string) => {
    if (locked || sending) return;
    setDiscussCards((prev) => {
      const next = { ...prev };
      if (next[cardId]) {
        delete next[cardId];
      } else {
        next[cardId] = true;
      }
      return next;
    });
  };

  const handleReset = () => {
    if (locked || sending) return;
    setPendingActions({});
    setDiscussCards({});
  };

  const handleSend = async (e: Event) => {
    e.preventDefault();
    if (locked || sending || (summary.totalActions === 0 && !note.trim())) return;
    setErrorMsg(null);
    setSending(true);
    try {
      const envelope = buildReleaseEnvelope(payload, pendingActions, discussCards, note);
      await client.sendMessage(envelope);
      setSentReceipt(
        summary.parts.length > 0
          ? `Release plan sent · ${summary.parts.join(' · ')}`
          : 'Release plan sent to chat',
      );
    } catch (err) {
      setErrorMsg(
        err instanceof Error
          ? err.message
          : 'Could not send your release plan to chat. Try again.',
      );
    } finally {
      setSending(false);
    }
  };

  const tabs: { id: ReleaseTab; label: string; count: number }[] = [
    { id: 'pending', label: 'Pending', count: payload.pending.length },
    { id: 'in_progress', label: 'In Progress', count: payload.in_progress.length },
    { id: 'released', label: 'Released', count: payload.released.length },
  ];

  return (
    <div ref={rootRef} class="tabby-inline-plan tabby-inline-releases">
      <header class="tabby-inline-head">
        <div class="tabby-inline-brand">
          <TabbyLogo filterId="tabby-releases-halo" size={20} />
          <h1 class="tabby-inline-title">{payload.title}</h1>
        </div>

        <nav class="tabby-inline-tabs" role="tablist" aria-label="Release tabs">
          {tabs.map((tab) => {
            const selected = activeTab === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                role="tab"
                aria-selected={selected}
                class={`tabby-inline-tab${selected ? ' is-active' : ''}`}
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
            {summary.parts.length > 0
              ? summary.parts.join(' · ')
              : 'Pick Patch, Minor, Discuss, or Hold on pending repos'}
          </span>

          <div class="tabby-inline-toolbar-right">
            {!locked && summary.totalActions > 0 && (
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
              <div class="tabby-inline-pager" aria-label="Release pagination">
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

        {/* Pending tab */}
        {activeTab === 'pending' &&
          (visiblePending.length === 0 ? (
            <div class="tabby-inline-empty">
              All discovered workspaces are up to date with their latest tags.
            </div>
          ) : (
            <ul class="tabby-inline-list" role="list">
              {visiblePending.map((repo) => {
                const chosen = pendingActions[repo.path];
                const rowTone =
                  chosen === 'patch' || chosen === 'minor'
                    ? ' is-ready'
                    : chosen === 'discuss'
                      ? ' is-discuss'
                      : chosen === 'hold'
                        ? ' is-hold'
                        : '';
                const highlights = (repo.highlights ?? []).slice(0, 2);
                const commitLabel = `${repo.ahead_count} ${repo.ahead_count === 1 ? 'commit' : 'commits'}`;
                const suggestLabel = repo.suggested_bump
                  ? `Suggest ${repo.suggested_bump}${repo.suggested_version ? ` -> ${repo.suggested_version}` : ''}`
                  : '';

                return (
                  <li key={repo.path} class={`tabby-inline-row${rowTone}`}>
                    <div class="tabby-inline-row-top">
                      <div class="tabby-inline-row-heading tabby-rel-heading">
                        <span class="tabby-inline-card-title">{repo.name}</span>
                        <span class={`tabby-rel-tag${repo.untagged ? ' is-untagged' : ''}`}>
                          {repo.untagged ? 'Untagged' : repo.latest_tag}
                        </span>
                        <span class="tabby-rel-meta">{commitLabel}</span>
                        <span
                          class={`tabby-rel-tree${repo.dirty_count > 0 ? ' is-dirty' : ' is-clean'}`}
                        >
                          {repo.dirty_count > 0 ? `Dirty (${repo.dirty_count})` : 'Clean'}
                        </span>
                      </div>

                      {!locked ? (
                        <div class="tabby-inline-row-actions" role="group" aria-label={`Release action for ${repo.name}`}>
                          {PENDING_ACTIONS.map((act) => {
                            const isSelected = chosen === act.id;
                            const isSuggested = !chosen && repo.suggested_bump === act.id;
                            return (
                              <button
                                key={act.id}
                                type="button"
                                aria-pressed={isSelected}
                                disabled={sending}
                                class={`tabby-rel-act-btn is-${act.id}${isSelected ? ' is-selected' : ''}${isSuggested ? ' is-suggested' : ''}`}
                                onClick={() => togglePendingAction(repo.path, act.id)}
                              >
                                {act.label}
                              </button>
                            );
                          })}
                        </div>
                      ) : (
                        chosen && (
                          <span class={`tabby-rel-chosen is-${chosen}`}>
                            {chosen === 'patch'
                              ? 'Patch'
                              : chosen === 'minor'
                                ? 'Minor'
                                : chosen === 'discuss'
                                  ? 'Discuss'
                                  : 'Hold'}
                          </span>
                        )
                      )}
                    </div>

                    {(suggestLabel || highlights.length > 0) && (
                      <div class="tabby-rel-sub">
                        {suggestLabel && <span class="tabby-rel-suggest">{suggestLabel}</span>}
                        {highlights.map((line, idx) => (
                          <p key={idx} class="tabby-rel-highlight">
                            {line}
                          </p>
                        ))}
                      </div>
                    )}
                  </li>
                );
              })}
            </ul>
          ))}

        {/* In Progress tab */}
        {activeTab === 'in_progress' &&
          (visibleInProgress.length === 0 ? (
            <div class="tabby-inline-empty">No active release cards on the board.</div>
          ) : (
            <ul class="tabby-inline-list" role="list">
              {visibleInProgress.map((card) => {
                const flagged = Boolean(discussCards[card.card_id]);
                const isBlocked = (card.blocked_by?.length ?? 0) > 0;
                return (
                  <li
                    key={card.card_id}
                    class={`tabby-inline-row${flagged ? ' is-discuss' : ''}`}
                  >
                    <div class="tabby-inline-row-top">
                      <div class="tabby-inline-row-heading tabby-rel-heading">
                        <span class="tabby-inline-card-id">{card.card_id}</span>
                        <span class="tabby-inline-card-title">{card.title}</span>
                        {card.target_version && (
                          <span class="tabby-rel-tag">{card.target_version}</span>
                        )}
                        <span class="tabby-rel-col-pill">{card.column_label}</span>
                        {isBlocked && (
                          <span
                            class="tabby-inline-blocked-badge"
                            data-kit-tooltip={`Waiting on ${card.blocked_by!.join(', ')}`}
                          >
                            Blocked
                          </span>
                        )}
                      </div>

                      {!locked ? (
                        <div class="tabby-inline-row-actions">
                          <button
                            type="button"
                            aria-pressed={flagged}
                            disabled={sending}
                            class={`tabby-rel-act-btn is-discuss${flagged ? ' is-selected' : ''}`}
                            onClick={() => toggleDiscussCard(card.card_id)}
                          >
                            Discuss
                          </button>
                        </div>
                      ) : (
                        flagged && <span class="tabby-rel-chosen is-discuss">Discuss</span>
                      )}
                    </div>
                  </li>
                );
              })}
            </ul>
          ))}

        {/* Released tab */}
        {activeTab === 'released' &&
          (visibleReleased.length === 0 ? (
            <div class="tabby-inline-empty">No tagged workspaces are currently at HEAD.</div>
          ) : (
            <ul class="tabby-inline-list" role="list">
              {visibleReleased.map((repo) => (
                <li key={repo.path} class="tabby-inline-row">
                  <div class="tabby-inline-row-top">
                    <div class="tabby-inline-row-heading tabby-rel-heading">
                      <span class="tabby-inline-card-title">{repo.name}</span>
                      <span class="tabby-rel-tag">{repo.latest_tag}</span>
                      {repo.released_at && (
                        <span class="tabby-rel-meta">{repo.released_at}</span>
                      )}
                    </div>
                    <span
                      class={`tabby-rel-tree${repo.dirty_count > 0 ? ' is-dirty' : ' is-clean'}`}
                    >
                      {repo.dirty_count > 0 ? `Dirty (${repo.dirty_count})` : 'Clean'}
                    </span>
                  </div>
                </li>
              ))}
            </ul>
          ))}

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
              aria-label="Optional release note"
              value={note}
              disabled={sending}
              onInput={(e) => setNote((e.target as HTMLInputElement).value)}
            />
            <button
              type="submit"
              class="kit-btn kit-btn-primary tabby-inline-send"
              disabled={sending || (summary.totalActions === 0 && !note.trim()) || !canSend}
              data-kit-tooltip={
                !canSend
                  ? 'Chat messaging is unavailable on this surface.'
                  : summary.totalActions === 0 && !note.trim()
                    ? 'Select a repo action or add a note first'
                    : 'Send your release plan to chat'
              }
            >
              {sending
                ? 'Sending...'
                : `Send release plan${summary.totalActions > 0 ? ` (${summary.totalActions})` : ''}`}
            </button>
          </div>
        )}
      </form>
    </div>
  );
}
