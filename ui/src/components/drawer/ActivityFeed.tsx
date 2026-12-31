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
import { IconArrowRight, IconClose, IconPaperclip } from '../../icons';
import { renderMarkdown } from '../../markdown';
import type { TabbyClient } from '../../mcp';
import type {
  Column,
  Event as TabbyEvent,
  MediaRef,
} from '../../types';
import { FilterCombobox } from '../FilterCombobox';
import { formatBytes } from './AttachmentsSection';
import {
  createPendingItems,
  extractClipboardFiles,
  PendingFilesStrip,
  revokePendingItems,
  uploadPendingFiles,
  type PendingFileItem,
} from './PendingFilesStrip';

const EVENTS_PER_PAGE = 10;

const HIGHLIGHT_KINDS = new Set([
  'commented',
  'completed',
  'rejected',
  'bounced',
  'escalated',
  'failed',
  'env_error',
  'archived',
  'unarchived',
]);

function isHighlightEvent(ev: TabbyEvent): boolean {
  if (HIGHLIGHT_KINDS.has(ev.kind)) return true;
  if (ev.kind === 'moved' && Boolean(ev.body?.trim())) return true;
  if (ev.media && ev.media.length > 0) return true;
  return false;
}

export function formatTimestamp(raw?: string): string {
  if (!raw) return '';
  const d = new Date(raw);
  if (Number.isNaN(d.getTime())) return raw;
  return d.toLocaleString(undefined, {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
}

function defaultRejectTarget(columns: Column[], currentColumn: string): string {
  const idx = columns.findIndex((c) => c.id === currentColumn);
  if (idx < 0) return columns[0]?.id ?? '';
  const col = columns[idx];
  if (col.reject_to && columns.some((c) => c.id === col.reject_to && c.id !== currentColumn)) {
    return col.reject_to;
  }
  if (idx > 0) return columns[idx - 1].id;
  return columns.find((c) => c.id !== currentColumn)?.id ?? '';
}

interface ActivityFeedProps {
  client: TabbyClient;
  cardId: string;
  currentColumn: string;
  columns: Column[];
  events?: TabbyEvent[];
  onReloadCard: (cardId: string) => Promise<void>;
  onRefreshBoard: () => Promise<void>;
  onMoveCard: (
    cardId: string,
    targetColumn: Column,
    opts?: { reason?: string; mediaBlobIds?: string[] },
  ) => Promise<boolean>;
  onPreviewAttachment: (ref: MediaRef) => void;
  onMarkdownClick: (e: MouseEvent) => void;
  onDraftChange: (hasDraft: boolean) => void;
  onNotify: (tone: 'info' | 'success' | 'warning' | 'danger', message: string) => void;
}

export function ActivityFeed({
  client,
  cardId,
  currentColumn,
  columns,
  events,
  onReloadCard,
  onRefreshBoard,
  onMoveCard,
  onPreviewAttachment,
  onMarkdownClick,
  onDraftChange,
  onNotify,
}: ActivityFeedProps): JSX.Element {
  const [commentBody, setCommentBody] = useState('');
  const [pendingFiles, setPendingFiles] = useState<PendingFileItem[]>([]);
  const [uploadProgress, setUploadProgress] = useState<string | null>(null);
  const [submittingAction, setSubmittingAction] = useState<'comment' | 'approve' | 'reject' | null>(null);
  const [rejectOpen, setRejectOpen] = useState(false);
  const [rejectTargetId, setRejectTargetId] = useState('');
  const [rejectNote, setRejectNote] = useState('');
  const [showAll, setShowAll] = useState(false);
  const [page, setPage] = useState(1);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const rejectDialogRef = useRef<HTMLDialogElement>(null);
  const pendingRef = useRef<PendingFileItem[]>([]);
  pendingRef.current = pendingFiles;

  const busy = submittingAction !== null;

  useEffect(() => {
    setCommentBody('');
    setPendingFiles((prev) => {
      revokePendingItems(prev);
      return [];
    });
    setUploadProgress(null);
    setRejectOpen(false);
    setRejectNote('');
    setShowAll(false);
    setPage(1);
    if (fileInputRef.current) fileInputRef.current.value = '';
  }, [cardId]);

  useEffect(() => {
    return () => revokePendingItems(pendingRef.current);
  }, []);

  useEffect(() => {
    setPage(1);
  }, [showAll]);

  useEffect(() => {
    onDraftChange(commentBody.trim().length > 0 || pendingFiles.length > 0 || rejectOpen);
    return () => onDraftChange(false);
  }, [commentBody, pendingFiles.length, rejectOpen, onDraftChange]);

  useEffect(() => {
    const dlg = rejectDialogRef.current;
    if (!dlg) return;
    if (rejectOpen && !dlg.open) dlg.showModal();
    else if (!rejectOpen && dlg.open) dlg.close();
  }, [rejectOpen]);

  const currentColIdx = useMemo(
    () => columns.findIndex((c) => c.id === currentColumn),
    [columns, currentColumn],
  );

  const nextColumn = useMemo(
    () => (currentColIdx >= 0 && currentColIdx + 1 < columns.length ? columns[currentColIdx + 1] : null),
    [columns, currentColIdx],
  );

  const bounceTargets = useMemo(() => {
    const earlier = currentColIdx > 0 ? columns.slice(0, currentColIdx) : [];
    const pool = earlier.length > 0 ? earlier : columns.filter((c) => c.id !== currentColumn);
    return pool;
  }, [columns, currentColIdx, currentColumn]);

  const orderedEvents = useMemo(
    () => (events ? [...events].reverse() : []),
    [events],
  );

  const highlightEvents = useMemo(
    () => orderedEvents.filter(isHighlightEvent),
    [orderedEvents],
  );

  const visibleEvents = showAll ? orderedEvents : highlightEvents;
  const totalPages = Math.max(1, Math.ceil(visibleEvents.length / EVENTS_PER_PAGE));
  const safePage = Math.min(page, totalPages);
  const pagedEvents = visibleEvents.slice(
    (safePage - 1) * EVENTS_PER_PAGE,
    safePage * EVENTS_PER_PAGE,
  );
  const hiddenCount = orderedEvents.length - highlightEvents.length;

  const appendFiles = (files: FileList | File[]) => {
    const added = createPendingItems(files, onNotify);
    if (added.length > 0) {
      setPendingFiles((prev) => [...prev, ...added]);
    }
  };

  const handleFilePick = (e: Event) => {
    const input = e.target as HTMLInputElement;
    if (input.files && input.files.length > 0) {
      appendFiles(input.files);
    }
    input.value = '';
  };

  const handleRemovePending = (id: string) => {
    setPendingFiles((prev) => {
      const target = prev.find((p) => p.id === id);
      if (target?.previewUrl) URL.revokeObjectURL(target.previewUrl);
      return prev.filter((p) => p.id !== id);
    });
  };

  const clearComposer = () => {
    setCommentBody('');
    setPendingFiles((prev) => {
      revokePendingItems(prev);
      return [];
    });
    if (fileInputRef.current) fileInputRef.current.value = '';
  };

  const handleComment = async (e: Event) => {
    e.preventDefault();
    const body = commentBody.trim();
    if (busy || (!body && pendingFiles.length === 0)) return;

    setSubmittingAction('comment');
    try {
      const mediaBlobIds = await uploadPendingFiles(
        client,
        pendingFiles,
        setUploadProgress,
      );
      const fallbackBody =
        pendingFiles.length === 1
          ? `Attached ${pendingFiles[0].file.name}`
          : `Attached ${pendingFiles.length} files`;

      await client.addNote({
        card_id: cardId,
        body: body || fallbackBody,
        author: 'human',
        media_blob_ids: mediaBlobIds,
      });
      clearComposer();
      onNotify('success', 'Comment added.');
      await Promise.all([onReloadCard(cardId), onRefreshBoard()]);
    } catch (err) {
      onNotify(
        'danger',
        err instanceof Error ? err.message : 'Could not post comment. Try again.',
      );
    } finally {
      setUploadProgress(null);
      setSubmittingAction(null);
    }
  };

  const handleApprove = async () => {
    if (busy || !nextColumn) return;
    setSubmittingAction('approve');
    try {
      const mediaBlobIds = await uploadPendingFiles(
        client,
        pendingFiles,
        setUploadProgress,
      );
      const moved = await onMoveCard(cardId, nextColumn, {
        reason: commentBody.trim() || undefined,
        mediaBlobIds,
      });
      if (moved) clearComposer();
    } catch (err) {
      onNotify(
        'danger',
        err instanceof Error ? err.message : 'Could not move card forward. Try again.',
      );
    } finally {
      setUploadProgress(null);
      setSubmittingAction(null);
    }
  };

  const openRejectDialog = () => {
    if (busy || bounceTargets.length === 0) return;
    const defId = defaultRejectTarget(columns, currentColumn);
    const validDef = bounceTargets.some((c) => c.id === defId) ? defId : bounceTargets[0].id;
    setRejectTargetId(validDef);
    setRejectNote(commentBody);
    setRejectOpen(true);
  };

  const handleConfirmReject = async (e: Event) => {
    e.preventDefault();
    const targetCol = columns.find((c) => c.id === rejectTargetId);
    if (busy || !targetCol) return;
    setSubmittingAction('reject');
    try {
      const mediaBlobIds = await uploadPendingFiles(
        client,
        pendingFiles,
        setUploadProgress,
      );
      const moved = await onMoveCard(cardId, targetCol, {
        reason: rejectNote.trim() || undefined,
        mediaBlobIds,
      });
      if (moved) {
        setRejectOpen(false);
        setRejectNote('');
        clearComposer();
      }
    } catch (err) {
      onNotify(
        'danger',
        err instanceof Error ? err.message : 'Could not send card back. Try again.',
      );
    } finally {
      setUploadProgress(null);
      setSubmittingAction(null);
    }
  };

  const rejectTargetCol = columns.find((c) => c.id === rejectTargetId) ?? bounceTargets[0];

  return (
    <section aria-label="Activity">
      <div class="tabby-activity-head">
        <h3 class="tabby-drawer-section-title">Activity</h3>
        {orderedEvents.length > 0 && (
          <div class="tabby-activity-filter" role="tablist" aria-label="Filter activity events">
            <button
              type="button"
              role="tab"
              aria-selected={!showAll}
              class={`tabby-activity-tab${!showAll ? ' is-active' : ''}`}
              onClick={() => setShowAll(false)}
            >
              Highlights ({highlightEvents.length})
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={showAll}
              class={`tabby-activity-tab${showAll ? ' is-active' : ''}`}
              onClick={() => setShowAll(true)}
            >
              All ({orderedEvents.length})
            </button>
          </div>
        )}
      </div>

      <form class="tabby-note-form" onSubmit={handleComment}>
        <textarea
          class="kit-input tabby-textarea"
          rows={3}
          placeholder="Add a comment, approval note, or rejection feedback (paste screenshots directly)..."
          value={commentBody}
          disabled={busy}
          onInput={(e) => setCommentBody((e.target as HTMLTextAreaElement).value)}
          onPaste={(e) => {
            const pasted = extractClipboardFiles(e);
            if (pasted.length > 0) appendFiles(pasted);
          }}
          onKeyDown={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
              e.preventDefault();
              void handleComment(e);
            }
          }}
        />
        <PendingFilesStrip
          items={pendingFiles}
          disabled={busy}
          onRemove={handleRemovePending}
        />
        <div class="tabby-note-foot">
          <div class="tabby-note-attach">
            <input
              ref={fileInputRef}
              type="file"
              multiple
              class="tabby-file-hidden"
              onChange={handleFilePick}
            />
            <button
              type="button"
              class="kit-btn kit-btn-ghost tabby-sm-btn"
              disabled={busy}
              data-kit-tooltip="Attach one or more files"
              onClick={() => fileInputRef.current?.click()}
            >
              <IconPaperclip size={14} />
              <span>Add attachment</span>
            </button>
          </div>
          <div class="tabby-note-submit-group">
            <button
              type="submit"
              class="kit-btn tabby-sm-btn"
              disabled={busy || (!commentBody.trim() && pendingFiles.length === 0)}
            >
              <span>
                {submittingAction === 'comment'
                  ? (uploadProgress ?? 'Posting...')
                  : 'Comment'}
              </span>
            </button>
            {bounceTargets.length > 0 && (
              <button
                type="button"
                class="kit-btn tabby-sm-btn"
                disabled={busy}
                data-kit-tooltip="Bounce card back to another column"
                onClick={openRejectDialog}
              >
                <span>{submittingAction === 'reject' ? (uploadProgress ?? 'Sending back...') : 'Reject'}</span>
              </button>
            )}
            {nextColumn && (
              <button
                type="button"
                class="kit-btn kit-btn-primary tabby-sm-btn"
                disabled={busy}
                data-kit-tooltip={`Move to ${nextColumn.label}`}
                onClick={() => void handleApprove()}
              >
                <span>
                  {submittingAction === 'approve'
                    ? (uploadProgress ?? 'Moving...')
                    : 'Approve'}
                </span>
                <IconArrowRight size={13} />
              </button>
            )}
          </div>
        </div>
      </form>

      <dialog
        ref={rejectDialogRef}
        class="kit-modal-dialog"
        closedby="any"
        onCancel={(e) => {
          e.preventDefault();
          if (!busy) setRejectOpen(false);
        }}
        onClick={(e) => {
          e.stopPropagation();
          if (e.target === rejectDialogRef.current && !busy) setRejectOpen(false);
        }}
      >
        {rejectOpen && (
          <form class="kit-modal-shell" onSubmit={handleConfirmReject}>
            <div class="kit-modal-header">
              <h2 class="kit-modal-title">Send {cardId} Back</h2>
              <button
                type="button"
                class="kit-btn kit-btn-ghost kit-btn-icon"
                aria-label="Close reject dialog"
                data-kit-tooltip="Close"
                data-kit-tooltip-kbd="Esc"
                disabled={busy}
                onClick={() => setRejectOpen(false)}
              >
                <IconClose size={16} />
              </button>
            </div>

            <div class="kit-modal-body">
              <div class="kit-field">
                <span class="kit-label">Bounce back to column</span>
                <FilterCombobox
                  value={rejectTargetId}
                  options={bounceTargets.map((c) => ({ value: c.id, label: c.label }))}
                  placeholder="Select column"
                  ariaLabel="Destination column"
                  disabled={busy}
                  onChange={setRejectTargetId}
                />
              </div>

              <label class="kit-field">
                <span class="kit-label">Feedback note (optional)</span>
                <textarea
                  class="kit-input tabby-textarea"
                  rows={4}
                  placeholder="Explain what needs to be changed..."
                  value={rejectNote}
                  disabled={busy}
                  onInput={(e) => setRejectNote((e.target as HTMLTextAreaElement).value)}
                />
              </label>
            </div>

            <div class="kit-modal-footer">
              <button
                type="button"
                class="kit-btn"
                disabled={busy}
                onClick={() => setRejectOpen(false)}
              >
                Cancel
              </button>
              <button
                type="submit"
                class="kit-btn kit-btn-danger"
                disabled={busy || !rejectTargetCol}
              >
                {submittingAction === 'reject'
                  ? (uploadProgress ?? 'Sending back...')
                  : `Send back to ${rejectTargetCol?.label ?? 'column'}`}
              </button>
            </div>
          </form>
        )}
      </dialog>

      {pagedEvents.length > 0 ? (
        <>
          <ol class="tabby-timeline">
            {pagedEvents.map((ev) => (
              <li key={ev.id} class="tabby-event">
                <div class="tabby-event-head">
                  <span class="tabby-event-actor">
                    {ev.author === 'human'
                      ? 'You'
                      : ev.run_uri ||
                          ev.fact_strip ||
                          ev.kind === 'claimed' ||
                          ev.kind === 'completed' ||
                          ev.kind === 'rejected' ||
                          ev.kind === 'escalated' ||
                          ev.kind === 'bounced' ||
                          ev.kind === 'column_paused' ||
                          ev.kind === 'column_resumed'
                        ? 'Auto runner'
                        : 'Paired agent'}
                  </span>
                  <span class="tabby-event-kind">{ev.kind.replaceAll('_', ' ')}</span>
                  {ev.from_col && ev.to_col && (
                    <span class="tabby-event-move">
                      {ev.from_col} &rarr; {ev.to_col}
                    </span>
                  )}
                  <span class="tabby-event-time">{formatTimestamp(ev.timestamp)}</span>
                </div>
                {ev.body && (
                  <div
                    class="md"
                    onClick={onMarkdownClick}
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
                        data-kit-tooltip="Preview attachment inside Tabby"
                        onClick={() => onPreviewAttachment(m)}
                      >
                        <IconPaperclip size={12} />
                        <span>{m.file_name}</span>
                        <span class="tabby-media-size">{formatBytes(m.size_bytes)}</span>
                      </button>
                    ))}
                  </div>
                )}
              </li>
            ))}
          </ol>

          {totalPages > 1 && (
            <div class="tabby-activity-pager">
              <button
                type="button"
                class="kit-btn tabby-sm-btn"
                disabled={safePage <= 1}
                onClick={() => setPage((p) => Math.max(1, p - 1))}
              >
                Previous
              </button>
              <span class="tabby-activity-page-info">
                Page {safePage} of {totalPages}
              </span>
              <button
                type="button"
                class="kit-btn tabby-sm-btn"
                disabled={safePage >= totalPages}
                onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
              >
                Next
              </button>
            </div>
          )}
        </>
      ) : orderedEvents.length > 0 && !showAll ? (
        <p class="tabby-muted-text">
          No comments or stage outcomes yet.{' '}
          <button
            type="button"
            class="tabby-link-btn"
            onClick={() => setShowAll(true)}
          >
            View all {hiddenCount} system events
          </button>
        </p>
      ) : (
        <p class="tabby-muted-text">No activity recorded yet.</p>
      )}
    </section>
  );
}
