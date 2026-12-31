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
import { useMemo, useState } from 'preact/hooks';
import {
  IconAlert,
  IconGrip,
  IconLock,
  IconPaperclip,
  IconPlus,
  IconSettings,
} from '../icons';
import { buildTagMap, renderTagPill } from '../tags';
import {
  workspaceBasename,
  type AttentionItem,
  type Board,
  type CardSummary,
  type Column,
  type ColumnState,
  type LiveRun,
  type TagDef,
} from '../types';
import { ColumnStateControls, WorkspaceBadge, workspaceHue } from './SharedControls';

interface BoardViewProps {
  board: Board;
  cards: CardSummary[];
  tags: TagDef[];
  attention: AttentionItem[];
  liveRuns: LiveRun[];
  selectedWorkspace: string;
  selectedTag: string;
  onSelectCard: (cardId: string) => void;
  onMoveCards: (cardIds: string[], targetColumn: Column) => void;
  onClearColumn: (column: Column) => void;
  onWorkspaceClick: (workspace: string) => void;
  onTagClick: (tag: string) => void;
  onSetColumnState: (columnId: string, state: ColumnState) => void;
  onOpenColumnSettings: (columnId: string) => void;
  onAddColumn: () => void;
  onReorderColumns: (columnIds: string[]) => void;
  onDraggingChange: (dragging: boolean) => void;
}

function orderCardsInColumn(
  board: Board,
  colId: string,
  cards: CardSummary[],
): CardSummary[] {
  const inCol = cards.filter((c) => c.column === colId);
  const explicitOrder = board.column_order?.[colId];
  if (!explicitOrder || explicitOrder.length === 0) {
    return inCol.sort((a, b) => {
      const posA = a.position ?? Number.MAX_SAFE_INTEGER;
      const posB = b.position ?? Number.MAX_SAFE_INTEGER;
      if (posA !== posB) return posA - posB;
      return a.id.localeCompare(b.id);
    });
  }
  const rank = new Map<string, number>();
  explicitOrder.forEach((id, idx) => rank.set(id, idx));
  return inCol.sort((a, b) => {
    const rA = rank.get(a.id) ?? Number.MAX_SAFE_INTEGER;
    const rB = rank.get(b.id) ?? Number.MAX_SAFE_INTEGER;
    if (rA !== rB) return rA - rB;
    return a.id.localeCompare(b.id);
  });
}

function attentionBadgeLabel(kind: AttentionItem['kind']): string {
  switch (kind) {
    case 'approval':
      return 'Needs approval';
    case 'escalated':
      return 'Escalated';
    default:
      return 'Attention';
  }
}

export function BoardView({
  board,
  cards,
  tags,
  attention,
  liveRuns,
  selectedWorkspace,
  selectedTag,
  onSelectCard,
  onMoveCards,
  onClearColumn,
  onWorkspaceClick,
  onTagClick,
  onSetColumnState,
  onOpenColumnSettings,
  onAddColumn,
  onReorderColumns,
  onDraggingChange,
}: BoardViewProps): JSX.Element {
  const [dragCardId, setDragCardId] = useState<string | null>(null);
  const [dropColId, setDropColId] = useState<string | null>(null);
  const [dragColId, setDragColId] = useState<string | null>(null);
  const [colDropTargetId, setColDropTargetId] = useState<string | null>(null);

  const boardLocked = board.locked !== false;

  const tagMap = useMemo(() => buildTagMap(tags), [tags]);

  const liveRunByCard = useMemo(() => {
    const map = new Map<string, LiveRun>();
    for (const r of liveRuns) {
      map.set(r.card_id, r);
    }
    return map;
  }, [liveRuns]);

  const attentionByCard = useMemo(() => {
    const map = new Map<string, AttentionItem>();
    for (const item of attention) {
      if (item.card_id && !map.has(item.card_id)) {
        map.set(item.card_id, item);
      }
    }
    return map;
  }, [attention]);

  const handleCardKeyDown = (e: KeyboardEvent, card: CardSummary, colIdx: number) => {
    if (e.altKey && (e.key === 'ArrowLeft' || e.key === 'ArrowRight')) {
      e.preventDefault();
      e.stopPropagation();
      const nextIdx = e.key === 'ArrowLeft' ? colIdx - 1 : colIdx + 1;
      const target = board.columns[nextIdx];
      if (target) {
        onMoveCards([card.id], target);
      }
      return;
    }
    if (e.key === 'Enter' || e.key === ' ') {
      const tagName = (e.target as HTMLElement)?.tagName;
      if (tagName === 'INPUT' || tagName === 'BUTTON') return;
      e.preventDefault();
      onSelectCard(card.id);
    }
  };

  const handleReorderDrop = (sourceId: string, targetId: string) => {
    if (boardLocked || !sourceId || !targetId || sourceId === targetId) return;
    const ids = board.columns.map((c) => c.id);
    const fromIdx = ids.indexOf(sourceId);
    const toIdx = ids.indexOf(targetId);
    if (fromIdx < 0 || toIdx < 0) return;
    ids.splice(fromIdx, 1);
    ids.splice(toIdx, 0, sourceId);
    onReorderColumns(ids);
  };

  if (board.columns.length === 0) {
    return (
      <div class="tabby-empty-state">
        <p>This board has no columns yet.</p>
        <button
          type="button"
          class="kit-btn kit-btn-primary"
          disabled={boardLocked}
          data-kit-tooltip={boardLocked ? 'Unlock to reconfigure the board' : 'Add column'}
          onClick={onAddColumn}
        >
          <IconPlus size={14} />
          <span>Add column</span>
        </button>
      </div>
    );
  }

  return (
    <section class="tabby-board" aria-label="Kanban board">
      <div class="tabby-columns">
        {board.columns.map((col, colIdx) => {
          const colCards = orderCardsInColumn(board, col.id, cards);
          const colState: ColumnState = col.state || 'play';
          const isDropTarget = dropColId === col.id && dragCardId !== null;
          const isColDropTarget = colDropTargetId === col.id && dragColId !== null && dragColId !== col.id;
          const maxParallel = col.max_parallel && col.max_parallel > 1 ? col.max_parallel : 1;

          return (
            <div
              key={col.id}
              data-col-hue={colIdx % 6}
              class={`tabby-column${isDropTarget ? ' is-drop-target' : ''}${isColDropTarget ? ' is-col-drop-target' : ''}${dragColId === col.id ? ' is-col-dragging' : ''}${colState === 'paused' ? ' is-paused' : ''}${colState === 'stopped' ? ' is-stopped' : ''}`}
              onDragOver={(e) => {
                if (dragColId && !boardLocked) {
                  if (dragColId === col.id) return;
                  e.preventDefault();
                  if (e.dataTransfer) e.dataTransfer.dropEffect = 'move';
                  if (colDropTargetId !== col.id) setColDropTargetId(col.id);
                  return;
                }
                if (!dragCardId) return;
                e.preventDefault();
                if (e.dataTransfer) e.dataTransfer.dropEffect = 'move';
                if (dropColId !== col.id) setDropColId(col.id);
              }}
              onDragLeave={(e) => {
                const related = e.relatedTarget as Node | null;
                if (related && (e.currentTarget as HTMLElement).contains(related)) return;
                if (dropColId === col.id) setDropColId(null);
                if (colDropTargetId === col.id) setColDropTargetId(null);
              }}
              onDrop={(e) => {
                e.preventDefault();
                const droppedColId =
                  e.dataTransfer?.getData('application/x-tabby-column') || dragColId;
                if (droppedColId && !boardLocked) {
                  setDragColId(null);
                  setColDropTargetId(null);
                  onDraggingChange(false);
                  handleReorderDrop(droppedColId, col.id);
                  return;
                }
                const droppedId = e.dataTransfer?.getData('text/plain') || dragCardId;
                setDropColId(null);
                setDragCardId(null);
                onDraggingChange(false);
                if (!droppedId) return;
                const draggedCard = cards.find((c) => c.id === droppedId);
                if (draggedCard && draggedCard.column !== col.id) {
                  onMoveCards([droppedId], col);
                }
              }}
            >
              <div
                class={`tabby-col-head${!boardLocked ? ' is-reorderable' : ''}`}
                draggable={!boardLocked}
                onDragStart={(e) => {
                  if (boardLocked) {
                    e.preventDefault();
                    return;
                  }
                  if ((e.target as HTMLElement)?.closest('button, input, select')) {
                    e.preventDefault();
                    return;
                  }
                  setDragColId(col.id);
                  onDraggingChange(true);
                  if (e.dataTransfer) {
                    e.dataTransfer.setData('application/x-tabby-column', col.id);
                    e.dataTransfer.effectAllowed = 'move';
                  }
                }}
                onDragEnd={() => {
                  setDragColId(null);
                  setColDropTargetId(null);
                  onDraggingChange(false);
                }}
              >
                <div class="tabby-col-head-start">
                  {!boardLocked && (
                    <span
                      class="tabby-col-grip"
                      data-kit-tooltip="Drag to reorder column"
                      aria-hidden="true"
                    >
                      <IconGrip size={13} />
                    </span>
                  )}
                  {col.mode === 'automatic' && (
                    <span
                      class={`tabby-led tabby-led-${colState}`}
                      data-kit-tooltip={
                        colState === 'play'
                          ? `Automatic column running (parallel: ${maxParallel})`
                          : colState === 'paused'
                            ? 'Paused: active runs finish, no new runs start'
                            : 'Stopped: automation halted'
                      }
                    />
                  )}
                  <h2 class="tabby-col-title">{col.label}</h2>
                  <span class="tabby-col-count">{colCards.length}</span>
                  {col.mode === 'automatic' && maxParallel > 1 && (
                    <span
                      class="tabby-col-dop-badge"
                      data-kit-tooltip={`Up to ${maxParallel} cards run in parallel`}
                    >
                      &times;{maxParallel}
                    </span>
                  )}
                </div>

                <div class="tabby-col-head-end">
                  {col.mode === 'automatic' && (
                    <ColumnStateControls
                      columnId={col.id}
                      columnLabel={col.label}
                      state={colState}
                      onSetState={onSetColumnState}
                    />
                  )}
                  {col.requires_approval && (
                    <span
                      class="tabby-col-gate-icon"
                      data-kit-tooltip="Agent moves require human approval"
                    >
                      <IconLock size={13} />
                    </span>
                  )}
                  <button
                    type="button"
                    class="tabby-col-gear-btn"
                    aria-label={`Configure ${col.label}`}
                    data-kit-tooltip={`Configure ${col.label}`}
                    onClick={() => onOpenColumnSettings(col.id)}
                  >
                    <IconSettings size={14} />
                  </button>
                </div>
              </div>

              <div class="tabby-col-body">
                {col.marks_done && colCards.length > 0 && (
                  <div class="tabby-col-body-actions">
                    <button
                      type="button"
                      class="tabby-col-action-btn"
                      data-kit-tooltip={`Archive all finished cards in ${col.label}`}
                      onClick={() => onClearColumn(col)}
                    >
                      Archive
                    </button>
                  </div>
                )}

                {colCards.length === 0 ? (
                  <div class="tabby-col-empty">No cards</div>
                ) : (
                  colCards.map((card) => {
                    const run = liveRunByCard.get(card.id);
                    const isRunning = Boolean(run || card.active_run);
                    const attn = attentionByCard.get(card.id);
                    const attnKind = attn?.kind ?? (card.escalated ? 'escalated' : null);
                    const mediaCount = card.media_count ?? 0;
                    const envPath = card.environment?.path;
                    const wsBase = workspaceBasename(envPath);
                    const accentIdx = workspaceHue(envPath);
                    const blockedBy = card.blocked_by ?? [];

                    return (
                      <article
                        key={card.id}
                        data-card-accent={accentIdx}
                        class={`tabby-card${dragCardId === card.id ? ' is-dragging' : ''}${attnKind ? ` is-attn-${attnKind}` : ''}`}
                        tabIndex={0}
                        draggable
                        aria-label={`${card.id}: ${card.title}`}
                        onDragStart={(e) => {
                          setDragCardId(card.id);
                          onDraggingChange(true);
                          if (e.dataTransfer) {
                            e.dataTransfer.setData('text/plain', card.id);
                            e.dataTransfer.effectAllowed = 'move';
                          }
                        }}
                        onDragEnd={() => {
                          setDragCardId(null);
                          setDropColId(null);
                          onDraggingChange(false);
                        }}
                        onKeyDown={(e) => handleCardKeyDown(e, card, colIdx)}
                        onClick={(e) => {
                          if (
                            (e.target as HTMLElement)?.closest('.tabby-chip-tag') ||
                            (e.target as HTMLElement)?.closest('.tabby-chip-workspace')
                          ) {
                            return;
                          }
                          onSelectCard(card.id);
                        }}
                      >
                        <div class="tabby-card-top">
                          <div class="tabby-card-id-group">
                            <span class="tabby-card-id">{card.id}</span>
                            {card.paired && (
                              <span
                                class="tabby-paired-badge"
                                data-kit-tooltip="Paired card: skipped by automatic columns"
                              >
                                Paired
                              </span>
                            )}
                          </div>

                          <div class="tabby-card-indicators">
                            {blockedBy.length > 0 && (
                              <span
                                class="tabby-dep-badge is-blocking"
                                data-kit-tooltip={`Waiting for ${blockedBy.join(', ')} to finish`}
                              >
                                <span>Blocked by {blockedBy.length === 1 ? blockedBy[0] : `${blockedBy.length}`}</span>
                                <IconAlert size={11} class="tabby-dep-icon-blocked" />
                              </span>
                            )}
                            {mediaCount > 0 && (
                              <span
                                class="tabby-media-count"
                                data-kit-tooltip={`${mediaCount} ${mediaCount === 1 ? 'attachment' : 'attachments'}`}
                              >
                                <IconPaperclip size={13} />
                                <span>{mediaCount}</span>
                              </span>
                            )}
                            {attnKind && (
                              <span class={`tabby-attn-badge tabby-attn-${attnKind}`}>
                                <IconAlert size={11} />
                                <span>{attentionBadgeLabel(attnKind)}</span>
                              </span>
                            )}
                          </div>
                        </div>

                        <h3 class="tabby-card-title">{card.title}</h3>

                        {(wsBase || (card.tags && card.tags.length > 0)) && (
                          <div class="tabby-card-chips">
                            <WorkspaceBadge
                              workspace={envPath}
                              mode={card.environment?.mode}
                              active={Boolean(envPath) && selectedWorkspace === envPath}
                              stopPropagation
                              onClick={onWorkspaceClick}
                            />
                            {card.tags?.map((t) => (
                              <span key={`t-${t}`}>
                                {renderTagPill({
                                  name: t,
                                  tagMap,
                                  active: selectedTag === t,
                                  onClick: (e) => {
                                    e.stopPropagation();
                                    onTagClick(t);
                                  },
                                })}
                              </span>
                            ))}
                          </div>
                        )}

                        {isRunning ? (
                          <div class="tabby-card-run">
                            <span class="tabby-pulse-dot" aria-hidden="true" />
                            <span class="tabby-card-run-msg">
                              {run?.last_message || 'Running automated stage...'}
                            </span>
                          </div>
                        ) : (
                          col.mode === 'automatic' && !attnKind && !card.paired && (
                            <div class={`tabby-card-queue-status is-${blockedBy.length > 0 ? 'paused' : !envPath ? 'no-ws' : colState}`}>
                              <span class="tabby-queue-dot" aria-hidden="true" />
                              <span>
                                {blockedBy.length > 0
                                  ? `Blocked by ${blockedBy.join(', ')}`
                                  : !envPath
                                    ? 'No environment assigned'
                                    : colState === 'paused'
                                      ? 'Paused'
                                      : colState === 'stopped'
                                        ? 'Stopped'
                                        : 'Waiting for slot'}
                              </span>
                            </div>
                          )
                        )}
                      </article>
                    );
                  })
                )}
              </div>
            </div>
          );
        })}

        {!boardLocked && (
          <div class="tabby-add-column-col">
            <button
              type="button"
              class="kit-btn tabby-btn-add-col"
              data-kit-tooltip="Add a new column to the pipeline"
              onClick={onAddColumn}
            >
              <IconPlus size={14} />
              <span>Add column</span>
            </button>
          </div>
        )}
      </div>
    </section>
  );
}
