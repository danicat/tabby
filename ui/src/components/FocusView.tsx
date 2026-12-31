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
import { buildTagMap } from '../tags';
import type {
  AttentionItem,
  Board,
  CardSummary,
  Column,
  ColumnState,
  LiveRun,
  QueryRunsPayload,
  TagDef,
} from '../types';
import { ActiveRunsPanel } from './focus/ActiveRunsPanel';
import { AttentionQueue } from './focus/AttentionQueue';
import { InFlightList } from './focus/InFlightList';
import { PipelineFlow } from './focus/PipelineFlow';

interface FocusViewProps {
  board: Board;
  cards: CardSummary[];
  tags: TagDef[];
  attention: AttentionItem[];
  liveRuns: LiveRun[];
  selectedWorkspace: string;
  selectedTag: string;
  onSelectCard: (cardId: string) => void;
  onMoveCard: (cardId: string, targetColumn: Column) => Promise<void>;
  onWorkspaceClick: (workspace: string) => void;
  onTagClick: (tag: string) => void;
  onApproveCard: (card: CardSummary) => Promise<void>;
  onRejectCard: (card: CardSummary, reason: string) => Promise<void>;
  onRetryCard: (cardId: string, targetColumnId?: string) => Promise<void>;
  onCancelRun: (cardId: string) => Promise<void>;
  onFetchRunDetail: (cardId: string, runId?: string) => Promise<QueryRunsPayload>;
  onSetColumnState: (columnId: string, state: ColumnState) => void;
  onOpenColumnSettings: (columnId: string) => void;
  onNotify: (tone: 'info' | 'success' | 'warning' | 'danger', message: string) => void;
}

export function FocusView({
  board,
  cards,
  tags,
  attention,
  liveRuns,
  selectedWorkspace,
  selectedTag,
  onSelectCard,
  onMoveCard,
  onWorkspaceClick,
  onTagClick,
  onApproveCard,
  onRejectCard,
  onRetryCard,
  onCancelRun,
  onFetchRunDetail,
  onSetColumnState,
  onOpenColumnSettings,
  onNotify,
}: FocusViewProps): JSX.Element {
  const [busyKey, setBusyKey] = useState<string | null>(null);
  const [selectedStageId, setSelectedStageId] = useState<string | null>(null);

  const tagMap = useMemo(() => buildTagMap(tags), [tags]);

  const cardById = useMemo(() => {
    const map = new Map<string, CardSummary>();
    for (const c of cards) map.set(c.id, c);
    return map;
  }, [cards]);

  const colById = useMemo(() => {
    const map = new Map<string, { col: Column; idx: number }>();
    board.columns.forEach((col, idx) => map.set(col.id, { col, idx }));
    return map;
  }, [board.columns]);

  const liveRunByCard = useMemo(() => {
    const map = new Map<string, LiveRun>();
    for (const r of liveRuns) map.set(r.card_id, r);
    return map;
  }, [liveRuns]);

  const activeRunsByCol = useMemo(() => {
    const map = new Map<string, number>();
    for (const r of liveRuns) map.set(r.column_id, (map.get(r.column_id) ?? 0) + 1);
    return map;
  }, [liveRuns]);

  const cardCountByCol = useMemo(() => {
    const map = new Map<string, number>();
    for (const c of cards) map.set(c.column, (map.get(c.column) ?? 0) + 1);
    return map;
  }, [cards]);

  const attentionByCard = useMemo(() => {
    const map = new Map<string, AttentionItem>();
    for (const item of attention) {
      if (item.card_id && !map.has(item.card_id)) map.set(item.card_id, item);
    }
    return map;
  }, [attention]);

  // Identify Backlog (first manual non-done column) and Done (marks_done) columns
  const excludedDefaultCols = useMemo(() => {
    const set = new Set<string>();
    const first = board.columns[0];
    if (first && first.mode === 'manual' && !first.marks_done) set.add(first.id);
    for (const col of board.columns) {
      if (col.marks_done) set.add(col.id);
    }
    return set;
  }, [board.columns]);

  // First manual pre-auto stage for calm idle hint (e.g. "Ready")
  const preAutoStage = useMemo(() => {
    const firstAutoIdx = board.columns.findIndex((c) => c.mode === 'automatic');
    if (firstAutoIdx > 0) {
      for (let i = firstAutoIdx - 1; i >= 0; i--) {
        if (board.columns[i].mode === 'manual' && !board.columns[i].marks_done) {
          return board.columns[i];
        }
      }
    }
    return board.columns.find((c) => c.mode === 'manual' && !c.marks_done) ?? null;
  }, [board.columns]);

  const preAutoWaitingCount = preAutoStage ? (cardCountByCol.get(preAutoStage.id) ?? 0) : 0;
  const activeStageFilter =
    selectedStageId && colById.has(selectedStageId) ? selectedStageId : null;

  const inFlightCards = useMemo(() => {
    const list = cards.filter((c) => {
      if (activeStageFilter) return c.column === activeStageFilter;
      return !excludedDefaultCols.has(c.column);
    });

    return list.sort((a, b) => {
      const aRunning = liveRunByCard.has(a.id) || Boolean(a.active_run) ? 0 : 1;
      const bRunning = liveRunByCard.has(b.id) || Boolean(b.active_run) ? 0 : 1;
      if (aRunning !== bRunning) return aRunning - bRunning;

      const idxA = colById.get(a.column)?.idx ?? Number.MAX_SAFE_INTEGER;
      const idxB = colById.get(b.column)?.idx ?? Number.MAX_SAFE_INTEGER;
      if (idxA !== idxB) return idxA - idxB;

      const posA = a.position ?? Number.MAX_SAFE_INTEGER;
      const posB = b.position ?? Number.MAX_SAFE_INTEGER;
      if (posA !== posB) return posA - posB;
      return a.id.localeCompare(b.id);
    });
  }, [cards, activeStageFilter, excludedDefaultCols, liveRunByCard, colById]);

  const handleAction = async (key: string, fn: () => Promise<void>) => {
    setBusyKey(key);
    try {
      await fn();
    } catch (err) {
      onNotify(
        'danger',
        err instanceof Error ? err.message : 'The action could not be completed. Try again.',
      );
    } finally {
      setBusyKey(null);
    }
  };

  const filteredStageLabel = activeStageFilter
    ? (colById.get(activeStageFilter)?.col.label ?? activeStageFilter)
    : null;

  return (
    <div class="tabby-focus-cockpit">
      <AttentionQueue
        attention={attention}
        cardById={cardById}
        busyKey={busyKey}
        onAction={handleAction}
        onSelectCard={onSelectCard}
        onApproveCard={onApproveCard}
        onRejectCard={onRejectCard}
        onRetryCard={onRetryCard}
        onSetColumnState={onSetColumnState}
      />

      <PipelineFlow
        columns={board.columns}
        cardCountByCol={cardCountByCol}
        activeRunsByCol={activeRunsByCol}
        activeStageFilter={activeStageFilter}
        onToggleStage={(colId) =>
          setSelectedStageId((prev) => (prev === colId ? null : colId))
        }
        onSetColumnState={onSetColumnState}
        onOpenColumnSettings={onOpenColumnSettings}
      />

      <div class="tabby-ops-grid">
        <ActiveRunsPanel
          liveRuns={liveRuns}
          cardById={cardById}
          colById={colById}
          preAutoStage={preAutoStage}
          preAutoWaitingCount={preAutoWaitingCount}
          selectedWorkspace={selectedWorkspace}
          busyKey={busyKey}
          onAction={handleAction}
          onSelectCard={onSelectCard}
          onWorkspaceClick={onWorkspaceClick}
          onCancelRun={onCancelRun}
          onFetchRunDetail={onFetchRunDetail}
        />

        <InFlightList
          columns={board.columns}
          inFlightCards={inFlightCards}
          filteredStageLabel={filteredStageLabel}
          colById={colById}
          liveRunByCard={liveRunByCard}
          attentionByCard={attentionByCard}
          tagMap={tagMap}
          selectedWorkspace={selectedWorkspace}
          selectedTag={selectedTag}
          busyKey={busyKey}
          onAction={handleAction}
          onResetStage={() => setSelectedStageId(null)}
          onSelectCard={onSelectCard}
          onMoveCard={onMoveCard}
          onRetryCard={onRetryCard}
          onCancelRun={onCancelRun}
          onWorkspaceClick={onWorkspaceClick}
          onTagClick={onTagClick}
        />
      </div>
    </div>
  );
}
