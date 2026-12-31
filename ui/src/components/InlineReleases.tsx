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
  buildWorkbenchEnvelope,
  computeReleaseSummary,
  computeWorkbenchSummary,
  defaultReleaseTab,
  initWorkbenchSelections,
  inProgressActionLabel,
  isWorkbenchPayload,
  resolveCardStage,
  resolveWorkbenchTargetVersion,
  workbenchActionLabel,
  type WorkbenchSelection,
} from '../releases';
import type {
  InProgressRelease,
  InProgressReleaseAction,
  PendingReleaseAction,
  ReleasesPayload,
  ReleaseTab,
  ReleaseWorkbenchItem,
  WorkbenchReleaseAction,
} from '../types';

const PAGE_SIZE = 5;

const PENDING_ACTIONS: { id: PendingReleaseAction; label: string }[] = [
  { id: 'patch', label: 'Patch' },
  { id: 'minor', label: 'Minor' },
  { id: 'major', label: 'Major' },
  { id: 'inspect', label: 'Inspect' },
  { id: 'discuss', label: 'Discuss' },
  { id: 'hold', label: 'Hold' },
  { id: 'hide', label: 'Hide' },
];

interface InlineReleasesProps {
  client: TabbyClient;
  payload: ReleasesPayload;
}

function getInProgressActions(card: InProgressRelease): { id: InProgressReleaseAction; label: string }[] {
  const stage = resolveCardStage(card);
  switch (stage) {
    case 'approval':
      return [
        { id: 'ship', label: 'Ship (Deploy)' },
        { id: 'rework', label: 'Rework' },
        { id: 'inspect', label: 'Inspect' },
        { id: 'discuss', label: 'Discuss' },
        { id: 'hold', label: 'Hold' },
      ];
    case 'ready':
      return [
        { id: 'start', label: 'Start' },
        { id: 'cancel', label: 'Cancel' },
        { id: 'inspect', label: 'Inspect' },
        { id: 'discuss', label: 'Discuss' },
      ];
    case 'escalated':
      return [
        { id: 'retry', label: 'Retry' },
        { id: 'cancel', label: 'Cancel' },
        { id: 'inspect', label: 'Inspect' },
        { id: 'discuss', label: 'Discuss' },
      ];
    default:
      return card.is_running
        ? [
            { id: 'stop', label: 'Stop' },
            { id: 'inspect', label: 'Inspect' },
            { id: 'discuss', label: 'Discuss' },
            { id: 'hold', label: 'Hold' },
          ]
        : [
            { id: 'inspect', label: 'Inspect' },
            { id: 'discuss', label: 'Discuss' },
            { id: 'hold', label: 'Hold' },
          ];
  }
}

function getWorkbenchActions(item: ReleaseWorkbenchItem): { id: WorkbenchReleaseAction; label: string }[] {
  if (!item.active_card) {
    return [
      { id: 'start_now', label: 'Start release now' },
      { id: 'stage_ready', label: 'Stage in Ready' },
      { id: 'discuss', label: 'Discuss' },
      { id: 'hold', label: 'Hold' },
    ];
  }
  const stage = resolveCardStage(item.active_card);
  switch (stage) {
    case 'ready':
      return [
        { id: 'start_now', label: 'Start now' },
        { id: 'update_scope', label: 'Update scope' },
        { id: 'cancel', label: 'Cancel release' },
        { id: 'discuss', label: 'Discuss' },
      ];
    case 'escalated':
      return [
        { id: 'retry', label: 'Retry' },
        { id: 'cancel', label: 'Cancel release' },
        { id: 'discuss', label: 'Discuss' },
      ];
    case 'approval':
      return [
        { id: 'ship', label: 'Ship (Deploy)' },
        { id: 'rework', label: 'Request rework' },
        { id: 'discuss', label: 'Discuss' },
        { id: 'hold', label: 'Hold' },
      ];
    default:
      return item.active_card.is_running
        ? [
            { id: 'stop_run', label: 'Stop run' },
            { id: 'discuss', label: 'Discuss' },
            { id: 'hold', label: 'Hold' },
          ]
        : [
            { id: 'discuss', label: 'Discuss' },
            { id: 'hold', label: 'Hold' },
          ];
  }
}

function actionToneClass(action?: string): string {
  switch (action) {
    case 'ship':
    case 'start_now':
    case 'start':
    case 'patch':
    case 'minor':
    case 'major':
    case 'retry':
      return ' is-ready';
    case 'rework':
    case 'cancel':
    case 'stop_run':
    case 'stop':
      return ' is-danger';
    case 'discuss':
    case 'stage_ready':
    case 'update_scope':
    case 'inspect':
      return ' is-discuss';
    case 'hold':
    case 'hide':
      return ' is-hold';
    default:
      return '';
  }
}

export function InlineReleases({ client, payload }: InlineReleasesProps): JSX.Element {
  const workbenchMode = isWorkbenchPayload(payload);
  if (workbenchMode && payload.workbench && payload.workbench.length > 0) {
    return <InlineReleaseWorkbench client={client} payload={payload} items={payload.workbench} />;
  }
  return <InlineReleasePortfolio client={client} payload={payload} />;
}

interface WorkbenchProps {
  client: TabbyClient;
  payload: ReleasesPayload;
  items: ReleaseWorkbenchItem[];
}

function InlineReleaseWorkbench({ client, payload, items }: WorkbenchProps): JSX.Element {
  const rootRef = useRef<HTMLDivElement>(null);
  const lastReportedHeightRef = useRef<number>(0);

  const [activeKey, setActiveKey] = useState<string>(() => items[0]?.key ?? '');
  const [selections, setSelections] = useState<Record<string, WorkbenchSelection>>(() =>
    initWorkbenchSelections(items),
  );
  const [cardPages, setCardPages] = useState<Record<string, number>>({});
  const [note, setNote] = useState('');
  const [sending, setSending] = useState(false);
  const [sentReceipt, setSentReceipt] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  useEffect(() => {
    setActiveKey(items[0]?.key ?? '');
    setSelections(initWorkbenchSelections(items));
    setCardPages({});
    setNote('');
    setSentReceipt(null);
    setErrorMsg(null);
  }, [payload, items]);

  const activeItem = useMemo(
    () => items.find((i) => i.key === activeKey) ?? items[0],
    [items, activeKey],
  );
  const activeSel = selections[activeItem.key];
  const summary = useMemo(
    () => computeWorkbenchSummary(items, selections),
    [items, selections],
  );

  const stage = activeItem.active_card ? resolveCardStage(activeItem.active_card) : null;
  const editableScope = !activeItem.active_card || stage === 'ready';
  const locked = sentReceipt !== null;
  const canSend = client.canSendMessage();

  const composing = activeItem.composing_cards ?? [];
  const totalCardPages = Math.max(1, Math.ceil(composing.length / PAGE_SIZE));
  const safeCardPage = Math.min(cardPages[activeItem.key] ?? 0, totalCardPages - 1);
  const visibleCards = useMemo(() => {
    const start = safeCardPage * PAGE_SIZE;
    return composing.slice(start, start + PAGE_SIZE);
  }, [composing, safeCardPage]);

  // Dynamic card counts for the live checklist when user edits scope.
  const selectedSet = useMemo(
    () => new Set(activeSel?.selectedCardIds ?? []),
    [activeSel?.selectedCardIds],
  );
  const checklistCards = useMemo(() => {
    if (!editableScope) {
      return {
        total: activeItem.checklist.total_cards,
        done: activeItem.checklist.done_cards,
        open: activeItem.checklist.open_cards,
      };
    }
    const chosen = composing.filter((c) => selectedSet.has(c.card_id));
    const done = chosen.filter((c) => c.done).length;
    return { total: chosen.length, done, open: chosen.length - done };
  }, [editableScope, activeItem.checklist, composing, selectedSet]);

  const targetVersion = resolveWorkbenchTargetVersion(activeItem, activeSel);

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
  }, [client, payload, activeItem.key, safeCardPage, activeSel?.action, sentReceipt, errorMsg]);

  const updateSel = (key: string, updater: (prev: WorkbenchSelection) => WorkbenchSelection) => {
    if (locked || sending) return;
    setSelections((prev) => {
      const cur = prev[key];
      if (!cur) return prev;
      return { ...prev, [key]: updater(cur) };
    });
  };

  const toggleAction = (action: WorkbenchReleaseAction) => {
    updateSel(activeItem.key, (cur) => ({
      ...cur,
      action: cur.action === action ? undefined : action,
    }));
  };

  const toggleCardSelection = (cardId: string) => {
    if (!editableScope) return;
    updateSel(activeItem.key, (cur) => {
      const exists = cur.selectedCardIds.includes(cardId);
      return {
        ...cur,
        selectedCardIds: exists
          ? cur.selectedCardIds.filter((id) => id !== cardId)
          : [...cur.selectedCardIds, cardId],
      };
    });
  };

  const handleReset = () => {
    if (locked || sending) return;
    setSelections(initWorkbenchSelections(items));
  };

  const handleSend = async (e: Event) => {
    e.preventDefault();
    if (locked || sending || summary.missingReworkReason) return;
    if (summary.totalActions === 0 && !note.trim()) return;
    setErrorMsg(null);
    setSending(true);
    try {
      const envelope = buildWorkbenchEnvelope(payload, selections, note);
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

  const steeringActions = getWorkbenchActions(activeItem);
  const commitLabel = `${activeItem.ahead_count} ${activeItem.ahead_count === 1 ? 'commit' : 'commits'}`;

  return (
    <div ref={rootRef} class="tabby-inline-plan tabby-inline-releases tabby-rel-workbench">
      <header class="tabby-inline-head">
        <div class="tabby-inline-brand">
          <TabbyLogo filterId="tabby-releases-wb-halo" size={20} />
          <h1 class="tabby-inline-title">{payload.title}</h1>
        </div>
        {items.length === 1 && activeItem.active_card && (
          <span class="tabby-rel-col-pill">
            {activeItem.active_card.card_id} · {activeItem.active_card.column_label}
          </span>
        )}
      </header>

      {payload.prompt && <p class="tabby-inline-prompt">{payload.prompt}</p>}

      {items.length >= 2 && (
        <nav class="tabby-inline-tabs tabby-rel-wave-tabs" role="tablist" aria-label="Release projects">
          {items.map((item) => {
            const selected = item.key === activeItem.key;
            const itemSel = selections[item.key];
            const itemVer = resolveWorkbenchTargetVersion(item, itemSel);
            const hasMissing = item.checklist.missing_count > 0;
            return (
              <button
                key={item.key}
                type="button"
                role="tab"
                aria-selected={selected}
                class={`tabby-inline-tab tabby-rel-wave-tab${selected ? ' is-active' : ''}`}
                onClick={() => setActiveKey(item.key)}
              >
                <span
                  class={`tabby-rel-status-dot${hasMissing ? ' is-missing' : ' is-ready'}`}
                  aria-hidden="true"
                />
                <span>{item.name}</span>
                {itemVer && <span class="tabby-rel-tab-ver">{itemVer}</span>}
                {itemSel?.action && (
                  <span class="tabby-rel-tab-picked" aria-label="Action selected">
                    ✓
                  </span>
                )}
              </button>
            );
          })}
        </nav>
      )}

      <form class="tabby-inline-form" onSubmit={(e) => void handleSend(e)}>
        {/* Project Header & Version Picker */}
        <section class="tabby-rel-wb-card">
          <div class="tabby-rel-wb-head">
            <div class="tabby-inline-row-heading tabby-rel-heading">
              <strong class="tabby-rel-wb-name">{activeItem.name}</strong>
              <span class={`tabby-rel-tag${activeItem.untagged ? ' is-untagged' : ''}`}>
                {activeItem.untagged ? 'Untagged' : activeItem.latest_tag}
              </span>
              <span class="tabby-rel-meta">{commitLabel}</span>
              <span
                class={`tabby-rel-tree${activeItem.dirty_count > 0 ? ' is-dirty' : ' is-clean'}`}
              >
                {activeItem.dirty_count > 0 ? `Dirty (${activeItem.dirty_count})` : 'Clean'}
              </span>
              {items.length >= 2 && activeItem.active_card && (
                <span class="tabby-rel-col-pill">
                  {activeItem.active_card.card_id} · {activeItem.active_card.column_label}
                </span>
              )}
            </div>

            {!editableScope && targetVersion && (
              <span class="tabby-rel-target-pill">Target {targetVersion}</span>
            )}
          </div>

          {editableScope && activeSel && (
            <div class="tabby-rel-version-picker" role="group" aria-label={`Target version for ${activeItem.name}`}>
              <span class="tabby-rel-section-label">Target version</span>
              <div class="tabby-rel-version-opts">
                {(
                  [
                    ['patch', 'Patch', activeItem.patch_version],
                    ['minor', 'Minor', activeItem.minor_version],
                    ['major', 'Major', activeItem.major_version],
                  ] as const
                ).map(([bumpId, label, ver]) => {
                  const isSelected = activeSel.bump === bumpId;
                  const isSuggested = activeItem.suggested_bump === bumpId && activeSel.bump !== 'custom';
                  return (
                    <button
                      key={bumpId}
                      type="button"
                      aria-pressed={isSelected}
                      disabled={locked || sending}
                      class={`tabby-rel-ver-btn${isSelected ? ' is-selected' : ''}${isSuggested && !isSelected ? ' is-suggested' : ''}`}
                      onClick={() =>
                        updateSel(activeItem.key, (cur) => ({ ...cur, bump: bumpId }))
                      }
                    >
                      <span>{label}</span>
                      {ver && <span class="tabby-rel-ver-code">{ver}</span>}
                    </button>
                  );
                })}
                <input
                  type="text"
                  class={`kit-input tabby-rel-custom-ver${activeSel.bump === 'custom' ? ' is-selected' : ''}`}
                  placeholder="Custom (v1.2.3)"
                  aria-label={`Custom version for ${activeItem.name}`}
                  value={activeSel.customVersion}
                  disabled={locked || sending}
                  onInput={(e) => {
                    const val = (e.target as HTMLInputElement).value;
                    updateSel(activeItem.key, (cur) => ({
                      ...cur,
                      bump: val.trim() ? 'custom' : cur.bump === 'custom' ? 'patch' : cur.bump,
                      customVersion: val,
                    }));
                  }}
                />
              </div>
            </div>
          )}

          {activeItem.active_card && (
            <div class={`tabby-rel-stage-banner is-${stage ?? 'execute'}`}>
              <div class="tabby-rel-stage-copy">
                <strong>
                  {stage === 'escalated'
                    ? 'Escalated'
                    : stage === 'approval'
                      ? 'Ready for approval'
                      : stage === 'ready'
                        ? 'Staged in Ready'
                        : activeItem.active_card.is_running
                          ? 'Running'
                          : activeItem.active_card.column_label}
                </strong>
                {activeItem.active_card.summary && (
                  <span>{activeItem.active_card.summary}</span>
                )}
              </div>
              {(activeItem.active_card.media_names?.length ?? 0) > 0 && (
                <div class="tabby-rel-media-badges">
                  {activeItem.active_card.media_names!.map((fname) => (
                    <span key={fname} class="tabby-rel-media-pill">
                      {fname}
                    </span>
                  ))}
                </div>
              )}
            </div>
          )}
        </section>

        {/* Live Pre-Release Checklist */}
        <section class="tabby-rel-wb-section">
          <div class="tabby-rel-section-head">
            <span class="tabby-rel-section-label">Pre-release checklist</span>
            <span class="tabby-rel-meta">
              {activeItem.checklist.missing_count === 0
                ? 'All checks green'
                : `${activeItem.checklist.missing_count} ${activeItem.checklist.missing_count === 1 ? 'item' : 'items'} to check`}
            </span>
          </div>

          <ul class="tabby-rel-checklist" role="list">
            <li class={`tabby-rel-check-item${activeItem.checklist.working_tree_clean ? ' is-ok' : ' is-warn'}`}>
              <span class="tabby-rel-check-mark" aria-hidden="true">
                {activeItem.checklist.working_tree_clean ? '✓' : '!'}
              </span>
              <span>
                Working tree:{' '}
                <strong>
                  {activeItem.checklist.working_tree_clean
                    ? 'Clean'
                    : `Dirty (${activeItem.checklist.dirty_count} ${activeItem.checklist.dirty_count === 1 ? 'file' : 'files'})`}
                </strong>
              </span>
            </li>

            <li class={`tabby-rel-check-item${checklistCards.open === 0 ? ' is-ok' : ' is-warn'}`}>
              <span class="tabby-rel-check-mark" aria-hidden="true">
                {checklistCards.open === 0 ? '✓' : '!'}
              </span>
              <span>
                Cards:{' '}
                <strong>
                  {checklistCards.total === 0
                    ? 'No board cards linked'
                    : checklistCards.open === 0
                      ? `All ${checklistCards.total} Done`
                      : `${checklistCards.done} of ${checklistCards.total} Done (${checklistCards.open} open)`}
                </strong>
              </span>
            </li>

            <li class={`tabby-rel-check-item${activeItem.checklist.has_release_notes ? ' is-ok' : ' is-warn'}`}>
              <span class="tabby-rel-check-mark" aria-hidden="true">
                {activeItem.checklist.has_release_notes ? '✓' : '!'}
              </span>
              <span>
                Release notes:{' '}
                <strong>
                  {activeItem.checklist.has_changelog
                    ? 'CHANGELOG.md present'
                    : activeItem.checklist.has_release_notes
                      ? 'Drafted on card'
                      : 'Not yet drafted'}
                </strong>
              </span>
            </li>

            <li
              class={`tabby-rel-check-item${
                activeItem.checklist.has_visual_proof
                  ? ' is-ok'
                  : activeItem.active_card
                    ? ' is-warn'
                    : ' is-neutral'
              }`}
            >
              <span class="tabby-rel-check-mark" aria-hidden="true">
                {activeItem.checklist.has_visual_proof ? '✓' : activeItem.active_card ? '!' : '·'}
              </span>
              <span>
                Visual proof:{' '}
                <strong>
                  {(activeItem.checklist.attachments?.length ?? 0) > 0
                    ? activeItem.checklist.attachments!.join(', ')
                    : 'None attached'}
                </strong>
              </span>
            </li>
          </ul>

          {editableScope && activeSel && (
            <div class="tabby-rel-req-toggles">
              <label class="tabby-rel-req-toggle">
                <input
                  type="checkbox"
                  class="tabby-inline-checkbox"
                  checked={activeSel.requireShowcase}
                  disabled={locked || sending}
                  onChange={(e) =>
                    updateSel(activeItem.key, (cur) => ({
                      ...cur,
                      requireShowcase: (e.target as HTMLInputElement).checked,
                    }))
                  }
                />
                <span>Record narrated showcase video</span>
              </label>
              <label class="tabby-rel-req-toggle">
                <input
                  type="checkbox"
                  class="tabby-inline-checkbox"
                  checked={activeSel.requireChangelog}
                  disabled={locked || sending}
                  onChange={(e) =>
                    updateSel(activeItem.key, (cur) => ({
                      ...cur,
                      requireChangelog: (e.target as HTMLInputElement).checked,
                    }))
                  }
                />
                <span>Update README / CHANGELOG</span>
              </label>
            </div>
          )}
        </section>

        {/* Composing Cards */}
        <section class="tabby-rel-wb-section">
          <div class="tabby-rel-section-head">
            <span class="tabby-rel-section-label">
              Cards in this release ({composing.length})
            </span>
            <div class="tabby-inline-toolbar-right">
              {checklistCards.total > 0 && (
                <span class="tabby-rel-meta">
                  {checklistCards.open === 0
                    ? `${checklistCards.done} of ${checklistCards.total} Done`
                    : `${checklistCards.open} still in flight`}
                </span>
              )}
              {totalCardPages > 1 && (
                <div class="tabby-inline-pager" aria-label="Composing cards pagination">
                  <button
                    type="button"
                    class="tabby-inline-page-btn"
                    disabled={safeCardPage === 0}
                    onClick={() =>
                      setCardPages((prev) => ({
                        ...prev,
                        [activeItem.key]: Math.max(0, safeCardPage - 1),
                      }))
                    }
                  >
                    Prev
                  </button>
                  <span class="tabby-inline-page-info">
                    {safeCardPage + 1}/{totalCardPages}
                  </span>
                  <button
                    type="button"
                    class="tabby-inline-page-btn"
                    disabled={safeCardPage >= totalCardPages - 1}
                    onClick={() =>
                      setCardPages((prev) => ({
                        ...prev,
                        [activeItem.key]: Math.min(totalCardPages - 1, safeCardPage + 1),
                      }))
                    }
                  >
                    Next
                  </button>
                </div>
              )}
            </div>
          </div>

          {visibleCards.length === 0 ? (
            <div class="tabby-inline-empty tabby-rel-empty-compact">
              No active or completed board cards match {activeItem.name} yet.
            </div>
          ) : (
            <ul class="tabby-inline-list tabby-rel-cards-list" role="list">
              {visibleCards.map((card) => {
                const checked = selectedSet.has(card.card_id);
                return (
                  <li key={card.card_id} class="tabby-rel-comp-row">
                    {editableScope ? (
                      <label class="tabby-rel-comp-check">
                        <input
                          type="checkbox"
                          class="tabby-inline-checkbox"
                          checked={checked}
                          disabled={locked || sending}
                          onChange={() => toggleCardSelection(card.card_id)}
                        />
                        <span class="tabby-inline-card-id">{card.card_id}</span>
                        <span class="tabby-rel-comp-title">{card.title}</span>
                      </label>
                    ) : (
                      <div class="tabby-rel-comp-check">
                        <span class="tabby-inline-card-id">{card.card_id}</span>
                        <span class="tabby-rel-comp-title">{card.title}</span>
                      </div>
                    )}
                    <span class={`tabby-rel-status-pill${card.done ? ' is-done' : ' is-open'}`}>
                      {card.column_label}
                    </span>
                  </li>
                );
              })}
            </ul>
          )}
        </section>

        {/* Stage-Aware Steering Controls */}
        <section class="tabby-rel-wb-steering">
          <div class="tabby-rel-section-head">
            <span class="tabby-rel-section-label">Decision for {activeItem.name}</span>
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
          </div>

          {!locked ? (
            <div
              class="tabby-rel-steering-bar"
              role="group"
              aria-label={`Release decision for ${activeItem.name}`}
            >
              {steeringActions.map((act) => {
                const isSelected = activeSel?.action === act.id;
                return (
                  <button
                    key={act.id}
                    type="button"
                    aria-pressed={isSelected}
                    disabled={sending}
                    class={`tabby-rel-act-btn is-${act.id}${isSelected ? ' is-selected' : ''}`}
                    onClick={() => toggleAction(act.id)}
                  >
                    {act.label}
                  </button>
                );
              })}
            </div>
          ) : (
            activeSel?.action && (
              <span class={`tabby-rel-chosen is-${activeSel.action}`}>
                {workbenchActionLabel(activeSel.action)}
              </span>
            )
          )}

          {activeSel?.action === 'rework' && !locked && (
            <div class="tabby-rel-rework-box">
              <input
                type="text"
                class="kit-input"
                placeholder="What needs to be fixed before shipping?"
                aria-label={`Rework reason for ${activeItem.name}`}
                value={activeSel.reworkReason}
                disabled={sending}
                onInput={(e) =>
                  updateSel(activeItem.key, (cur) => ({
                    ...cur,
                    reworkReason: (e.target as HTMLInputElement).value,
                  }))
                }
              />
            </div>
          )}
        </section>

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
              disabled={
                sending ||
                summary.missingReworkReason ||
                (summary.totalActions === 0 && !note.trim()) ||
                !canSend
              }
              data-kit-tooltip={
                !canSend
                  ? 'Chat messaging is unavailable on this surface.'
                  : summary.missingReworkReason
                    ? 'Enter a rework reason before sending'
                    : summary.totalActions === 0 && !note.trim()
                      ? 'Pick a release action or add a note first'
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

function InlineReleasePortfolio({ client, payload }: InlineReleasesProps): JSX.Element {
  const rootRef = useRef<HTMLDivElement>(null);
  const lastReportedHeightRef = useRef<number>(0);

  const [activeTab, setActiveTab] = useState<ReleaseTab>(() => defaultReleaseTab(payload));
  const [pages, setPages] = useState<Record<ReleaseTab, number>>({
    in_progress: 0,
    pending: 0,
    released: 0,
  });
  const [pendingActions, setPendingActions] = useState<Record<string, PendingReleaseAction>>({});
  const [inProgressActions, setInProgressActions] = useState<
    Record<string, InProgressReleaseAction>
  >({});
  const [reworkReasons, setReworkReasons] = useState<Record<string, string>>({});
  const [note, setNote] = useState('');
  const [sending, setSending] = useState(false);
  const [sentReceipt, setSentReceipt] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  useEffect(() => {
    setActiveTab(defaultReleaseTab(payload));
    setPages({ in_progress: 0, pending: 0, released: 0 });
    setPendingActions({});
    setInProgressActions({});
    setReworkReasons({});
    setNote('');
    setSentReceipt(null);
    setErrorMsg(null);
  }, [payload]);

  const summary = useMemo(
    () => computeReleaseSummary(payload, pendingActions, inProgressActions, reworkReasons),
    [payload, pendingActions, inProgressActions, reworkReasons],
  );

  const totalItemsInTab =
    activeTab === 'in_progress'
      ? payload.in_progress.length
      : activeTab === 'pending'
        ? payload.pending.length
        : payload.released.length;

  const totalPages = Math.max(1, Math.ceil(totalItemsInTab / PAGE_SIZE));
  const safePage = Math.min(pages[activeTab] ?? 0, totalPages - 1);

  const visibleInProgress = useMemo(() => {
    const start = safePage * PAGE_SIZE;
    return payload.in_progress.slice(start, start + PAGE_SIZE);
  }, [payload.in_progress, safePage]);

  const visiblePending = useMemo(() => {
    const start = safePage * PAGE_SIZE;
    return payload.pending.slice(start, start + PAGE_SIZE);
  }, [payload.pending, safePage]);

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
  }, [client, payload, activeTab, safePage, totalItemsInTab, inProgressActions, sentReceipt, errorMsg]);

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

  const toggleInProgressAction = (cardId: string, action: InProgressReleaseAction) => {
    if (locked || sending) return;
    setInProgressActions((prev) => {
      const next = { ...prev };
      if (next[cardId] === action) {
        delete next[cardId];
      } else {
        next[cardId] = action;
      }
      return next;
    });
  };

  const handleReset = () => {
    if (locked || sending) return;
    setPendingActions({});
    setInProgressActions({});
    setReworkReasons({});
  };

  const handleSend = async (e: Event) => {
    e.preventDefault();
    if (locked || sending || summary.missingReworkReason) return;
    if (summary.totalActions === 0 && !note.trim()) return;
    setErrorMsg(null);
    setSending(true);
    try {
      const envelope = buildReleaseEnvelope(
        payload,
        pendingActions,
        inProgressActions,
        note,
        reworkReasons,
      );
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
    { id: 'in_progress', label: 'In Progress', count: payload.in_progress.length },
    { id: 'pending', label: 'Pending', count: payload.pending.length },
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
              : activeTab === 'in_progress'
                ? 'Steer active releases or inspect in Workbench'
                : 'Pick a version bump, Inspect, Discuss, Hold, or Hide'}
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

        {/* In Progress tab */}
        {activeTab === 'in_progress' &&
          (visibleInProgress.length === 0 ? (
            <div class="tabby-inline-empty">No active release cards on the board.</div>
          ) : (
            <ul class="tabby-inline-list" role="list">
              {visibleInProgress.map((card) => {
                const chosen = inProgressActions[card.card_id];
                const isBlocked = (card.blocked_by?.length ?? 0) > 0;
                const actions = getInProgressActions(card);
                const mediaCount = card.media_count ?? card.media_names?.length ?? 0;

                return (
                  <li
                    key={card.card_id}
                    class={`tabby-inline-row${actionToneClass(chosen)}`}
                  >
                    <div class="tabby-inline-row-top">
                      <div class="tabby-inline-row-heading tabby-rel-heading">
                        <span class="tabby-inline-card-id">{card.card_id}</span>
                        <span class="tabby-inline-card-title">{card.title}</span>
                        {card.target_version && (
                          <span class="tabby-rel-tag">{card.target_version}</span>
                        )}
                        <span
                          class={`tabby-rel-col-pill${card.escalated ? ' is-escalated' : ''}`}
                        >
                          {card.escalated ? 'Escalated' : card.column_label}
                        </span>
                        {mediaCount > 0 && (
                          <span class="tabby-rel-media-pill">
                            {mediaCount} {mediaCount === 1 ? 'attachment' : 'attachments'}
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

                      {!locked ? (
                        <div
                          class="tabby-inline-row-actions"
                          role="group"
                          aria-label={`Release action for ${card.card_id}`}
                        >
                          {actions.map((act) => {
                            const isSelected = chosen === act.id;
                            return (
                              <button
                                key={act.id}
                                type="button"
                                aria-pressed={isSelected}
                                disabled={sending}
                                class={`tabby-rel-act-btn is-${act.id}${isSelected ? ' is-selected' : ''}`}
                                onClick={() => toggleInProgressAction(card.card_id, act.id)}
                              >
                                {act.label}
                              </button>
                            );
                          })}
                        </div>
                      ) : (
                        chosen && (
                          <span class={`tabby-rel-chosen is-${chosen}`}>
                            {inProgressActionLabel(chosen)}
                          </span>
                        )
                      )}
                    </div>

                    {card.summary && (
                      <div class="tabby-rel-sub">
                        <p class="tabby-rel-highlight">{card.summary}</p>
                      </div>
                    )}

                    {chosen === 'rework' && !locked && (
                      <div class="tabby-rel-rework-box">
                        <input
                          type="text"
                          class="kit-input"
                          placeholder="Reason for rework..."
                          aria-label={`Rework reason for ${card.card_id}`}
                          value={reworkReasons[card.card_id] ?? ''}
                          disabled={sending}
                          onInput={(e) => {
                            const val = (e.target as HTMLInputElement).value;
                            setReworkReasons((prev) => ({ ...prev, [card.card_id]: val }));
                          }}
                        />
                      </div>
                    )}
                  </li>
                );
              })}
            </ul>
          ))}

        {/* Pending tab */}
        {activeTab === 'pending' &&
          (visiblePending.length === 0 ? (
            <div class="tabby-inline-empty">
              All visible workspaces are up to date with their latest semver tags.
            </div>
          ) : (
            <ul class="tabby-inline-list" role="list">
              {visiblePending.map((repo) => {
                const chosen = pendingActions[repo.path];
                const highlights = (repo.highlights ?? []).slice(0, 2);
                const commitLabel = `${repo.ahead_count} ${repo.ahead_count === 1 ? 'commit' : 'commits'}`;
                const suggestLabel = repo.suggested_bump
                  ? `Suggest ${repo.suggested_bump}${repo.suggested_version ? ` -> ${repo.suggested_version}` : ''}`
                  : '';

                return (
                  <li key={repo.path} class={`tabby-inline-row${actionToneClass(chosen)}`}>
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
                        <div
                          class="tabby-inline-row-actions"
                          role="group"
                          aria-label={`Release action for ${repo.name}`}
                        >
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
                            {PENDING_ACTIONS.find((a) => a.id === chosen)?.label ?? chosen}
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

        {/* Released tab */}
        {activeTab === 'released' &&
          (visibleReleased.length === 0 ? (
            <div class="tabby-inline-empty">No tagged workspaces are currently at HEAD.</div>
          ) : (
            <ul class="tabby-inline-list" role="list">
              {visibleReleased.map((repo) => {
                const chosen = pendingActions[repo.path];
                return (
                  <li key={repo.path} class={`tabby-inline-row${actionToneClass(chosen)}`}>
                    <div class="tabby-inline-row-top">
                      <div class="tabby-inline-row-heading tabby-rel-heading">
                        <span class="tabby-inline-card-title">{repo.name}</span>
                        <span class="tabby-rel-tag">{repo.latest_tag}</span>
                        {repo.released_at && (
                          <span class="tabby-rel-meta">{repo.released_at}</span>
                        )}
                        <span
                          class={`tabby-rel-tree${repo.dirty_count > 0 ? ' is-dirty' : ' is-clean'}`}
                        >
                          {repo.dirty_count > 0 ? `Dirty (${repo.dirty_count})` : 'Clean'}
                        </span>
                      </div>

                      {!locked ? (
                        <div class="tabby-inline-row-actions">
                          <button
                            type="button"
                            aria-pressed={chosen === 'inspect'}
                            disabled={sending}
                            class={`tabby-rel-act-btn is-inspect${chosen === 'inspect' ? ' is-selected' : ''}`}
                            onClick={() => togglePendingAction(repo.path, 'inspect')}
                          >
                            Inspect
                          </button>
                          <button
                            type="button"
                            aria-pressed={chosen === 'hide'}
                            disabled={sending}
                            class={`tabby-rel-act-btn is-hide${chosen === 'hide' ? ' is-selected' : ''}`}
                            onClick={() => togglePendingAction(repo.path, 'hide')}
                          >
                            Hide
                          </button>
                        </div>
                      ) : (
                        chosen && (
                          <span class={`tabby-rel-chosen is-${chosen}`}>
                            {chosen === 'inspect' ? 'Inspect' : 'Hide'}
                          </span>
                        )
                      )}
                    </div>
                  </li>
                );
              })}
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
              disabled={
                sending ||
                summary.missingReworkReason ||
                (summary.totalActions === 0 && !note.trim()) ||
                !canSend
              }
              data-kit-tooltip={
                !canSend
                  ? 'Chat messaging is unavailable on this surface.'
                  : summary.missingReworkReason
                    ? 'Enter a rework reason before sending'
                    : summary.totalActions === 0 && !note.trim()
                      ? 'Select a release action or add a note first'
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
