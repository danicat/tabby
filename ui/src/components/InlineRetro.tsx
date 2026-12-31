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
import { useMemo, useRef, useState } from 'preact/hooks';
import { useInlineHeight } from '../hooks/useInlineHeight';
import { IconCheck, TabbyLogo } from '../icons';
import type { TabbyClient } from '../mcp';
import {
  buildRetroEnvelope,
  buildRetroReceipt,
  groupRetroDecisions,
  signalBadges,
} from '../retro';
import type { RetroDecision, RetroPayload, RetroTab } from '../types';

const PAGE_SIZE = 5;

const DECISION_OPTIONS: { value: RetroDecision; label: string }[] = [
  { value: 'apply', label: 'Apply' },
  { value: 'discuss', label: 'Discuss' },
  { value: 'skip', label: 'Skip' },
];

interface InlineRetroProps {
  client: TabbyClient;
  payload: RetroPayload;
}

export function InlineRetro({ client, payload }: InlineRetroProps): JSX.Element {
  const rootRef = useRef<HTMLDivElement>(null);

  const [activeTab, setActiveTab] = useState<RetroTab>(() =>
    payload.proposals.length > 0 ? 'proposals' : 'signals',
  );
  const [pages, setPages] = useState<Record<RetroTab, number>>({
    signals: 0,
    proposals: 0,
  });
  const [decisions, setDecisions] = useState<Record<string, RetroDecision | undefined>>({});
  const [note, setNote] = useState('');
  const [sending, setSending] = useState(false);
  const [sentReceipt, setSentReceipt] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const grouped = useMemo(
    () => groupRetroDecisions(payload.proposals, decisions),
    [payload.proposals, decisions],
  );

  const totalItemsInTab =
    activeTab === 'signals' ? payload.signals.length : payload.proposals.length;
  const totalPages = Math.max(1, Math.ceil(totalItemsInTab / PAGE_SIZE));
  const safePage = Math.min(pages[activeTab] ?? 0, totalPages - 1);

  const visibleSignals = useMemo(() => {
    const start = safePage * PAGE_SIZE;
    return payload.signals.slice(start, start + PAGE_SIZE);
  }, [payload.signals, safePage]);

  const visibleProposals = useMemo(() => {
    const start = safePage * PAGE_SIZE;
    return payload.proposals.slice(start, start + PAGE_SIZE);
  }, [payload.proposals, safePage]);

  const locked = sentReceipt !== null;
  const canSend = client.canSendMessage();
  const hasPayloadToSend = grouped.decidedCount > 0 || note.trim().length > 0;

  useInlineHeight(rootRef, client, [
    payload,
    activeTab,
    safePage,
    totalItemsInTab,
    sentReceipt,
    errorMsg,
  ]);

  const setActivePage = (nextPage: number) => {
    setPages((prev) => ({ ...prev, [activeTab]: nextPage }));
  };

  const handleToggleDecision = (proposalId: string, next: RetroDecision) => {
    if (locked || sending) return;
    setDecisions((prev) => ({
      ...prev,
      [proposalId]: prev[proposalId] === next ? undefined : next,
    }));
  };

  const handleReset = () => {
    if (locked || sending) return;
    setDecisions({});
  };

  const handleSend = async (e: Event) => {
    e.preventDefault();
    if (locked || sending || !hasPayloadToSend) return;
    setErrorMsg(null);
    setSending(true);
    try {
      const envelope = buildRetroEnvelope(payload.proposals, decisions, note);
      await client.sendMessage(envelope);
      setSentReceipt(buildRetroReceipt(payload.proposals, decisions));
    } catch (err) {
      setErrorMsg(
        err instanceof Error
          ? err.message
          : 'Could not send your retro decisions to chat. Try again.',
      );
    } finally {
      setSending(false);
    }
  };

  const tabs: { id: RetroTab; label: string; count: number }[] = [
    { id: 'signals', label: 'Signals', count: payload.signals.length },
    { id: 'proposals', label: 'Proposals', count: payload.proposals.length },
  ];

  const signalToolbarCopy =
    payload.stats.signal_cards === 0
      ? `Scanned ${payload.stats.scanned_cards} cards · No friction signals found`
      : `Scanned ${payload.stats.scanned_cards} cards · ${payload.stats.bounced_cards} bounced · ${payload.stats.escalated_cards} escalated · ${payload.stats.zero_media_qa_cards} 0-media QA`;

  const proposalToolbarCopy =
    grouped.decidedCount > 0
      ? `${grouped.apply.length} Apply · ${grouped.discuss.length} Discuss · ${grouped.skip.length} Skip (${grouped.decidedCount}/${payload.proposals.length})`
      : 'Choose Apply, Discuss, or Skip for each proposal';

  return (
    <div ref={rootRef} class="tabby-inline-plan tabby-inline-retro">
      <header class="tabby-inline-head">
        <div class="tabby-inline-brand">
          <TabbyLogo filterId="tabby-inline-retro-halo" size={20} />
          <h1 class="tabby-inline-title">{payload.title}</h1>
        </div>

        <nav class="tabby-inline-tabs" role="tablist" aria-label="Retrospective tabs">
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
            {activeTab === 'signals' ? signalToolbarCopy : proposalToolbarCopy}
          </span>

          <div class="tabby-inline-toolbar-right">
            {activeTab === 'proposals' && !locked && grouped.decidedCount > 0 && (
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
              <div class="tabby-inline-pager" aria-label="Retro pagination">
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

        {activeTab === 'signals' ? (
          visibleSignals.length === 0 ? (
            <div class="tabby-inline-empty">
              No bounces, escalations, environment errors, or zero-media QA passes detected in the scanned cards.
            </div>
          ) : (
            <ul class="tabby-inline-list" role="list">
              {visibleSignals.map((sig) => {
                const badges = signalBadges(sig);
                return (
                  <li key={sig.card_id} class="tabby-inline-row">
                    <div class="tabby-inline-row-top">
                      <div class="tabby-inline-row-heading">
                        <span class="tabby-inline-card-id">{sig.card_id}</span>
                        <span class="tabby-inline-card-title">{sig.title}</span>
                        <span class="tabby-inline-moved-badge">
                          {sig.archived ? 'Archived' : sig.column_label || sig.column}
                        </span>
                      </div>
                      <div class="tabby-inline-signal-badges">
                        {badges.map((b) => (
                          <span
                            key={b.label}
                            class={`tabby-inline-signal-badge is-${b.tone}`}
                          >
                            {b.label}
                          </span>
                        ))}
                      </div>
                    </div>
                    {sig.summary && <p class="tabby-inline-tldr">{sig.summary}</p>}
                  </li>
                );
              })}
            </ul>
          )
        ) : visibleProposals.length === 0 ? (
          <div class="tabby-inline-empty">
            No retro proposals were supplied yet. Review the Signals tab or add an overall note below.
          </div>
        ) : (
          <ul class="tabby-inline-list" role="list">
            {visibleProposals.map((proposal) => {
              const chosen = decisions[proposal.id];
              return (
                <li
                  key={proposal.id}
                  class={`tabby-inline-row${chosen ? ` is-retro-${chosen}` : ''}`}
                >
                  <div class="tabby-inline-row-top">
                    <div class="tabby-inline-row-heading">
                      <span class="tabby-inline-card-id">{proposal.id}</span>
                      <span class="tabby-inline-card-title">{proposal.title}</span>
                      {proposal.target && (
                        <span class="tabby-inline-moved-badge">{proposal.target}</span>
                      )}
                    </div>

                    <div
                      class="tabby-inline-seg"
                      role="radiogroup"
                      aria-label={`Decision for ${proposal.id}`}
                    >
                      {DECISION_OPTIONS.map((opt) => {
                        const selected = chosen === opt.value;
                        return (
                          <button
                            key={opt.value}
                            type="button"
                            role="radio"
                            aria-checked={selected}
                            disabled={locked || sending}
                            class={`tabby-inline-seg-btn is-${opt.value}${selected ? ' is-selected' : ''}`}
                            onClick={() => handleToggleDecision(proposal.id, opt.value)}
                          >
                            {opt.label}
                          </button>
                        );
                      })}
                    </div>
                  </div>

                  {(proposal.summary || (proposal.evidence_card_ids?.length ?? 0) > 0) && (
                    <div class="tabby-inline-proposal-meta">
                      {proposal.summary && <p class="tabby-inline-tldr">{proposal.summary}</p>}
                      {proposal.evidence_card_ids && proposal.evidence_card_ids.length > 0 && (
                        <div class="tabby-inline-evidence" aria-label="Evidence cards">
                          {proposal.evidence_card_ids.map((cid) => (
                            <span key={cid} class="tabby-inline-evidence-chip">
                              {cid}
                            </span>
                          ))}
                        </div>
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
              placeholder="Optional overall note for the agent..."
              aria-label="Optional overall retrospective note"
              value={note}
              disabled={sending}
              onInput={(e) => setNote((e.target as HTMLInputElement).value)}
            />
            <button
              type="submit"
              class="kit-btn kit-btn-primary tabby-inline-send"
              disabled={sending || !hasPayloadToSend || !canSend}
              data-kit-tooltip={
                !canSend
                  ? 'Chat messaging is unavailable on this surface.'
                  : !hasPayloadToSend
                    ? 'Select at least one proposal decision or enter a note'
                    : 'Send your retro decisions to chat'
              }
            >
              {sending
                ? 'Sending...'
                : `Send retro decisions${grouped.decidedCount > 0 ? ` (${grouped.decidedCount})` : ''}`}
            </button>
          </div>
        )}
      </form>
    </div>
  );
}
