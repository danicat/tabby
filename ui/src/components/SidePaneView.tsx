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
import wordmarkUrl from '../assets/wordmark.png';
import {
  IconArrowRight,
  IconCheck,
  IconClose,
  IconExpand,
  IconFolder,
  IconPaperclip,
  IconPlus,
  IconRefresh,
  IconSearch,
  IconSend,
  IconSettings,
  IconStop,
} from '../icons';
import { renderMarkdown } from '../markdown';
import type { TabbyClient } from '../mcp';
import {
  getCardRunState,
  getSidePaneHighlights,
  orderSidePaneAttachments,
  resolveDefaultSidePaneTab,
  type SidePaneDetailTab,
} from '../sidePaneHelpers';
import { buildTagMap, renderTagPill } from '../tags';
import {
  workspaceBasename,
  type AttentionItem,
  type Board,
  type Card,
  type CardSummary,
  type Column,
  type Event as TabbyEvent,
  type LiveRun,
  type MediaRef,
  type PromptDef,
  type TagDef,
} from '../types';
import { formatTimestamp } from './drawer/ActivityFeed';
import {
  AttachmentsSection,
  formatBytes,
  groupCardAttachments,
  type PreviewRequest,
} from './drawer/AttachmentsSection';
import { FilterCombobox } from './FilterCombobox';
import { createMarkdownClickHandler } from './markdownInteraction';
import { PromptEditorForm } from './PromptEditorForm';
import { PROMPTS_HINT } from './PromptsView';

type SideView = 'cards' | 'prompts';

interface SidePaneViewProps {
  client: TabbyClient;
  board: Board;
  cards: CardSummary[];
  prompts: PromptDef[];
  showPrompts: boolean;
  tags: TagDef[];
  attention: AttentionItem[];
  liveRuns: LiveRun[];
  reloadRecommended?: boolean;
  selectedCardId: string | null;
  selectedCard: Card | null;
  cardLoading: boolean;
  syncError: string | null;
  bootError: string | null;
  onReconnect: () => void;
  onSelectCard: (cardId: string | null) => void;
  onOpenSettings: () => void;
  onOpenNewCard: () => void;
  onSwitchToFullBoard?: () => void;
  onApproveCard: (cardId: string) => Promise<void>;
  onRejectCard: (cardId: string, reason: string) => Promise<boolean>;
  onMoveCard: (
    cardId: string,
    targetColumn: Column,
    opts?: { reason?: string },
  ) => Promise<boolean>;
  onCancelRun: (cardId: string) => Promise<void>;
  onReloadCard: (cardId: string) => Promise<void>;
  onRefreshBoard: () => Promise<void>;
  onEditingChange: (editing: boolean) => void;
  onUpdateCardPairing: (cardId: string, patch: { paired?: boolean }) => Promise<void>;
  onSavePrompt: (input: { name: string; body: string; previous_name?: string }) => Promise<void>;
  onDeletePrompt: (name: string) => Promise<void>;
  onNotify: (tone: 'info' | 'success' | 'warning' | 'danger', message: string) => void;
}

function collectTagGuidance(cardTags: string[] | undefined, tagDefs: TagDef[]): TagDef[] {
  if (!cardTags || cardTags.length === 0) return [];
  const seen = new Set<string>();
  const out: TagDef[] = [];
  for (const t of cardTags) {
    const def = tagDefs.find((d) => d.name.toLowerCase() === t.toLowerCase());
    if (def?.description?.trim() && !seen.has(def.name.toLowerCase())) {
      seen.add(def.name.toLowerCase());
      out.push(def);
    }
  }
  return out;
}

function formatCardBlock(
  card: CardSummary | Card,
  colLabelById: Map<string, string>,
  tagDefs: TagDef[],
  includeDescription: boolean,
): string {
  const lines: string[] = [
    `${card.id}: ${card.title}`,
    `Column: ${colLabelById.get(card.column) ?? card.column}`,
  ];
  if (card.environment?.path) {
    lines.push(`Workspace: ${card.environment.path} (${card.environment.mode})`);
  }
  if (card.tags && card.tags.length > 0) {
    lines.push(`Tags: ${card.tags.join(', ')}`);
  }
  const guides = collectTagGuidance(card.tags, tagDefs);
  if (guides.length > 0) {
    lines.push('Tag guidance:');
    for (const g of guides) {
      lines.push(`- ${g.name}: ${g.description!.trim()}`);
    }
  }
  if (includeDescription && 'description' in card && card.description?.trim()) {
    lines.push('', 'Description:', card.description.trim());
  }
  return lines.join('\n');
}

function buildAttachContextPayload(
  targetCards: Array<CardSummary | Card>,
  colLabelById: Map<string, string>,
  tagDefs: TagDef[],
  note: string,
): { text: string; label: string } {
  const isSingle = targetCards.length === 1;
  const label = isSingle
    ? `${targetCards[0].id}: ${targetCards[0].title}`
    : `${targetCards.length} Tabby cards (${targetCards.map((c) => c.id).join(', ')})`;

  const lines: string[] = ['[Tabby · Context]'];
  if (note.trim()) {
    lines.push(`Note: ${note.trim()}`);
  }
  lines.push(
    isSingle
      ? 'Target: 1 card attached for reference.'
      : `Target: ${targetCards.length} cards attached for reference.`,
  );
  for (const c of targetCards) {
    lines.push('', formatCardBlock(c, colLabelById, tagDefs, isSingle));
  }
  lines.push('', 'Context: Read full history or attachments via tabby_query when needed.');
  return { text: lines.join('\n'), label };
}

function buildSendRequestPayload(
  targetCards: Array<CardSummary | Card>,
  colLabelById: Map<string, string>,
  tagDefs: TagDef[],
  instruction: string,
): string {
  const isSingle = targetCards.length === 1;
  const reqLine =
    instruction.trim() ||
    (isSingle
      ? `Let us pair on ${targetCards[0].id} together. Read its full card history with tabby_query if needed and keep the card updated as we decide.`
      : `Let us work on these ${targetCards.length} cards together. Read full card details with tabby_query as needed and keep each card updated.`);

  const lines: string[] = ['[Tabby · Request]', reqLine];
  for (const c of targetCards) {
    lines.push('', formatCardBlock(c, colLabelById, tagDefs, isSingle));
  }
  return lines.join('\n');
}

const DETAIL_TAB_ORDER: readonly SidePaneDetailTab[] = ['attachments', 'highlights', 'spec'];

function formatHighlightActor(ev: TabbyEvent): string {
  if (ev.author === 'human') return 'You';
  if (
    ev.run_uri ||
    ev.fact_strip ||
    ev.kind === 'completed' ||
    ev.kind === 'rejected' ||
    ev.kind === 'escalated' ||
    ev.kind === 'bounced' ||
    ev.kind === 'failed' ||
    ev.kind === 'env_error'
  ) {
    return 'Auto runner';
  }
  return 'Paired agent';
}

function getHighlightBadge(kind: string): { label: string; tone: 'neutral' | 'success' | 'warning' | 'danger' } | null {
  switch (kind) {
    case 'completed':
      return { label: 'Passed', tone: 'success' };
    case 'rejected':
      return { label: 'Rejected', tone: 'danger' };
    case 'bounced':
      return { label: 'Bounced', tone: 'warning' };
    case 'escalated':
      return { label: 'Escalated', tone: 'warning' };
    case 'failed':
      return { label: 'Failed', tone: 'danger' };
    case 'env_error':
      return { label: 'Blocked', tone: 'danger' };
    case 'moved':
      return { label: 'Moved', tone: 'neutral' };
    default:
      return null;
  }
}

export function SidePaneView({
  client,
  board,
  cards,
  prompts,
  showPrompts,
  tags,
  attention,
  liveRuns,
  reloadRecommended = false,
  selectedCardId,
  selectedCard,
  cardLoading,
  syncError,
  bootError,
  onReconnect,
  onSelectCard,
  onOpenSettings,
  onOpenNewCard,
  onSwitchToFullBoard,
  onApproveCard,
  onRejectCard,
  onMoveCard,
  onCancelRun,
  onReloadCard,
  onRefreshBoard,
  onEditingChange,
  onUpdateCardPairing,
  onSavePrompt,
  onDeletePrompt,
  onNotify,
}: SidePaneViewProps): JSX.Element {
  const [view, setView] = useState<SideView>('cards');
  const [query, setQuery] = useState('');
  const [workspaceFilter, setWorkspaceFilter] = useState('');
  const [checkedIds, setCheckedIds] = useState<Set<string>>(() => new Set());
  const [openLanes, setOpenLanes] = useState<{ attention: boolean; paired: boolean; board: boolean }>({
    attention: true,
    paired: true,
    board: false,
  });

  // Zone 4 Host AI Dock state.
  const [dockInput, setDockInput] = useState('');
  const [attachedLabel, setAttachedLabel] = useState<string | null>(null);
  const [busyKey, setBusyKey] = useState<string | null>(null);

  // Detail quick-move, reject, tab, preview, and inline comment composer state.
  const [moveOpen, setMoveOpen] = useState(false);
  const [rejectOpen, setRejectOpen] = useState(false);
  const [rejectReason, setRejectReason] = useState('');
  const [commentDraft, setCommentDraft] = useState('');
  const [detailTab, setDetailTab] = useState<SidePaneDetailTab>('spec');
  const [previewRequest, setPreviewRequest] = useState<PreviewRequest | null>(null);
  const tabInitCardIdRef = useRef<string | null>(null);
  const detailTabRefs = useRef<Record<SidePaneDetailTab, HTMLButtonElement | null>>({
    attachments: null,
    highlights: null,
    spec: null,
  });

  const handleDetailTabKeyDown = (e: KeyboardEvent, current: SidePaneDetailTab) => {
    const idx = DETAIL_TAB_ORDER.indexOf(current);
    let next: SidePaneDetailTab | null = null;
    if (e.key === 'ArrowRight') {
      next = DETAIL_TAB_ORDER[(idx + 1) % DETAIL_TAB_ORDER.length];
    } else if (e.key === 'ArrowLeft') {
      next = DETAIL_TAB_ORDER[(idx - 1 + DETAIL_TAB_ORDER.length) % DETAIL_TAB_ORDER.length];
    } else if (e.key === 'Home') {
      next = DETAIL_TAB_ORDER[0];
    } else if (e.key === 'End') {
      next = DETAIL_TAB_ORDER[DETAIL_TAB_ORDER.length - 1];
    }
    if (!next) return;
    e.preventDefault();
    setDetailTab(next);
    detailTabRefs.current[next]?.focus();
  };

  // Prompts drawer editor state.
  const [promptEditor, setPromptEditor] = useState<'closed' | 'new' | { edit: PromptDef }>('closed');
  const [lightboxUrl, setLightboxUrl] = useState<string | null>(null);

  useEffect(() => {
    if (!showPrompts && view === 'prompts') {
      setView('cards');
    }
  }, [showPrompts, view]);

  useEffect(() => {
    setMoveOpen(false);
    setRejectOpen(false);
    setRejectReason('');
    setCommentDraft('');
    setPreviewRequest(null);
    tabInitCardIdRef.current = null;
  }, [selectedCardId]);

  useEffect(() => {
    onEditingChange(Boolean(commentDraft.trim()) || rejectOpen || promptEditor !== 'closed');
    return () => onEditingChange(false);
  }, [commentDraft, rejectOpen, promptEditor, onEditingChange]);

  // Prune checked IDs that no longer exist on the active board.
  useEffect(() => {
    setCheckedIds((prev) => {
      if (prev.size === 0) return prev;
      const live = new Set(cards.map((c) => c.id));
      let changed = false;
      const next = new Set<string>();
      for (const id of prev) {
        if (live.has(id)) next.add(id);
        else changed = true;
      }
      return changed ? next : prev;
    });
  }, [cards]);

  const colLabelById = useMemo(() => {
    const map = new Map<string, string>();
    for (const c of board.columns) map.set(c.id, c.label);
    return map;
  }, [board.columns]);

  const marksDoneSet = useMemo(() => {
    const set = new Set<string>();
    for (const c of board.columns) {
      if (c.marks_done) set.add(c.id);
    }
    return set;
  }, [board.columns]);

  const tagMap = useMemo(() => buildTagMap(tags), [tags]);

  const attentionIds = useMemo(() => {
    const set = new Set<string>();
    for (const item of attention) {
      if (item.card_id) set.add(item.card_id);
    }
    return set;
  }, [attention]);

  const liveRunByCardId = useMemo(() => {
    const map = new Map<string, LiveRun>();
    for (const run of liveRuns) {
      map.set(run.card_id, run);
    }
    return map;
  }, [liveRuns]);

  const workspaceOptions = useMemo(() => {
    const distinct = new Set<string>();
    for (const c of cards) {
      const ws = c.environment?.path?.trim();
      if (ws) distinct.add(ws);
    }
    return Array.from(distinct)
      .map((ws) => ({ value: ws, label: workspaceBasename(ws) || ws, hint: ws }))
      .sort((a, b) => a.label.localeCompare(b.label));
  }, [cards]);

  const matchingCards = useMemo(() => {
    const q = query.trim().toLowerCase();
    return cards.filter((c) => {
      if (workspaceFilter && c.environment?.path !== workspaceFilter) return false;
      if (!q) return true;
      return (
        c.id.toLowerCase().includes(q) ||
        c.title.toLowerCase().includes(q) ||
        (c.tags?.some((t) => t.toLowerCase().includes(q)) ?? false) ||
        (c.environment?.path.toLowerCase().includes(q) ?? false)
      );
    });
  }, [cards, query, workspaceFilter]);

  const lanes = useMemo(() => {
    const hasSearchQuery = Boolean(query.trim());
    const attentionCards: CardSummary[] = [];
    const pairedCards: CardSummary[] = [];
    const boardCards: CardSummary[] = [];
    for (const c of matchingCards) {
      if (attentionIds.has(c.id)) {
        attentionCards.push(c);
      } else if (c.paired && !marksDoneSet.has(c.column)) {
        pairedCards.push(c);
      } else if (!marksDoneSet.has(c.column) || hasSearchQuery) {
        boardCards.push(c);
      }
    }
    return { attentionCards, pairedCards, boardCards };
  }, [matchingCards, attentionIds, marksDoneSet, query]);

  // Auto-expand lanes with matches when filter criteria change while still allowing manual collapse.
  useEffect(() => {
    if (!query.trim() && !workspaceFilter) return;
    setOpenLanes({
      attention: lanes.attentionCards.length > 0,
      paired: lanes.pairedCards.length > 0,
      board: lanes.boardCards.length > 0,
    });
  }, [query, workspaceFilter]);

  const detailCard =
    selectedCardId && selectedCard?.id === selectedCardId ? selectedCard : null;
  const detailHtml = useMemo(
    () => (detailCard?.description ? renderMarkdown(detailCard.description) : ''),
    [detailCard?.description],
  );
  const detailRunState = useMemo(
    () => (detailCard ? getCardRunState(detailCard, liveRunByCardId) : null),
    [detailCard, liveRunByCardId],
  );
  const detailHighlights = useMemo(
    () => getSidePaneHighlights(detailCard?.events),
    [detailCard?.events],
  );
  const detailAttachmentGroups = useMemo(
    () => orderSidePaneAttachments(groupCardAttachments(detailCard)),
    [detailCard],
  );
  const moveColumns = useMemo(
    () => (detailCard ? board.columns.filter((c) => c.id !== detailCard.column) : []),
    [board.columns, detailCard],
  );

  useEffect(() => {
    if (!detailCard || tabInitCardIdRef.current === detailCard.id) return;
    tabInitCardIdRef.current = detailCard.id;
    setDetailTab(
      resolveDefaultSidePaneTab({
        attachmentCount: detailAttachmentGroups.length,
        highlightCount: detailHighlights.length,
        needsAttention: attentionIds.has(detailCard.id),
      }),
    );
  }, [detailCard, detailAttachmentGroups.length, detailHighlights.length, attentionIds]);

  const handlePreviewEventMedia = (ref: MediaRef) => {
    const match = detailAttachmentGroups.find((g) => g.allBlobIds.includes(ref.blob_id));
    if (match) {
      setPreviewRequest({ group: match, blobId: ref.blob_id });
      return;
    }
    setPreviewRequest({
      group: {
        key: (ref.file_name || ref.blob_id).trim().toLowerCase(),
        fileName: ref.file_name || ref.blob_id,
        latest: ref,
        revisions: [ref],
        allBlobIds: [ref.blob_id],
      },
      blobId: ref.blob_id,
    });
  };

  useEffect(() => {
    setMoveOpen(false);
  }, [detailCard?.column]);

  const checkedCards = useMemo(
    () => cards.filter((c) => checkedIds.has(c.id)),
    [cards, checkedIds],
  );

  const dockTargetCards: Array<CardSummary | Card> = detailCard ? [detailCard] : checkedCards;

  const toggleChecked = (cardId: string) => {
    setCheckedIds((prev) => {
      const next = new Set(prev);
      if (next.has(cardId)) next.delete(cardId);
      else next.add(cardId);
      return next;
    });
  };

  const handleAttachCards = async (targetCards: Array<CardSummary | Card>, note = '') => {
    if (!client.canUpdateModelContext() || targetCards.length === 0) return;
    setBusyKey('attach');
    try {
      const { text, label } = buildAttachContextPayload(targetCards, colLabelById, tags, note);
      await client.updateModelContext(text, label);
      setAttachedLabel(label);
      onNotify(
        'success',
        targetCards.length === 1
          ? `Attached ${targetCards[0].id} to your next message.`
          : `Attached ${targetCards.length} cards to your next message.`,
      );
    } catch (err) {
      onNotify('danger', err instanceof Error ? err.message : 'Could not attach context.');
    } finally {
      setBusyKey(null);
    }
  };

  const handleClearAttached = async () => {
    if (!client.canUpdateModelContext()) return;
    setBusyKey('clear-attach');
    try {
      await client.updateModelContext('');
      setAttachedLabel(null);
    } catch (err) {
      onNotify('danger', err instanceof Error ? err.message : 'Could not clear attached context.');
    } finally {
      setBusyKey(null);
    }
  };

  const handleSendCards = async (
    targetCards: Array<CardSummary | Card>,
    instruction = '',
    clearBatch = false,
  ) => {
    if (!client.canSendMessage() || targetCards.length === 0) return;
    setBusyKey('send');
    try {
      const text = buildSendRequestPayload(targetCards, colLabelById, tags, instruction);
      await client.sendMessage(text);
      setDockInput('');
      if (clearBatch) setCheckedIds(new Set());
      onNotify(
        'success',
        targetCards.length === 1
          ? `Sent ${targetCards[0].id} to chat.`
          : `Sent ${targetCards.length} cards to chat.`,
      );
    } catch (err) {
      onNotify('danger', err instanceof Error ? err.message : 'Could not send message to chat.');
    } finally {
      setBusyKey(null);
    }
  };

  const handleSendPrompt = async (prompt: PromptDef) => {
    if (!client.canSendMessage()) return;
    setBusyKey(`prompt-send:${prompt.name}`);
    try {
      await client.sendMessage(`[Tabby · Prompt: ${prompt.name}]\n${prompt.body.trim()}`);
      onNotify('success', `Sent "${prompt.name}" to chat.`);
    } catch (err) {
      onNotify('danger', err instanceof Error ? err.message : 'Could not send prompt.');
    } finally {
      setBusyKey(null);
    }
  };

  const handleAttachPrompt = async (prompt: PromptDef) => {
    if (!client.canUpdateModelContext()) return;
    setBusyKey(`prompt-attach:${prompt.name}`);
    try {
      await client.updateModelContext(
        `[Tabby · Prompt Context: ${prompt.name}]\n${prompt.body.trim()}`,
        prompt.name,
      );
      setAttachedLabel(prompt.name);
      onNotify('success', `Attached "${prompt.name}" to your next message.`);
    } catch (err) {
      onNotify('danger', err instanceof Error ? err.message : 'Could not attach prompt.');
    } finally {
      setBusyKey(null);
    }
  };

  const openNewPrompt = () => setPromptEditor('new');
  const openEditPrompt = (prompt: PromptDef) => setPromptEditor({ edit: prompt });

  const handleApproveWithGuard = async (cardId: string) => {
    setBusyKey(`approve:${cardId}`);
    try {
      await onApproveCard(cardId);
    } finally {
      setBusyKey(null);
    }
  };

  const handleTogglePairingWithGuard = async (cardId: string, nextPaired: boolean) => {
    setBusyKey(`pair:${cardId}`);
    try {
      await onUpdateCardPairing(cardId, { paired: nextPaired });
    } finally {
      setBusyKey(null);
    }
  };

  const handleStopRunWithGuard = async (cardId: string) => {
    setBusyKey(`stop:${cardId}`);
    try {
      await onCancelRun(cardId);
    } catch (err) {
      onNotify('danger', err instanceof Error ? err.message : 'Could not stop active run.');
    } finally {
      setBusyKey(null);
    }
  };

  const handleQuickMove = async (cardId: string, targetCol: Column) => {
    if (!detailCard || detailCard.column === targetCol.id) return;
    setBusyKey(`move:${cardId}:${targetCol.id}`);
    try {
      const moved = await onMoveCard(cardId, targetCol);
      if (moved) {
        setMoveOpen(false);
      }
    } finally {
      setBusyKey(null);
    }
  };

  const handlePostComment = async (e: Event, cardId: string) => {
    e.preventDefault();
    const body = commentDraft.trim();
    if (!body || busyKey !== null) return;
    setBusyKey(`comment:${cardId}`);
    try {
      await client.addNote({
        card_id: cardId,
        body,
        author: 'human',
      });
      setCommentDraft('');
      onNotify('success', 'Comment added.');
      await Promise.all([onReloadCard(cardId), onRefreshBoard()]);
    } catch (err) {
      onNotify('danger', err instanceof Error ? err.message : 'Could not post comment.');
    } finally {
      setBusyKey(null);
    }
  };

  const handleMarkdownClick = useMemo(
    () => createMarkdownClickHandler(client, onNotify, setLightboxUrl),
    [client, onNotify],
  );

  const handleConfirmReject = async (cardId: string) => {
    const trimmed = rejectReason.trim();
    if (!trimmed) return;
    setBusyKey(`reject:${cardId}`);
    try {
      const moved = await onRejectCard(cardId, trimmed);
      if (moved) {
        setRejectOpen(false);
        setRejectReason('');
      }
    } finally {
      setBusyKey(null);
    }
  };

  const handleDockKeyDown = (e: KeyboardEvent) => {
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
      e.preventDefault();
      if (dockTargetCards.length === 0 || busyKey !== null) return;
      if (e.shiftKey) {
        void handleAttachCards(dockTargetCards, dockInput);
      } else {
        void handleSendCards(dockTargetCards, dockInput, !detailCard);
      }
    }
  };

  const renderCardRow = (c: CardSummary, isAttention: boolean) => {
    const checked = checkedIds.has(c.id);
    const runState = getCardRunState(c, liveRunByCardId);
    return (
      <div
        key={c.id}
        class={`tabby-sp-row${checked ? ' is-checked' : ''}${runState.isRunning ? ' is-running' : ''}`}
      >
        <div class="tabby-sp-row-top">
          <label
            class="tabby-sp-row-check"
            data-kit-tooltip={checked ? 'Remove from batch' : 'Select for batch send or attach'}
          >
            <input
              type="checkbox"
              checked={checked}
              aria-label={`Select ${c.id}`}
              onChange={() => toggleChecked(c.id)}
            />
          </label>

          <button
            type="button"
            class="tabby-sp-row-main"
            onClick={() => onSelectCard(c.id)}
          >
            <div class="tabby-sp-card-top">
              <span class="tabby-card-id">{c.id}</span>
              <span class="tabby-sp-col-pill">{colLabelById.get(c.column) ?? c.column}</span>
              {c.paired && <span class="tabby-paired-badge">Paired</span>}
            </div>
            <div class="tabby-sp-card-name">{c.title}</div>
            {c.environment?.path && (
              <div class="tabby-sp-card-sub">
                <IconFolder size={11} />
                <span>{workspaceBasename(c.environment.path)}</span>
              </div>
            )}
          </button>

          <div class="tabby-sp-row-actions">
            {isAttention && (
              <button
                type="button"
                class="kit-btn kit-btn-ghost kit-btn-icon tabby-xs-icon-btn"
                aria-label={`Approve ${c.id}`}
                data-kit-tooltip="Approve and advance"
                disabled={busyKey !== null}
                onClick={() => void handleApproveWithGuard(c.id)}
              >
                <IconCheck size={13} />
              </button>
            )}
            {client.canUpdateModelContext() && (
              <button
                type="button"
                class="kit-btn kit-btn-ghost kit-btn-icon tabby-xs-icon-btn"
                aria-label={`Attach ${c.id}`}
                data-kit-tooltip="Attach to next message"
                disabled={busyKey !== null}
                onClick={() => void handleAttachCards([c])}
              >
                <IconPaperclip size={13} />
              </button>
            )}
            {client.canSendMessage() && (
              <button
                type="button"
                class="kit-btn kit-btn-ghost kit-btn-icon tabby-xs-icon-btn"
                aria-label={`Send ${c.id} to chat`}
                data-kit-tooltip="Send to chat"
                disabled={busyKey !== null}
                onClick={() => void handleSendCards([c])}
              >
                <IconSend size={13} />
              </button>
            )}
          </div>
        </div>

        {runState.isRunning && (
          <div class="tabby-sp-row-run" role="status">
            <div class="tabby-sp-row-run-status">
              <span class="tabby-pulse-dot" aria-hidden="true" />
              <span class="tabby-sp-row-run-msg">{runState.statusText}</span>
            </div>
            <button
              type="button"
              class="kit-btn kit-btn-danger tabby-sp-stop-btn"
              aria-label={`Stop run on ${c.id}`}
              data-kit-tooltip="Stop active run"
              disabled={busyKey !== null}
              onClick={() => void handleStopRunWithGuard(c.id)}
            >
              <IconStop size={11} />
              <span>{busyKey === `stop:${c.id}` ? 'Stopping...' : 'Stop run'}</span>
            </button>
          </div>
        )}
      </div>
    );
  };

  const renderSwimlane = (
    key: 'attention' | 'paired' | 'board',
    title: string,
    items: CardSummary[],
    emptyHint?: string,
  ) => {
    const expanded = openLanes[key];
    const runningCount = items.reduce(
      (acc, c) => acc + (getCardRunState(c, liveRunByCardId).isRunning ? 1 : 0),
      0,
    );
    return (
      <section class="tabby-sp-lane" aria-label={title}>
        <button
          type="button"
          class="tabby-sp-lane-head"
          aria-expanded={expanded}
          onClick={() =>
            setOpenLanes((prev) => ({ ...prev, [key]: !prev[key] }))
          }
        >
          <span class={`tabby-sp-lane-chevron${expanded ? ' is-open' : ''}`} aria-hidden="true">
            ▸
          </span>
          <span class="tabby-sp-lane-title">{title}</span>
          <span class="tabby-sp-lane-count">{items.length}</span>
          {runningCount > 0 && (
            <span class="tabby-sp-lane-running">
              <span class="tabby-pulse-dot" aria-hidden="true" />
              <span>{runningCount} running</span>
            </span>
          )}
        </button>

        {expanded && (
          <div class="tabby-sp-lane-body">
            {items.length === 0 ? (
              emptyHint ? <div class="tabby-sp-lane-empty">{emptyHint}</div> : null
            ) : (
              items.map((c) => renderCardRow(c, key === 'attention'))
            )}
          </div>
        )}
      </section>
    );
  };

  return (
    <div class="kit-app tabby-sidepane">
      {/* Zone 1: Header (Cat-Verse kit-zone-header + anti-stutter bespoke wordmark) */}
      <header class="kit-zone-header tabby-sp-header">
        <div class="kit-zone-header-title tabby-sp-brand">
          <img
            src={wordmarkUrl}
            alt="Tabby"
            class="tabby-sp-wordmark"
            draggable={false}
          />
          {selectedCardId && <span class="tabby-sp-sub">{selectedCardId}</span>}
        </div>

        <div class="kit-zone-header-actions tabby-sp-actions">
          {showPrompts && !selectedCardId && (
            <div class="tabby-sp-mode-switch" role="tablist" aria-label="Side pane mode">
              <button
                type="button"
                role="tab"
                aria-selected={view === 'cards'}
                class={`tabby-sp-mode-btn${view === 'cards' ? ' is-active' : ''}`}
                onClick={() => setView('cards')}
              >
                Cards
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={view === 'prompts'}
                class={`tabby-sp-mode-btn${view === 'prompts' ? ' is-active' : ''}`}
                onClick={() => setView('prompts')}
              >
                Prompts
              </button>
            </div>
          )}
          {onSwitchToFullBoard && (
            <button
              type="button"
              class="kit-btn kit-btn-ghost kit-btn-icon"
              aria-label="Switch to Full board"
              data-kit-tooltip="Full board"
              onClick={onSwitchToFullBoard}
            >
              <IconExpand size={14} />
            </button>
          )}
          <button
            type="button"
            class="kit-btn kit-btn-ghost kit-btn-icon"
            aria-label="New card"
            data-kit-tooltip="New card"
            onClick={onOpenNewCard}
          >
            <IconPlus size={15} />
          </button>
          {reloadRecommended && (
            <button
              type="button"
              class={`tabby-reload-pill tabby-reload-pill-compact${liveRuns.length > 0 ? ' has-active-runs' : ''}`}
              aria-label={
                liveRuns.length > 0
                  ? `Update ready — reload plugin (${liveRuns.length} active ${liveRuns.length === 1 ? 'run' : 'runs'} in progress)`
                  : 'Update ready — reload plugin (board is idle)'
              }
              data-kit-tooltip={
                liveRuns.length > 0
                  ? `Update ready — ${liveRuns.length} active ${liveRuns.length === 1 ? 'run' : 'runs'} in progress. Open Settings for reload command.`
                  : 'Update ready — open Settings to copy reload command'
              }
              onClick={onOpenSettings}
            >
              <span
                class={`tabby-reload-dot${liveRuns.length > 0 ? ' is-busy' : ''}`}
                aria-hidden="true"
              />
              <span>Update</span>
            </button>
          )}
          <button
            type="button"
            class="kit-btn kit-btn-ghost kit-btn-icon"
            aria-label="Settings"
            data-kit-tooltip="Settings"
            data-kit-tooltip-kbd="⌘,"
            onClick={onOpenSettings}
          >
            <IconSettings size={15} />
          </button>
        </div>
      </header>

      {/* Zone 2: Contextual Filter Strip (Cat-Verse kit-zone-strip) */}
      {!selectedCardId && view === 'cards' && (
        <div class="kit-zone-strip tabby-sp-zone2">
          <div class="tabby-sp-filter-grid">
            <div class="tabby-sp-search">
              <IconSearch size={13} />
              <input
                type="text"
                class="tabby-sp-search-input"
                placeholder="Filter cards..."
                aria-label="Filter cards"
                value={query}
                onInput={(e) => setQuery((e.target as HTMLInputElement).value)}
              />
              {query && (
                <button
                  type="button"
                  class="tabby-search-clear"
                  aria-label="Clear search"
                  onClick={() => setQuery('')}
                >
                  <IconClose size={11} />
                </button>
              )}
            </div>

            {workspaceOptions.length > 0 && (
              <FilterCombobox
                value={workspaceFilter}
                options={workspaceOptions}
                placeholder="All projects"
                emptyOptionLabel="All projects"
                ariaLabel="Filter by project"
                compact
                active={Boolean(workspaceFilter)}
                onChange={setWorkspaceFilter}
              />
            )}
          </div>

          {checkedIds.size > 0 && (
            <div class="tabby-sp-selection-bar">
              <span class="tabby-sp-selection-count">
                {checkedIds.size} {checkedIds.size === 1 ? 'card' : 'cards'} selected
              </span>
              <button
                type="button"
                class="kit-btn kit-btn-ghost tabby-xs-btn"
                onClick={() => setCheckedIds(new Set())}
              >
                Clear
              </button>
            </div>
          )}
        </div>
      )}

      {/* Zone 3: Stage (Cat-Verse kit-zone-stage) */}
      <main class="kit-zone-stage tabby-sp-body">
        {syncError && (
          <div class="kit-notice-banner kit-notice-banner-warning" role="status">
            <span class="kit-notice-banner-text">Live updates paused: {syncError}</span>
            <div class="kit-notice-banner-actions">
              <button type="button" class="kit-btn kit-notice-banner-btn" onClick={onReconnect}>
                <IconRefresh size={13} />
                <span>Reconnect</span>
              </button>
            </div>
          </div>
        )}
        {bootError && (
          <div class="kit-notice-banner kit-notice-banner-danger" role="alert">
            <span class="kit-notice-banner-text">{bootError}</span>
            <div class="kit-notice-banner-actions">
              <button type="button" class="kit-btn kit-notice-banner-btn" onClick={onReconnect}>
                Retry
              </button>
            </div>
          </div>
        )}
        {selectedCardId ? (
          <div class="tabby-sp-detail">
            <div class="tabby-sp-detail-nav">
              <button
                type="button"
                class="kit-btn kit-btn-ghost tabby-sm-btn"
                onClick={() => {
                  setMoveOpen(false);
                  setRejectOpen(false);
                  onSelectCard(null);
                }}
              >
                <span style="display:inline-flex;transform:rotate(180deg)">
                  <IconArrowRight size={13} />
                </span>
                <span>Back</span>
              </button>
              {detailCard && (
                <button
                  type="button"
                  class={`tabby-paired-toggle${detailCard.paired ? ' is-paired' : ''}`}
                  disabled={busyKey !== null}
                  data-kit-tooltip="Automatic columns skip paired cards"
                  onClick={() =>
                    void handleTogglePairingWithGuard(detailCard.id, !detailCard.paired)
                  }
                >
                  {detailCard.paired ? 'Paired' : 'Auto'}
                </button>
              )}
            </div>

            {cardLoading && !detailCard ? (
              <div class="tabby-sp-empty">Loading {selectedCardId}...</div>
            ) : detailCard ? (
              <>
                <div class="tabby-sp-detail-head">
                  <div class="tabby-sp-status-row">
                    <span class="tabby-sp-col-pill">
                      {colLabelById.get(detailCard.column) ?? detailCard.column}
                    </span>
                    {!detailCard.archived && moveColumns.length > 0 && (
                      <button
                        type="button"
                        class={`kit-btn tabby-xs-btn tabby-sp-move-trigger${moveOpen ? ' is-open' : ''}`}
                        aria-expanded={moveOpen}
                        disabled={busyKey !== null}
                        onClick={() => setMoveOpen((v) => !v)}
                      >
                        <IconArrowRight size={11} />
                        <span>Move</span>
                      </button>
                    )}
                  </div>
                  <h2 class="tabby-sp-card-title">{detailCard.title}</h2>
                  <div class="tabby-sp-meta-row">
                    {detailCard.environment?.path && (
                      <span class="tabby-sp-ws">
                        <IconFolder size={12} />
                        <span>{workspaceBasename(detailCard.environment.path)}</span>
                      </span>
                    )}
                    {detailCard.tags?.map((t) => (
                      <span key={t}>{renderTagPill({ name: t, tagMap })}</span>
                    ))}
                  </div>
                </div>

                {moveOpen && !detailCard.archived && moveColumns.length > 0 && (
                  <div class="tabby-sp-move-panel" role="region" aria-label="Move card to column">
                    <div class="tabby-sp-move-panel-head">
                      <span class="tabby-sp-move-panel-title">Move card to</span>
                      <button
                        type="button"
                        class="kit-btn kit-btn-ghost tabby-xs-btn"
                        disabled={busyKey !== null}
                        onClick={() => setMoveOpen(false)}
                      >
                        Cancel
                      </button>
                    </div>
                    <div class="tabby-sp-move-options">
                      {moveColumns.map((col) => {
                        const isMovingThis = busyKey === `move:${detailCard.id}:${col.id}`;
                        return (
                          <button
                            key={col.id}
                            type="button"
                            class="kit-btn tabby-sm-btn tabby-sp-move-option"
                            disabled={busyKey !== null}
                            onClick={() => void handleQuickMove(detailCard.id, col)}
                          >
                            <IconArrowRight size={11} />
                            <span>{isMovingThis ? `Moving to ${col.label}...` : col.label}</span>
                          </button>
                        );
                      })}
                    </div>
                  </div>
                )}

                {detailRunState?.isRunning && (
                  <div class="tabby-sp-run-banner" role="status">
                    <div class="tabby-sp-run-banner-info">
                      <span class="tabby-pulse-dot" aria-hidden="true" />
                      <div class="tabby-sp-run-banner-text">
                        <strong>
                          Running in {colLabelById.get(detailRunState.columnId) ?? detailRunState.columnId}
                        </strong>
                        {detailRunState.liveRun?.last_message?.trim() && (
                          <p class="tabby-sp-run-banner-msg">{detailRunState.statusText}</p>
                        )}
                      </div>
                    </div>
                    <button
                      type="button"
                      class="kit-btn kit-btn-danger tabby-sm-btn"
                      disabled={busyKey !== null}
                      onClick={() => void handleStopRunWithGuard(detailCard.id)}
                    >
                      <IconStop size={12} />
                      <span>{busyKey === `stop:${detailCard.id}` ? 'Stopping...' : 'Stop run'}</span>
                    </button>
                  </div>
                )}

                {attentionIds.has(detailCard.id) && (
                  <div class="tabby-sp-review-bar">
                    <button
                      type="button"
                      class="kit-btn kit-btn-primary tabby-sm-btn"
                      disabled={busyKey !== null}
                      onClick={() => void handleApproveWithGuard(detailCard.id)}
                    >
                      <IconCheck size={13} />
                      <span>Approve</span>
                    </button>
                    <button
                      type="button"
                      class="kit-btn tabby-sm-btn"
                      disabled={busyKey !== null}
                      onClick={() => setRejectOpen((v) => !v)}
                    >
                      <IconClose size={13} />
                      <span>Reject</span>
                    </button>
                  </div>
                )}

                {rejectOpen && (
                  <div class="tabby-sp-reject-box">
                    <textarea
                      class="kit-input tabby-textarea"
                      rows={2}
                      placeholder="Why are you sending this card back?"
                      value={rejectReason}
                      onInput={(e) => setRejectReason((e.target as HTMLTextAreaElement).value)}
                    />
                    <div class="tabby-sp-reject-actions">
                      <button
                        type="button"
                        class="kit-btn tabby-sm-btn"
                        onClick={() => setRejectOpen(false)}
                      >
                        Cancel
                      </button>
                      <button
                        type="button"
                        class="kit-btn kit-btn-danger tabby-sm-btn"
                        disabled={!rejectReason.trim() || busyKey !== null}
                        onClick={() => void handleConfirmReject(detailCard.id)}
                      >
                        Send back
                      </button>
                    </div>
                  </div>
                )}

                <div class="tabby-sp-tabs" role="tablist" aria-label="Card sections">
                  <button
                    ref={(el) => {
                      detailTabRefs.current.attachments = el;
                    }}
                    type="button"
                    role="tab"
                    id="tabby-sp-tab-attachments"
                    tabIndex={detailTab === 'attachments' ? 0 : -1}
                    aria-selected={detailTab === 'attachments'}
                    aria-controls={
                      detailTab === 'attachments' ? 'tabby-sp-panel-attachments' : undefined
                    }
                    class={`tabby-sp-tab${detailTab === 'attachments' ? ' is-active' : ''}`}
                    onClick={() => setDetailTab('attachments')}
                    onKeyDown={(e) => handleDetailTabKeyDown(e, 'attachments')}
                  >
                    <span>Attachments</span>
                    {detailAttachmentGroups.length > 0 && (
                      <span class="tabby-sp-tab-count">{detailAttachmentGroups.length}</span>
                    )}
                  </button>
                  <button
                    ref={(el) => {
                      detailTabRefs.current.highlights = el;
                    }}
                    type="button"
                    role="tab"
                    id="tabby-sp-tab-highlights"
                    tabIndex={detailTab === 'highlights' ? 0 : -1}
                    aria-selected={detailTab === 'highlights'}
                    aria-controls={
                      detailTab === 'highlights' ? 'tabby-sp-panel-highlights' : undefined
                    }
                    class={`tabby-sp-tab${detailTab === 'highlights' ? ' is-active' : ''}`}
                    onClick={() => setDetailTab('highlights')}
                    onKeyDown={(e) => handleDetailTabKeyDown(e, 'highlights')}
                  >
                    <span>Highlights</span>
                    {detailHighlights.length > 0 && (
                      <span class="tabby-sp-tab-count">{detailHighlights.length}</span>
                    )}
                  </button>
                  <button
                    ref={(el) => {
                      detailTabRefs.current.spec = el;
                    }}
                    type="button"
                    role="tab"
                    id="tabby-sp-tab-spec"
                    tabIndex={detailTab === 'spec' ? 0 : -1}
                    aria-selected={detailTab === 'spec'}
                    aria-controls={detailTab === 'spec' ? 'tabby-sp-panel-spec' : undefined}
                    class={`tabby-sp-tab${detailTab === 'spec' ? ' is-active' : ''}`}
                    onClick={() => setDetailTab('spec')}
                    onKeyDown={(e) => handleDetailTabKeyDown(e, 'spec')}
                  >
                    <span>Spec</span>
                  </button>
                </div>

                {detailTab === 'attachments' && detailAttachmentGroups.length === 0 && (
                  <div
                    id="tabby-sp-panel-attachments"
                    role="tabpanel"
                    aria-labelledby="tabby-sp-tab-attachments"
                    class="tabby-sp-tab-panel"
                  >
                    <p class="tabby-sp-muted">No attachments yet.</p>
                  </div>
                )}

                {(() => {
                  const showAttachmentsPanel =
                    detailTab === 'attachments' && detailAttachmentGroups.length > 0;
                  return (
                    <div
                      id={showAttachmentsPanel ? 'tabby-sp-panel-attachments' : undefined}
                      role={showAttachmentsPanel ? 'tabpanel' : undefined}
                      aria-labelledby={
                        showAttachmentsPanel ? 'tabby-sp-tab-attachments' : undefined
                      }
                      class={showAttachmentsPanel ? 'tabby-sp-tab-panel' : undefined}
                      style={showAttachmentsPanel ? undefined : { display: 'contents' }}
                    >
                      <AttachmentsSection
                        client={client}
                        cardId={detailCard.id}
                        groups={detailAttachmentGroups}
                        previewRequest={previewRequest}
                        onPreviewChange={setPreviewRequest}
                        lightboxUrl={lightboxUrl}
                        onLightboxChange={setLightboxUrl}
                        onMarkdownClick={handleMarkdownClick}
                        onNotify={onNotify}
                        compact
                        hideTitle
                        hideGallery={detailTab !== 'attachments'}
                      />
                    </div>
                  );
                })()}

                {detailTab === 'highlights' && (
                  <div
                    id="tabby-sp-panel-highlights"
                    role="tabpanel"
                    aria-labelledby="tabby-sp-tab-highlights"
                    class="tabby-sp-tab-panel tabby-sp-highlights"
                  >
                    <form
                      class="tabby-sp-comment-form"
                      onSubmit={(e) => void handlePostComment(e, detailCard.id)}
                    >
                      <textarea
                        class="kit-input tabby-textarea tabby-sp-comment-input"
                        rows={2}
                        placeholder="Add a comment... (⌘↵ posts)"
                        aria-label="Add a comment"
                        value={commentDraft}
                        disabled={busyKey !== null}
                        onInput={(e) => setCommentDraft((e.target as HTMLTextAreaElement).value)}
                        onKeyDown={(e) => {
                          if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                            e.preventDefault();
                            void handlePostComment(e, detailCard.id);
                          }
                        }}
                      />
                      <div class="tabby-sp-comment-actions">
                        <button
                          type="submit"
                          class="kit-btn kit-btn-primary tabby-sm-btn"
                          disabled={!commentDraft.trim() || busyKey !== null}
                        >
                          {busyKey === `comment:${detailCard.id}` ? 'Posting...' : 'Post comment'}
                        </button>
                      </div>
                    </form>

                    {detailHighlights.length > 0 ? (
                      <ol class="tabby-sp-highlight-list" aria-label="Highlights">
                        {detailHighlights.map((ev) => {
                          const badge = getHighlightBadge(ev.kind);
                          return (
                            <li key={ev.id} class="tabby-sp-highlight-item">
                              <div class="tabby-sp-highlight-head">
                                <span class="tabby-sp-highlight-actor">
                                  {formatHighlightActor(ev)}
                                </span>
                                {badge && (
                                  <span class={`tabby-sp-highlight-badge tone-${badge.tone}`}>
                                    {badge.label}
                                  </span>
                                )}
                                {ev.from_col && ev.to_col && (
                                  <span class="tabby-sp-highlight-move">
                                    {colLabelById.get(ev.from_col) ?? ev.from_col} &rarr;{' '}
                                    {colLabelById.get(ev.to_col) ?? ev.to_col}
                                  </span>
                                )}
                                <span class="tabby-sp-highlight-time">
                                  {formatTimestamp(ev.timestamp)}
                                </span>
                              </div>
                              {ev.body && (
                                <div
                                  class="md tabby-sp-highlight-body"
                                  onClick={handleMarkdownClick}
                                  // biome-ignore lint/security/noDangerouslySetInnerHtml: sanitized by renderMarkdown
                                  dangerouslySetInnerHTML={{ __html: renderMarkdown(ev.body) }}
                                />
                              )}
                              {ev.media && ev.media.length > 0 && (
                                <div class="tabby-event-media">
                                  {ev.media.map((m) => (
                                    <button
                                      key={m.blob_id}
                                      type="button"
                                      class="tabby-event-media-chip"
                                      data-kit-tooltip={`Preview ${m.file_name}`}
                                      onClick={() => handlePreviewEventMedia(m)}
                                    >
                                      <IconPaperclip size={12} />
                                      <span>{m.file_name}</span>
                                      <span class="tabby-media-size">
                                        {formatBytes(m.size_bytes)}
                                      </span>
                                    </button>
                                  ))}
                                </div>
                              )}
                            </li>
                          );
                        })}
                      </ol>
                    ) : (
                      <p class="tabby-sp-muted">No highlights yet.</p>
                    )}
                  </div>
                )}

                {detailTab === 'spec' && (
                  <div
                    id="tabby-sp-panel-spec"
                    role="tabpanel"
                    aria-labelledby="tabby-sp-tab-spec"
                    class="tabby-sp-tab-panel"
                  >
                    {detailHtml ? (
                      <div
                        class="md tabby-sp-markdown"
                        onClick={handleMarkdownClick}
                        // biome-ignore lint/security/noDangerouslySetInnerHtml: sanitized by renderMarkdown
                        dangerouslySetInnerHTML={{ __html: detailHtml }}
                      />
                    ) : (
                      <p class="tabby-sp-muted">No description yet.</p>
                    )}
                  </div>
                )}
              </>
            ) : (
              <div class="tabby-sp-empty">Card not found.</div>
            )}
          </div>
        ) : view === 'prompts' && showPrompts ? (
          <div class="tabby-sp-prompts">
            {promptEditor !== 'closed' ? (
              <PromptEditorForm
                key={promptEditor === 'new' ? 'new' : promptEditor.edit.name}
                mode={promptEditor}
                prompts={prompts}
                compact
                onSave={onSavePrompt}
                onDelete={onDeletePrompt}
                onCancel={() => setPromptEditor('closed')}
              />
            ) : (
              <>
                <div class="tabby-sp-prompt-head">
                  <p class="tabby-sp-muted">{PROMPTS_HINT}</p>
                  <button
                    type="button"
                    class="kit-btn kit-btn-primary tabby-sm-btn"
                    onClick={openNewPrompt}
                  >
                    <IconPlus size={13} />
                    <span>New prompt</span>
                  </button>
                </div>

                {prompts.length === 0 ? (
                  <div class="tabby-sp-empty">
                    No prompts saved yet. Click New prompt to add one.
                  </div>
                ) : (
                  prompts.map((p) => (
                    <article key={p.name} class="tabby-sp-prompt-card">
                      <div class="tabby-sp-prompt-head-row">
                        <span class="tabby-sp-prompt-title">{p.name}</span>
                        <button
                          type="button"
                          class="kit-btn kit-btn-ghost tabby-xs-btn"
                          onClick={() => openEditPrompt(p)}
                        >
                          Edit
                        </button>
                      </div>
                      <p class="tabby-sp-prompt-body">{p.body}</p>
                      <div class="tabby-sp-prompt-actions">
                        {client.canUpdateModelContext() && (
                          <button
                            type="button"
                            class="kit-btn tabby-sm-btn"
                            disabled={busyKey !== null}
                            onClick={() => void handleAttachPrompt(p)}
                          >
                            <IconPaperclip size={13} />
                            <span>Attach</span>
                          </button>
                        )}
                        {client.canSendMessage() && (
                          <button
                            type="button"
                            class="kit-btn kit-btn-primary tabby-sm-btn"
                            disabled={busyKey !== null}
                            onClick={() => void handleSendPrompt(p)}
                          >
                            <IconSend size={13} />
                            <span>Send</span>
                          </button>
                        )}
                      </div>
                    </article>
                  ))
                )}
              </>
            )}
          </div>
        ) : (
          <div class="tabby-sp-lanes">
            {renderSwimlane('attention', 'Needs Attention', lanes.attentionCards)}
            {renderSwimlane(
              'paired',
              'Paired',
              lanes.pairedCards,
              'No active paired cards.',
            )}
            {renderSwimlane(
              'board',
              'Board',
              lanes.boardCards,
              'No matching cards.',
            )}
          </div>
        )}
      </main>

      {/* Zone 4: Permanent Cat-Verse Host AI Agent Dock (kit-zone-dock) */}
      {client.canPairWithChat() && (Boolean(selectedCardId) || view === 'cards' || !showPrompts) && (
        <div class="tabby-sp-dock-wrap">
          {attachedLabel && (
            <div class="tabby-sp-attached-banner" role="status">
              <span class="tabby-sp-attached-text">Attached: {attachedLabel}</span>
              <button
                type="button"
                class="kit-btn kit-btn-ghost tabby-xs-btn"
                disabled={busyKey !== null}
                onClick={() => void handleClearAttached()}
              >
                Clear
              </button>
            </div>
          )}

          <footer class="kit-zone-dock tabby-sp-dock" aria-label="Host AI agent dock">
            <input
              type="text"
              class="kit-input tabby-sp-dock-input"
              placeholder={
                detailCard
                  ? `Ask Antigravity about ${detailCard.id}... (⌘↵ sends)`
                  : checkedCards.length > 0
                    ? `Ask about ${checkedCards.length} selected ${checkedCards.length === 1 ? 'card' : 'cards'}... (⌘↵ sends)`
                    : 'Select cards to attach or send... (⌘↵ sends)'
              }
              aria-label="Message for Host AI"
              value={dockInput}
              disabled={busyKey !== null || dockTargetCards.length === 0}
              onInput={(e) => setDockInput((e.target as HTMLInputElement).value)}
              onKeyDown={handleDockKeyDown}
            />

            {client.canUpdateModelContext() && (
              <button
                type="button"
                class="kit-btn tabby-sp-dock-btn"
                disabled={busyKey !== null || dockTargetCards.length === 0}
                data-kit-tooltip="Attach selected card context to your next message"
                data-kit-tooltip-kbd="⇧⌘↵"
                onClick={() => void handleAttachCards(dockTargetCards, dockInput)}
              >
                <IconPaperclip size={14} />
                <span>
                  {checkedCards.length > 1 && !detailCard
                    ? `Attach (${checkedCards.length})`
                    : 'Attach'}
                </span>
              </button>
            )}

            {client.canSendMessage() && (
              <button
                type="button"
                class="kit-btn kit-btn-primary tabby-sp-dock-btn"
                disabled={busyKey !== null || dockTargetCards.length === 0}
                data-kit-tooltip="Send selected cards and message to Host AI"
                data-kit-tooltip-kbd="⌘↵"
                onClick={() => void handleSendCards(dockTargetCards, dockInput, !detailCard)}
              >
                <IconSend size={14} />
                <span>
                  {busyKey === 'send'
                    ? 'Sending...'
                    : checkedCards.length > 1 && !detailCard
                      ? `Send (${checkedCards.length})`
                      : 'Send'}
                </span>
              </button>
            )}
          </footer>
        </div>
      )}
    </div>
  );
}
