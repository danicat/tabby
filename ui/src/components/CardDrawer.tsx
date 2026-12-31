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
import { useCallback, useEffect, useMemo, useRef, useState } from 'preact/hooks';
import {
  IconAlert,
  IconArchive,
  IconArrowRight,
  IconCheck,
  IconClose,
  IconEdit,
  IconPaperclip,
  IconRefresh,
  IconRestore,
  IconStop,
  IconTerminal,
  IconTrash,
} from '../icons';
import { renderMarkdown } from '../markdown';
import { TabbyClient, ToolError } from '../mcp';
import { canonicalAttachmentKey } from '../attachments';
import { buildTagMap, renderTagPill } from '../tags';
import {
  workspaceBasename,
  type ArchiveOutcome,
  type Board,
  type Card,
  type CardEnvironment,
  type CardSummary,
  type Column,
  type DiscoveredWorkspace,
  type FactStrip,
  type LiveRun,
  type MediaRef,
  type QueryRunsPayload,
  type TagDef,
} from '../types';
import type { ConfirmRequest } from './ConfirmDialog';
import { DependencyPicker } from './DependencyPicker';
import { createMarkdownClickHandler } from './markdownInteraction';
import { RunInspector, type RunInspectorTab } from './RunInspector';
import { GitGateStatusNotice, WorkspaceBadge } from './SharedControls';
import { TagPicker } from './TagPicker';
import { WorkspaceSelect } from './WorkspaceSelect';
import { FilterCombobox } from './FilterCombobox';
import { ActivityFeed, formatTimestamp } from './drawer/ActivityFeed';
import {
  AttachmentsSection,
  groupCardAttachments,
  type PreviewRequest,
} from './drawer/AttachmentsSection';
import {
  createPendingItems,
  extractClipboardFiles,
  PendingFilesStrip,
  revokePendingItems,
  uploadPendingFiles,
  type PendingFileItem,
} from './drawer/PendingFilesStrip';

interface CardDrawerProps {
  client: TabbyClient;
  board: Board;
  allCards: CardSummary[];
  workspaces: DiscoveredWorkspace[];
  tags: TagDef[];
  knownTags: string[];
  card: Card | null;
  loading: boolean;
  liveRun: LiveRun | null;
  retryTarget: { id: string; label: string } | null;
  selectedTag: string;
  onSelectCard: (cardId: string) => void;
  onTagClick: (tag: string) => void;
  onClose: () => void;
  onReloadCard: (cardId: string) => Promise<void>;
  onRefreshBoard: () => Promise<void>;
  onFetchRunDetail: (cardId: string, runId?: string) => Promise<QueryRunsPayload>;
  onMoveCard: (
    cardId: string,
    targetColumn: Column,
    opts?: { reason?: string; mediaBlobIds?: string[] },
  ) => Promise<boolean>;
  onArchiveCard: (cardId: string, outcome: ArchiveOutcome, reason?: string) => Promise<void>;
  onRestoreCard: (cardId: string) => Promise<void>;
  onRequestConfirm: (req: ConfirmRequest) => void;
  onNotify: (tone: 'info' | 'success' | 'warning' | 'danger', message: string) => void;
  onEditingChange: (editing: boolean) => void;
}

function parseDiffStat(raw?: string): { summary: string; details: string } {
  const trimmed = (raw ?? '').trim();
  if (!trimmed) return { summary: '', details: '' };
  const lines = trimmed.split('\n').map((l) => l.trim()).filter(Boolean);
  for (let i = lines.length - 1; i >= 0; i--) {
    if (lines[i].includes('file changed') || lines[i].includes('files changed')) {
      return {
        summary: lines[i],
        details: lines.length > 1 ? lines.slice(0, i).join('\n') : '',
      };
    }
  }
  const match = trimmed.match(/(\d+\s+files?\s+changed(?:,\s+\d+\s+insertions?\(\+\))?(?:,\s+\d+\s+deletions?\(-\))?)/i);
  if (match) {
    const idx = trimmed.indexOf(match[1]);
    return {
      summary: match[1],
      details: idx > 0 ? trimmed.slice(0, idx).trim() : '',
    };
  }
  return { summary: trimmed, details: '' };
}

function FactStripPanel({ facts }: { facts: FactStrip }): JSX.Element | null {
  const [expandedGates, setExpandedGates] = useState<Set<string>>(new Set());
  const parsedDiff = useMemo(() => parseDiffStat(facts.diff_stat), [facts.diff_stat]);

  const hasContent = Boolean(
    facts.head_sha ||
      parsedDiff.summary ||
      parsedDiff.details ||
      (facts.gate_results && facts.gate_results.length > 0),
  );
  if (!hasContent) return null;

  const toggleGate = (key: string) => {
    setExpandedGates((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  return (
    <section class="tabby-fact-strip" aria-label="Execution summary">
      <div class="tabby-fact-head">
        <span class="tabby-fact-title">Execution Summary</span>
        {facts.recorded_at && (
          <span class="tabby-fact-time">{formatTimestamp(facts.recorded_at)}</span>
        )}
      </div>

      {(facts.head_sha || parsedDiff.summary) && (
        <div class="tabby-fact-meta">
          {facts.head_sha && (
            <span class="tabby-fact-sha" data-kit-tooltip={`Commit ${facts.head_sha}`}>
              Commit {facts.head_sha.slice(0, 8)}
            </span>
          )}
          {parsedDiff.summary && <span>{parsedDiff.summary}</span>}
        </div>
      )}

      {parsedDiff.details && (
        <details class="tabby-fact-details">
          <summary class="tabby-link-btn">Changed files</summary>
          <pre class="tabby-gate-output">{parsedDiff.details}</pre>
        </details>
      )}

      {facts.gate_results && facts.gate_results.length > 0 && (
        <div class="tabby-fact-gates">
          {facts.gate_results.map((gate, i) => {
            const key = `${gate.name}-${i}`;
            const isOpen = expandedGates.has(key);
            return (
              <div key={key}>
                <div class="tabby-gate-line">
                  <span
                    class={`kit-pill tabby-gate-pill ${gate.passed ? 'kit-pill-success' : 'kit-pill-danger'}`}
                  >
                    {gate.passed ? <IconCheck size={12} /> : <IconAlert size={12} />}
                    <span>{gate.name}</span>
                  </span>
                  {!gate.passed && (
                    <span class="tabby-gate-exit">Exit {gate.exit_code}</span>
                  )}
                  {gate.output_tail && (
                    <button
                      type="button"
                      class="tabby-link-btn"
                      onClick={() => toggleGate(key)}
                    >
                      {isOpen ? 'Hide output' : 'Show output'}
                    </button>
                  )}
                </div>
                {isOpen && gate.output_tail && (
                  <pre class="tabby-gate-output">{gate.output_tail}</pre>
                )}
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}

export function CardDrawer({
  client,
  board,
  allCards,
  workspaces,
  tags,
  knownTags,
  card,
  loading,
  liveRun,
  retryTarget,
  selectedTag,
  onSelectCard,
  onTagClick,
  onClose,
  onReloadCard,
  onRefreshBoard,
  onFetchRunDetail,
  onMoveCard,
  onArchiveCard,
  onRestoreCard,
  onRequestConfirm,
  onNotify,
  onEditingChange,
}: CardDrawerProps): JSX.Element | null {
  const [editing, setEditing] = useState(false);
  const [hasCommentDraft, setHasCommentDraft] = useState(false);
  const [editTitle, setEditTitle] = useState('');
  const [editDescription, setEditDescription] = useState('');
  const [editEnvironment, setEditEnvironment] = useState<CardEnvironment | null>(null);
  const [editTags, setEditTags] = useState<string[]>([]);
  const [editDependsOn, setEditDependsOn] = useState<string[]>([]);
  const [editPaired, setEditPaired] = useState(false);
  const [savingEdit, setSavingEdit] = useState(false);
  const [conflictMsg, setConflictMsg] = useState<string | null>(null);
  const [lightboxUrl, setLightboxUrl] = useState<string | null>(null);
  const [previewRequest, setPreviewRequest] = useState<PreviewRequest | null>(null);

  const [pendingMoveColId, setPendingMoveColId] = useState<string | null>(null);
  const [moveNote, setMoveNote] = useState('');
  const [moveFiles, setMoveFiles] = useState<PendingFileItem[]>([]);
  const [moveUploading, setMoveUploading] = useState<string | null>(null);
  const [submittingMove, setSubmittingMove] = useState(false);
  const moveNoteRef = useRef<HTMLTextAreaElement>(null);
  const moveFileRef = useRef<HTMLInputElement>(null);
  const moveFilesRef = useRef<PendingFileItem[]>([]);
  moveFilesRef.current = moveFiles;

  const [archiveOpen, setArchiveOpen] = useState(false);
  const [archiveOutcome, setArchiveOutcome] = useState<ArchiveOutcome>('completed');
  const [archiveReason, setArchiveReason] = useState('');
  const [submittingArchive, setSubmittingArchive] = useState(false);

  const [inspectorTab, setInspectorTab] = useState<RunInspectorTab | null>(null);

  const tagMap = useMemo(() => buildTagMap(tags), [tags]);

  const attachmentGroups = useMemo(() => groupCardAttachments(card), [card]);

  const handlePreviewAttachment = useCallback(
    (ref: MediaRef) => {
      const rawName = ref.file_name || ref.blob_id;
      const key = canonicalAttachmentKey(rawName) || rawName.trim().toLowerCase();
      const existing = attachmentGroups.find((g) => g.key === key);
      if (existing) {
        const hasBlob = existing.revisions.some((r) => r.blob_id === ref.blob_id);
        const grp = hasBlob
          ? existing
          : { ...existing, revisions: [ref, ...existing.revisions] };
        setPreviewRequest({ group: grp, blobId: ref.blob_id });
      } else {
        setPreviewRequest({
          group: {
            key,
            fileName: ref.file_name || ref.blob_id,
            latest: ref,
            revisions: [ref],
            allBlobIds: [ref.blob_id],
          },
          blobId: ref.blob_id,
        });
      }
    },
    [attachmentGroups],
  );

  useEffect(() => {
    onEditingChange(editing || hasCommentDraft || Boolean(pendingMoveColId) || archiveOpen);
    return () => onEditingChange(false);
  }, [editing, hasCommentDraft, pendingMoveColId, archiveOpen, onEditingChange]);

  useEffect(() => {
    return () => revokePendingItems(moveFilesRef.current);
  }, []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      if (lightboxUrl || previewRequest) return;
      if (archiveOpen) {
        e.preventDefault();
        setArchiveOpen(false);
        return;
      }
      if (pendingMoveColId) {
        e.preventDefault();
        setPendingMoveColId(null);
        return;
      }
      onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose, lightboxUrl, previewRequest, pendingMoveColId, archiveOpen]);

  useEffect(() => {
    setEditing(false);
    setConflictMsg(null);
    setInspectorTab(null);
    setPendingMoveColId(null);
    setMoveNote('');
    setMoveFiles((prev) => {
      revokePendingItems(prev);
      return [];
    });
    setMoveUploading(null);
    setArchiveOpen(false);
    setArchiveReason('');
    setPreviewRequest(null);
    if (moveFileRef.current) moveFileRef.current.value = '';
  }, [card?.id]);

  useEffect(() => {
    if (pendingMoveColId) {
      window.setTimeout(() => moveNoteRef.current?.focus(), 0);
    }
  }, [pendingMoveColId]);

  const pendingMoveCol = useMemo(
    () =>
      pendingMoveColId
        ? (board.columns.find((c) => c.id === pendingMoveColId) ?? null)
        : null,
    [board.columns, pendingMoveColId],
  );

  const appendMoveFiles = (files: FileList | File[]) => {
    const added = createPendingItems(files, onNotify);
    if (added.length > 0) {
      setMoveFiles((prev) => [...prev, ...added]);
    }
  };

  const handleMoveFilePick = (e: Event) => {
    const input = e.target as HTMLInputElement;
    if (input.files && input.files.length > 0) {
      appendMoveFiles(input.files);
    }
    input.value = '';
  };

  const handleRemoveMoveFile = (id: string) => {
    setMoveFiles((prev) => {
      const target = prev.find((p) => p.id === id);
      if (target?.previewUrl) URL.revokeObjectURL(target.previewUrl);
      return prev.filter((p) => p.id !== id);
    });
  };

  const handleSubmitMove = async (e: Event) => {
    e.preventDefault();
    if (!card || !pendingMoveCol || submittingMove) return;
    setSubmittingMove(true);
    try {
      const mediaBlobIds = await uploadPendingFiles(
        client,
        moveFiles,
        setMoveUploading,
      );
      const moved = await onMoveCard(card.id, pendingMoveCol, {
        reason: moveNote.trim() || undefined,
        mediaBlobIds,
      });
      if (moved) {
        setPendingMoveColId(null);
        setMoveNote('');
        setMoveFiles((prev) => {
          revokePendingItems(prev);
          return [];
        });
      }
    } catch (err) {
      onNotify(
        'danger',
        err instanceof Error ? err.message : 'Could not move card. Try again.',
      );
    } finally {
      setMoveUploading(null);
      setSubmittingMove(false);
    }
  };

  const startEdit = () => {
    if (!card) return;
    setEditTitle(card.title);
    setEditDescription(card.description ?? '');
    setEditEnvironment(card.environment ? { ...card.environment } : null);
    setEditTags([...(card.tags ?? [])]);
    setEditDependsOn([...(card.depends_on ?? [])]);
    setEditPaired(Boolean(card.paired));
    setConflictMsg(null);
    setEditing(true);
  };

  const saveEdit = async (stopRunAfter: boolean) => {
    if (!card) return;
    const title = editTitle.trim();
    if (!title) {
      onNotify('warning', 'Enter a card title before saving.');
      return;
    }
    setSavingEdit(true);
    setConflictMsg(null);
    let updated = false;
    try {
      const nextEnv: CardEnvironment = editEnvironment?.path.trim()
        ? { path: editEnvironment.path.trim(), mode: editEnvironment.mode }
        : { path: '', mode: 'worktree' };
      await client.mutateCard({
        action: 'update',
        card_id: card.id,
        base_revision: card.revision,
        title,
        description: editDescription,
        environment: nextEnv,
        tags: editTags,
        depends_on: editDependsOn,
        paired: editPaired,
        author: 'human',
        override_lease: true,
      });
      updated = true;
      if (stopRunAfter) {
        await client.mutateCard({
          action: 'cancel_run',
          card_id: card.id,
          author: 'human',
        });
      }
      setEditing(false);
      onNotify(
        'success',
        stopRunAfter
          ? `Saved changes to ${card.id} and stopped the active run.`
          : `Saved changes to ${card.id}.`,
      );
      await Promise.all([onReloadCard(card.id), onRefreshBoard()]);
    } catch (err) {
      if (updated) {
        await Promise.all([onReloadCard(card.id), onRefreshBoard()]);
      }
      if (err instanceof ToolError && err.isConflict) {
        setConflictMsg(
          'This card was updated while you were editing. Reload the latest version before saving again.',
        );
      } else {
        onNotify(
          'danger',
          err instanceof Error ? err.message : 'Could not save card changes. Try again.',
        );
      }
    } finally {
      setSavingEdit(false);
    }
  };

  const handleSaveEdit = async (e: Event) => {
    e.preventDefault();
    await saveEdit(false);
  };

  const toggleInspector = () => {
    setInspectorTab((prev) => (prev ? null : 'conversation'));
  };

  const runStageAction = async (
    action: 'cancel_run' | 'retry_run',
    tone: 'info' | 'success',
    okMsg: string,
    errMsg: string,
    column?: string,
  ) => {
    if (!card) return;
    try {
      await client.mutateCard({ action, card_id: card.id, column, author: 'human' });
      onNotify(tone, okMsg);
      await Promise.all([onReloadCard(card.id), onRefreshBoard()]);
    } catch (err) {
      onNotify('danger', err instanceof Error ? err.message : errMsg);
    }
  };

  const handleMarkdownClick = useMemo(
    () => createMarkdownClickHandler(client, onNotify, setLightboxUrl),
    [client, onNotify],
  );

  const handleDelete = () => {
    if (!card) return;
    onRequestConfirm({
      title: `Delete ${card.id}`,
      message: `Permanently delete "${card.title}" and all attached history? This cannot be undone.`,
      confirmLabel: 'Delete Permanently',
      tone: 'danger',
      onConfirm: async () => {
        await client.mutateCard({
          action: 'delete',
          card_id: card.id,
          author: 'human',
          approved: true,
        });
        onNotify('success', `Deleted ${card.id}.`);
        onClose();
        await onRefreshBoard();
      },
    });
  };

  const isRunning = Boolean(liveRun || card?.active_run);
  const currentCol = card ? board.columns.find((c) => c.id === card.column) : null;
  const wsBase = workspaceBasename(card?.environment?.path);

  return (
    <div
      class="tabby-drawer-backdrop"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <aside
        class="tabby-drawer"
        role="dialog"
        aria-modal="true"
        aria-label={card ? `Card ${card.id}` : 'Card details'}
      >
        <div class="kit-zone-header tabby-drawer-head">
          <div class="kit-zone-header-title">
            <span class="tabby-card-id">{card?.id ?? 'Loading...'}</span>
            {card && (
              <FilterCombobox
                value={pendingMoveColId ?? card.column}
                options={board.columns.map((col) => ({ value: col.id, label: col.label }))}
                placeholder="Column"
                ariaLabel="Move card to column"
                tooltip="Choose a column to move this card with an optional note"
                compact
                onChange={(nextColId) => {
                  if (nextColId === card.column) {
                    setPendingMoveColId(null);
                    return;
                  }
                  const target = board.columns.find((c) => c.id === nextColId);
                  if (target) setPendingMoveColId(target.id);
                }}
              />
            )}
          </div>

          <div class="kit-zone-header-actions tabby-drawer-actions">
            {card && isRunning && (
              <button
                type="button"
                class="kit-btn kit-btn-danger tabby-sm-btn"
                aria-label="Stop active run"
                data-kit-tooltip="Stop active automated run"
                onClick={() =>
                  void runStageAction(
                    'cancel_run',
                    'info',
                    `Stopped active run on ${card.id}.`,
                    'Could not stop the active run.',
                  )
                }
              >
                <IconStop size={12} />
                <span>Stop run</span>
              </button>
            )}
            {card && !editing && (
              <button
                type="button"
                class="kit-btn kit-btn-ghost kit-btn-icon"
                aria-label="Edit card"
                data-kit-tooltip="Edit card"
                onClick={startEdit}
              >
                <IconEdit size={15} />
              </button>
            )}
            {card && !isRunning && !card.archived && (
              <button
                type="button"
                class="kit-btn kit-btn-ghost kit-btn-icon"
                aria-label="Archive card"
                data-kit-tooltip="Archive card"
                onClick={() => {
                  setPendingMoveColId(null);
                  setArchiveOutcome(currentCol?.marks_done ? 'completed' : 'aborted');
                  setArchiveReason('');
                  setArchiveOpen((prev) => !prev);
                }}
              >
                <IconArchive size={15} />
              </button>
            )}
            {card && !isRunning && (
              <button
                type="button"
                class="kit-btn kit-btn-ghost kit-btn-icon"
                aria-label="Delete card"
                data-kit-tooltip="Delete card permanently"
                onClick={handleDelete}
              >
                <IconTrash size={15} />
              </button>
            )}
            <button
              type="button"
              class="kit-btn kit-btn-ghost kit-btn-icon"
              aria-label="Close card details"
              data-kit-tooltip="Close"
              data-kit-tooltip-kbd="Esc"
              onClick={onClose}
            >
              <IconClose size={16} />
            </button>
          </div>
        </div>

        <div class="tabby-drawer-body">
          {loading && !card && (
            <div class="tabby-drawer-loading">Loading card details...</div>
          )}

          {card && (
            <>
              {pendingMoveCol && (
                <form class="tabby-move-panel" onSubmit={handleSubmitMove}>
                  <div class="tabby-move-panel-head">
                    <span class="tabby-move-panel-label">
                      Move from <strong>{currentCol?.label ?? card.column}</strong>
                    </span>
                    <IconArrowRight size={13} />
                    <FilterCombobox
                      value={pendingMoveCol.id}
                      options={board.columns
                        .filter((c) => c.id !== card.column)
                        .map((c) => ({ value: c.id, label: c.label }))}
                      placeholder="Target column"
                      ariaLabel="Destination column"
                      compact
                      disabled={submittingMove}
                      onChange={(nextId) => {
                        if (nextId && nextId !== card.column) setPendingMoveColId(nextId);
                      }}
                    />
                  </div>

                  <textarea
                    ref={moveNoteRef}
                    class="kit-input tabby-textarea"
                    rows={3}
                    placeholder="Add an approval, rejection, or handoff note (optional; paste screenshots directly)..."
                    value={moveNote}
                    disabled={submittingMove}
                    onInput={(e) => setMoveNote((e.target as HTMLTextAreaElement).value)}
                    onPaste={(e) => {
                      const pasted = extractClipboardFiles(e);
                      if (pasted.length > 0) appendMoveFiles(pasted);
                    }}
                    onKeyDown={(e) => {
                      if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                        e.preventDefault();
                        void handleSubmitMove(e);
                      }
                    }}
                  />

                  <PendingFilesStrip
                    items={moveFiles}
                    disabled={submittingMove}
                    onRemove={handleRemoveMoveFile}
                  />

                  <div class="tabby-note-foot">
                    <div class="tabby-note-attach">
                      <input
                        ref={moveFileRef}
                        type="file"
                        multiple
                        class="tabby-file-hidden"
                        onChange={handleMoveFilePick}
                      />
                      <button
                        type="button"
                        class="kit-btn kit-btn-ghost tabby-sm-btn"
                        disabled={submittingMove}
                        data-kit-tooltip="Attach one or more files"
                        onClick={() => moveFileRef.current?.click()}
                      >
                        <IconPaperclip size={14} />
                        <span>Add attachment</span>
                      </button>
                    </div>
                    <div class="tabby-move-panel-actions">
                      <button
                        type="button"
                        class="kit-btn tabby-sm-btn"
                        disabled={submittingMove}
                        onClick={() => {
                          setPendingMoveColId(null);
                          setMoveNote('');
                          setMoveFiles((prev) => {
                            revokePendingItems(prev);
                            return [];
                          });
                        }}
                      >
                        Cancel
                      </button>
                      <button
                        type="submit"
                        class="kit-btn kit-btn-primary tabby-sm-btn"
                        disabled={submittingMove}
                      >
                        <IconArrowRight size={13} />
                        <span>
                          {moveUploading ??
                            (submittingMove
                              ? 'Moving...'
                              : `Move to ${pendingMoveCol.label}`)}
                        </span>
                      </button>
                    </div>
                  </div>
                </form>
              )}

              {archiveOpen && !card.archived && (
                <form
                  class="tabby-move-panel"
                  onSubmit={(e) => {
                    e.preventDefault();
                    if (submittingArchive) return;
                    setSubmittingArchive(true);
                    void onArchiveCard(card.id, archiveOutcome, archiveReason)
                      .then(() => {
                        setArchiveOpen(false);
                        setArchiveReason('');
                      })
                      .finally(() => setSubmittingArchive(false));
                  }}
                >
                  <div class="tabby-move-panel-head">
                    <span class="tabby-move-panel-label">
                      <strong>Archive {card.id}</strong>
                    </span>
                    <div class="tabby-activity-filter" role="radiogroup" aria-label="Archive outcome">
                      <button
                        type="button"
                        role="radio"
                        aria-checked={archiveOutcome === 'completed'}
                        class={`tabby-activity-tab${archiveOutcome === 'completed' ? ' is-active' : ''}`}
                        disabled={submittingArchive}
                        onClick={() => setArchiveOutcome('completed')}
                      >
                        Completed
                      </button>
                      <button
                        type="button"
                        role="radio"
                        aria-checked={archiveOutcome === 'aborted'}
                        class={`tabby-activity-tab${archiveOutcome === 'aborted' ? ' is-active' : ''}`}
                        disabled={submittingArchive}
                        onClick={() => setArchiveOutcome('aborted')}
                      >
                        Aborted
                      </button>
                    </div>
                  </div>
                  <input
                    type="text"
                    class="kit-input"
                    placeholder="Optional archive note..."
                    value={archiveReason}
                    disabled={submittingArchive}
                    onInput={(e) => setArchiveReason((e.target as HTMLInputElement).value)}
                  />
                  <div class="tabby-note-foot">
                    <span />
                    <div class="tabby-move-panel-actions">
                      <button
                        type="button"
                        class="kit-btn tabby-sm-btn"
                        disabled={submittingArchive}
                        onClick={() => setArchiveOpen(false)}
                      >
                        Cancel
                      </button>
                      <button
                        type="submit"
                        class="kit-btn kit-btn-primary tabby-sm-btn"
                        disabled={submittingArchive}
                      >
                        <IconArchive size={13} />
                        <span>{submittingArchive ? 'Archiving...' : 'Archive Card'}</span>
                      </button>
                    </div>
                  </div>
                </form>
              )}

              {card.archived && (
                <div class="tabby-archived-banner" role="status">
                  <div class="tabby-archived-banner-text">
                    <IconArchive size={14} />
                    <span
                      class={`tabby-outcome-pill is-${card.archive_outcome ?? (currentCol?.marks_done ? 'completed' : 'aborted')}`}
                    >
                      {(card.archive_outcome ?? (currentCol?.marks_done ? 'completed' : 'aborted')) === 'completed'
                        ? 'Completed'
                        : 'Aborted'}
                    </span>
                    <span>
                      Archived{card.archived_at ? ` ${formatTimestamp(card.archived_at)}` : ''}
                    </span>
                  </div>
                  <button
                    type="button"
                    class="kit-btn kit-btn-primary tabby-sm-btn"
                    onClick={() => void onRestoreCard(card.id)}
                  >
                    <IconRestore size={13} />
                    <span>Restore to board</span>
                  </button>
                </div>
              )}

              {card.fact_strip && <FactStripPanel facts={card.fact_strip} />}

              {isRunning && (
                <div class="tabby-run-banner">
                  <div class="tabby-run-banner-info">
                    <span class="tabby-pulse-dot" aria-hidden="true" />
                    <div>
                      <strong>Running in {currentCol?.label ?? card.column}</strong>
                      {liveRun?.last_message && (
                        <p class="tabby-run-banner-msg">{liveRun.last_message}</p>
                      )}
                    </div>
                  </div>
                  <div class="tabby-run-banner-btns">
                    <button
                      type="button"
                      aria-expanded={Boolean(inspectorTab)}
                      class={`kit-btn tabby-sm-btn${inspectorTab ? ' is-active' : ''}`}
                      onClick={toggleInspector}
                    >
                      <IconTerminal size={13} />
                      <span>Details</span>
                    </button>
                    <button
                      type="button"
                      class="kit-btn kit-btn-danger tabby-sm-btn"
                      onClick={() =>
                        void runStageAction(
                          'cancel_run',
                          'info',
                          `Stopped active run on ${card.id}.`,
                          'Could not stop the active run.',
                        )
                      }
                    >
                      <IconStop size={12} />
                      <span>Stop run</span>
                    </button>
                  </div>
                </div>
              )}

              {!isRunning && (
                <div class="tabby-run-controls-row">
                  {currentCol?.mode === 'automatic' && card.escalated && retryTarget && (
                    <button
                      type="button"
                      class="kit-btn kit-btn-primary tabby-sm-btn"
                      data-kit-tooltip={`Reset retries and send back to ${retryTarget.label}`}
                      onClick={() =>
                        void runStageAction(
                          'retry_run',
                          'success',
                          `Sent ${card.id} back to ${retryTarget.label}.`,
                          'Could not send the card back.',
                          retryTarget.id,
                        )
                      }
                    >
                      <IconRestore size={13} />
                      <span>Send back to {retryTarget.label}</span>
                    </button>
                  )}
                  {currentCol?.mode === 'automatic' && (
                    <button
                      type="button"
                      class="kit-btn tabby-sm-btn"
                      data-kit-tooltip="Reset retries and run this stage again"
                      onClick={() =>
                        void runStageAction(
                          'retry_run',
                          'success',
                          `Queued ${card.id} to run again.`,
                          'Could not retry the stage.',
                          card.column,
                        )
                      }
                    >
                      <IconRefresh size={13} />
                      <span>Retry Stage</span>
                    </button>
                  )}
                  <button
                    type="button"
                    aria-expanded={Boolean(inspectorTab)}
                    class={`kit-btn kit-btn-ghost tabby-sm-btn${inspectorTab ? ' is-active' : ''}`}
                    onClick={toggleInspector}
                  >
                    <IconTerminal size={13} />
                    <span>Details</span>
                  </button>
                </div>
              )}

              {inspectorTab && (
                <RunInspector
                  cardId={card.id}
                  runId={liveRun?.run_id ?? card.active_run?.run_id}
                  live={isRunning}
                  activeTab={inspectorTab}
                  onChangeTab={setInspectorTab}
                  onFetchDetail={onFetchRunDetail}
                />
              )}

              {editing ? (
                <form class="tabby-edit-form" onSubmit={handleSaveEdit}>
                  {conflictMsg && (
                    <div class="kit-status kit-status-error tabby-conflict-box">
                      <p>{conflictMsg}</p>
                      <button
                        type="button"
                        class="kit-btn tabby-sm-btn"
                        onClick={async () => {
                          try {
                            await onReloadCard(card.id);
                            setConflictMsg(null);
                            setEditing(false);
                          } catch (err) {
                            onNotify(
                              'danger',
                              err instanceof Error
                                ? err.message
                                : 'Could not reload card details.',
                            );
                          }
                        }}
                      >
                        Reload Latest Card
                      </button>
                    </div>
                  )}

                  <label class="kit-field">
                    <span class="kit-label">Title</span>
                    <input
                      type="text"
                      class="kit-input"
                      value={editTitle}
                      required
                      disabled={savingEdit}
                      onInput={(e) => setEditTitle((e.target as HTMLInputElement).value)}
                    />
                  </label>

                  <div class="kit-field">
                    <span class="kit-label">Environment</span>
                    <WorkspaceSelect
                      value={editEnvironment}
                      workspaces={workspaces}
                      disabled={savingEdit}
                      onChange={setEditEnvironment}
                    />
                  </div>

                  <label class="tabby-settings-toggle-row">
                    <input
                      type="checkbox"
                      class="tabby-inline-checkbox"
                      checked={editPaired}
                      disabled={savingEdit}
                      onChange={(e) => setEditPaired((e.target as HTMLInputElement).checked)}
                    />
                    <span class="tabby-settings-toggle-copy">
                      <span class="kit-label">Paired task</span>
                      <span class="tabby-muted-text">Skipped by automatic columns.</span>
                    </span>
                  </label>

                  <div class="kit-field">
                    <span class="kit-label">Tags</span>
                    <TagPicker
                      value={editTags}
                      knownTags={knownTags}
                      tags={tags}
                      disabled={savingEdit}
                      onChange={setEditTags}
                    />
                  </div>

                  <GitGateStatusNotice
                    environment={editEnvironment}
                    selectedTags={editTags}
                    tags={tags}
                  />

                  <div class="kit-field">
                    <span class="kit-label">Depends on</span>
                    <DependencyPicker
                      value={editDependsOn}
                      allCards={allCards}
                      selfCardId={card.id}
                      disabled={savingEdit}
                      onChange={setEditDependsOn}
                    />
                  </div>

                  <label class="kit-field">
                    <span class="kit-label">Description (Markdown)</span>
                    <textarea
                      class="kit-input tabby-textarea"
                      rows={8}
                      value={editDescription}
                      disabled={savingEdit}
                      onInput={(e) =>
                        setEditDescription((e.target as HTMLTextAreaElement).value)
                      }
                    />
                  </label>

                  <div class="tabby-edit-foot">
                    <button
                      type="button"
                      class="kit-btn"
                      disabled={savingEdit}
                      onClick={() => {
                        setEditing(false);
                        setConflictMsg(null);
                      }}
                    >
                      Cancel
                    </button>
                    {isRunning && (
                      <button
                        type="button"
                        class="kit-btn kit-btn-danger"
                        disabled={savingEdit}
                        onClick={() => void saveEdit(true)}
                      >
                        <IconStop size={12} />
                        <span>{savingEdit ? 'Saving...' : 'Save & Stop Run'}</span>
                      </button>
                    )}
                    <button
                      type="submit"
                      class="kit-btn kit-btn-primary"
                      disabled={savingEdit}
                    >
                      {savingEdit ? 'Saving...' : 'Save Changes'}
                    </button>
                  </div>
                </form>
              ) : (
                <>
                  <h2 class="tabby-drawer-title">{card.title}</h2>

                  {(wsBase ||
                    card.paired ||
                    (card.tags && card.tags.length > 0) ||
                    (card.depends_on && card.depends_on.length > 0)) && (
                    <div class="tabby-drawer-meta">
                      {card.paired && (
                        <span
                          class="tabby-paired-badge"
                          data-kit-tooltip="Paired card: automatic columns skip this card"
                        >
                          Paired
                        </span>
                      )}
                      <WorkspaceBadge
                        workspace={card.environment?.path}
                        mode={card.environment?.mode}
                      />
                      {card.tags?.map((t) => (
                        <span key={`tg-${t}`}>
                          {renderTagPill({
                            name: t,
                            tagMap,
                            active: selectedTag === t,
                            onClick: () => onTagClick(t),
                          })}
                        </span>
                      ))}
                      {card.depends_on?.map((depId) => {
                        const isBlocking = card.blocked_by?.includes(depId);
                        return (
                          <button
                            key={`dep-${depId}`}
                            type="button"
                            class={`tabby-dep-badge${isBlocking ? ' is-blocking' : ''}`}
                            data-kit-tooltip={
                              isBlocking
                                ? `Blocked until ${depId} reaches Done (click to open)`
                                : `Prerequisite ${depId} satisfied (click to open)`
                            }
                            onClick={() => onSelectCard(depId)}
                          >
                            <span>{isBlocking ? `Blocked by ${depId}` : `Depends on ${depId}`}</span>
                            {isBlocking ? (
                              <IconAlert size={12} class="tabby-dep-icon-blocked" />
                            ) : (
                              <IconCheck size={12} class="tabby-dep-icon-done" />
                            )}
                          </button>
                        );
                      })}
                    </div>
                  )}

                  {card.description ? (
                    <div
                      class="md"
                      onClick={handleMarkdownClick}
                      dangerouslySetInnerHTML={{
                        __html: renderMarkdown(card.description),
                      }}
                    />
                  ) : (
                    <p class="tabby-muted-text">No description added yet.</p>
                  )}
                </>
              )}

              <AttachmentsSection
                client={client}
                cardId={card.id}
                groups={attachmentGroups}
                previewRequest={previewRequest}
                onPreviewChange={setPreviewRequest}
                lightboxUrl={lightboxUrl}
                onLightboxChange={setLightboxUrl}
                onDeleteAttachment={(group) => {
                  const targetId = card.id;
                  const blobIds = group.allBlobIds;
                  onRequestConfirm({
                    title: 'Delete attachment',
                    message:
                      group.revisions.length > 1
                        ? `Remove "${group.fileName}" and its ${group.revisions.length} versions from ${targetId}?`
                        : `Remove "${group.fileName}" from ${targetId}?`,
                    confirmLabel: 'Delete',
                    tone: 'danger',
                    onConfirm: async () => {
                      await client.mutateCard({
                        action: 'remove_media',
                        card_id: targetId,
                        media_blob_ids: blobIds,
                        author: 'human',
                        override_lease: true,
                      });
                      setPreviewRequest((cur) => (cur?.group.key === group.key ? null : cur));
                      onNotify('success', `Deleted ${group.fileName}.`);
                      await Promise.all([onReloadCard(targetId), onRefreshBoard()]);
                    },
                  });
                }}
                onMarkdownClick={handleMarkdownClick}
                onNotify={onNotify}
              />

              <ActivityFeed
                client={client}
                cardId={card.id}
                currentColumn={card.column}
                columns={board.columns}
                events={card.events}
                onReloadCard={onReloadCard}
                onRefreshBoard={onRefreshBoard}
                onMoveCard={onMoveCard}
                onPreviewAttachment={handlePreviewAttachment}
                onMarkdownClick={handleMarkdownClick}
                onDraftChange={setHasCommentDraft}
                onNotify={onNotify}
              />
            </>
          )}
        </div>
      </aside>
    </div>
  );
}
