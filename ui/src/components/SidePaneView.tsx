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
import { useEffect, useMemo, useState } from 'preact/hooks';
import wordmarkUrl from '../assets/wordmark.png';
import {
  IconArrowRight,
  IconCheck,
  IconClose,
  IconFolder,
  IconPaperclip,
  IconPlus,
  IconRefresh,
  IconSearch,
  IconSend,
  IconSettings,
} from '../icons';
import { renderMarkdown } from '../markdown';
import type { TabbyClient } from '../mcp';
import { buildTagMap, renderTagPill } from '../tags';
import {
  workspaceBasename,
  type AttentionItem,
  type Board,
  type Card,
  type CardSummary,
  type PromptDef,
  type TagDef,
} from '../types';
import { FilterCombobox } from './FilterCombobox';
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
  selectedCardId: string | null;
  selectedCard: Card | null;
  cardLoading: boolean;
  syncError: string | null;
  bootError: string | null;
  onReconnect: () => void;
  onSelectCard: (cardId: string | null) => void;
  onOpenSettings: () => void;
  onOpenNewCard: () => void;
  onApproveCard: (cardId: string) => Promise<void>;
  onRejectCard: (cardId: string, reason: string) => Promise<boolean>;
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

export function SidePaneView({
  client,
  board,
  cards,
  prompts,
  showPrompts,
  tags,
  attention,
  selectedCardId,
  selectedCard,
  cardLoading,
  syncError,
  bootError,
  onReconnect,
  onSelectCard,
  onOpenSettings,
  onOpenNewCard,
  onApproveCard,
  onRejectCard,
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

  // Detail reject inline composer.
  const [rejectOpen, setRejectOpen] = useState(false);
  const [rejectReason, setRejectReason] = useState('');

  // Prompts drawer editor state.
  const [promptEditor, setPromptEditor] = useState<'closed' | 'new' | { edit: string }>('closed');
  const [promptName, setPromptName] = useState('');
  const [promptBody, setPromptBody] = useState('');
  const [promptError, setPromptError] = useState<string | null>(null);
  const [confirmDeletePrompt, setConfirmDeletePrompt] = useState(false);
  const [lightboxUrl, setLightboxUrl] = useState<string | null>(null);

  useEffect(() => {
    if (!showPrompts && view === 'prompts') {
      setView('cards');
    }
  }, [showPrompts, view]);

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

  const openNewPrompt = () => {
    setPromptName('');
    setPromptBody('');
    setPromptError(null);
    setConfirmDeletePrompt(false);
    setPromptEditor('new');
  };

  const openEditPrompt = (prompt: PromptDef) => {
    setPromptName(prompt.name);
    setPromptBody(prompt.body);
    setPromptError(null);
    setConfirmDeletePrompt(false);
    setPromptEditor({ edit: prompt.name });
  };

  const handleSavePromptForm = async (e: Event) => {
    e.preventDefault();
    const trimmedName = promptName.trim();
    const trimmedBody = promptBody.trim();
    if (!trimmedName) {
      setPromptError('Enter a prompt name.');
      return;
    }
    const previousName = typeof promptEditor === 'object' ? promptEditor.edit : undefined;
    const duplicate = prompts.some((p) => {
      if (previousName && p.name.toLowerCase() === previousName.toLowerCase()) return false;
      return p.name.toLowerCase() === trimmedName.toLowerCase();
    });
    if (duplicate) {
      setPromptError(`Prompt "${trimmedName}" already exists.`);
      return;
    }
    if (!trimmedBody) {
      setPromptError('Enter prompt text.');
      return;
    }
    setBusyKey('save-prompt');
    setPromptError(null);
    try {
      await onSavePrompt({
        name: trimmedName,
        body: trimmedBody,
        previous_name: previousName,
      });
      setPromptEditor('closed');
    } catch (err) {
      setPromptError(err instanceof Error ? err.message : 'Could not save prompt.');
    } finally {
      setBusyKey(null);
    }
  };

  const handleDeleteCurrentPrompt = async (name: string) => {
    if (!confirmDeletePrompt) {
      setConfirmDeletePrompt(true);
      return;
    }
    setBusyKey('delete-prompt');
    setPromptError(null);
    try {
      await onDeletePrompt(name);
      setConfirmDeletePrompt(false);
      setPromptEditor('closed');
    } catch (err) {
      setPromptError(err instanceof Error ? err.message : 'Could not delete prompt.');
    } finally {
      setBusyKey(null);
    }
  };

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

  const handleMarkdownClick = (e: MouseEvent) => {
    const target = e.target as HTMLElement | null;
    if (!target) return;
    const imgBtn = target.closest<HTMLElement>('[data-lightbox]');
    if (imgBtn) {
      e.preventDefault();
      const src = imgBtn.getAttribute('data-lightbox');
      if (src) setLightboxUrl(src);
      return;
    }
    const anchor = target.closest<HTMLAnchorElement>('a[href]');
    if (anchor) {
      const href = anchor.getAttribute('href') ?? '';
      if (/^https?:\/\//i.test(href)) {
        e.preventDefault();
        void client
          .openExternalLink(href)
          .then((opened) => {
            if (!opened) {
              onNotify('info', `External links are disabled in this view. Copy URL: ${href}`);
            }
          })
          .catch((err) =>
            onNotify(
              'danger',
              err instanceof Error ? err.message : 'Could not open external link.',
            ),
          );
      }
    }
  };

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
    return (
      <div key={c.id} class={`tabby-sp-row${checked ? ' is-checked' : ''}`}>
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
    );
  };

  const renderSwimlane = (
    key: 'attention' | 'paired' | 'board',
    title: string,
    items: CardSummary[],
    emptyHint?: string,
  ) => {
    const expanded = openLanes[key];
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
          <button
            type="button"
            class="kit-btn kit-btn-ghost kit-btn-icon"
            aria-label="New card"
            data-kit-tooltip="New card"
            onClick={onOpenNewCard}
          >
            <IconPlus size={15} />
          </button>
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
                  <span class="tabby-sp-col-pill">
                    {colLabelById.get(detailCard.column) ?? detailCard.column}
                  </span>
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
              </>
            ) : (
              <div class="tabby-sp-empty">Card not found.</div>
            )}
          </div>
        ) : view === 'prompts' && showPrompts ? (
          <div class="tabby-sp-roles">
            {promptEditor !== 'closed' ? (
              <form
                class="tabby-sp-role-card"
                onSubmit={(e) => void handleSavePromptForm(e)}
                noValidate
              >
                <div class="tabby-sp-role-head">
                  <span class="tabby-sp-role-title">
                    {promptEditor === 'new' ? 'New prompt' : `Edit ${promptEditor.edit}`}
                  </span>
                  <button
                    type="button"
                    class="kit-btn kit-btn-ghost tabby-sm-btn"
                    disabled={busyKey !== null}
                    onClick={() => setPromptEditor('closed')}
                  >
                    Back
                  </button>
                </div>

                {promptError && (
                  <div class="kit-notice-banner kit-notice-banner-danger" role="alert">
                    <span class="kit-notice-banner-text">{promptError}</span>
                  </div>
                )}

                <label class="kit-field">
                  <span class="kit-label">Name *</span>
                  <input
                    type="text"
                    class="kit-input"
                    placeholder="e.g. PO: Game Studio"
                    value={promptName}
                    disabled={busyKey !== null}
                    required
                    onInput={(e) => {
                      setPromptName((e.target as HTMLInputElement).value);
                      if (promptError) setPromptError(null);
                    }}
                  />
                </label>

                <label class="kit-field">
                  <span class="kit-label">Prompt *</span>
                  <textarea
                    class="kit-input tabby-textarea"
                    rows={6}
                    placeholder="Write a reusable prompt to send or attach to the current chat."
                    value={promptBody}
                    disabled={busyKey !== null}
                    required
                    onInput={(e) => {
                      setPromptBody((e.target as HTMLTextAreaElement).value);
                      if (promptError) setPromptError(null);
                    }}
                  />
                </label>

                <div class="tabby-sp-role-actions">
                  {promptEditor !== 'new' && (
                    <button
                      type="button"
                      class="kit-btn kit-btn-danger tabby-sm-btn"
                      disabled={busyKey !== null}
                      onClick={() => void handleDeleteCurrentPrompt(promptEditor.edit)}
                    >
                      {confirmDeletePrompt ? 'Confirm delete?' : 'Delete'}
                    </button>
                  )}
                  <button
                    type="button"
                    class="kit-btn tabby-sm-btn"
                    disabled={busyKey !== null}
                    onClick={() => {
                      setConfirmDeletePrompt(false);
                      setPromptEditor('closed');
                    }}
                  >
                    Cancel
                  </button>
                  <button
                    type="submit"
                    class="kit-btn kit-btn-primary tabby-sm-btn"
                    disabled={busyKey !== null}
                  >
                    {busyKey === 'save-prompt' ? 'Saving...' : 'Save'}
                  </button>
                </div>
              </form>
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
                    <article key={p.name} class="tabby-sp-role-card">
                      <div class="tabby-sp-role-head">
                        <span class="tabby-sp-role-title">{p.name}</span>
                        <button
                          type="button"
                          class="kit-btn kit-btn-ghost tabby-xs-btn"
                          onClick={() => openEditPrompt(p)}
                        >
                          Edit
                        </button>
                      </div>
                      <p class="tabby-sp-role-brief">{p.body}</p>
                      <div class="tabby-sp-role-actions">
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
      {lightboxUrl && (
        <div
          class="tabby-lightbox-backdrop"
          role="dialog"
          aria-modal="true"
          aria-label="Image preview"
          onClick={() => setLightboxUrl(null)}
        >
          <img
            src={lightboxUrl}
            alt="Preview"
            class="tabby-lightbox-img"
            onClick={(e) => e.stopPropagation()}
          />
          <button
            type="button"
            class="kit-btn kit-btn-icon tabby-lightbox-close"
            aria-label="Close image preview"
            onClick={() => setLightboxUrl(null)}
          >
            <IconClose size={16} />
          </button>
        </div>
      )}
    </div>
  );
}
