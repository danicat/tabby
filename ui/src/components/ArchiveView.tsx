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
import { IconArchive, IconRestore } from '../icons';
import { buildTagMap, renderTagPill } from '../tags';
import type { ArchiveOutcome, Board, CardSummary, TagDef } from '../types';
import { formatTimestamp } from './drawer/ActivityFeed';
import { WorkspaceBadge } from './SharedControls';

interface ArchiveViewProps {
  board: Board;
  cards: CardSummary[];
  loading: boolean;
  tags: TagDef[];
  selectedWorkspace: string;
  selectedTag: string;
  onSelectCard: (cardId: string) => void;
  onRestoreCard: (cardId: string) => Promise<void>;
  onWorkspaceClick: (workspace: string) => void;
  onTagClick: (tag: string) => void;
}

type OutcomeFilter = 'all' | ArchiveOutcome;

function resolveOutcome(card: CardSummary, marksDoneSet: Set<string>): ArchiveOutcome {
  if (card.archive_outcome === 'completed' || card.archive_outcome === 'aborted') {
    return card.archive_outcome;
  }
  return marksDoneSet.has(card.column) ? 'completed' : 'aborted';
}

export function ArchiveView({
  board,
  cards,
  loading,
  tags,
  selectedWorkspace,
  selectedTag,
  onSelectCard,
  onRestoreCard,
  onWorkspaceClick,
  onTagClick,
}: ArchiveViewProps): JSX.Element {
  const [restoringId, setRestoringId] = useState<string | null>(null);
  const [outcomeFilter, setOutcomeFilter] = useState<OutcomeFilter>('all');
  const tagMap = useMemo(() => buildTagMap(tags), [tags]);

  const marksDoneSet = useMemo(
    () => new Set(board.columns.filter((c) => c.marks_done).map((c) => c.id)),
    [board.columns],
  );

  const counts = useMemo(() => {
    let completed = 0;
    let aborted = 0;
    for (const c of cards) {
      if (resolveOutcome(c, marksDoneSet) === 'completed') completed++;
      else aborted++;
    }
    return { all: cards.length, completed, aborted };
  }, [cards, marksDoneSet]);

  const visibleCards = useMemo(() => {
    if (outcomeFilter === 'all') return cards;
    return cards.filter((c) => resolveOutcome(c, marksDoneSet) === outcomeFilter);
  }, [cards, outcomeFilter, marksDoneSet]);

  const colLabel = (colId: string): string =>
    board.columns.find((c) => c.id === colId)?.label ?? colId;

  return (
    <section class="tabby-archive-view" aria-label="Archived cards">
      <div class="tabby-wf-topbar">
        <div class="tabby-wf-title-block">
          <h1 class="tabby-wf-heading">Archive</h1>
          <p class="tabby-wf-subtitle">
            Completed and aborted cards stay searchable here and can be restored at any time.
          </p>
        </div>

        {cards.length > 0 && (
          <div class="tabby-activity-filter" role="tablist" aria-label="Filter by archive outcome">
            <button
              type="button"
              role="tab"
              aria-selected={outcomeFilter === 'all'}
              class={`tabby-activity-tab${outcomeFilter === 'all' ? ' is-active' : ''}`}
              onClick={() => setOutcomeFilter('all')}
            >
              All ({counts.all})
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={outcomeFilter === 'completed'}
              class={`tabby-activity-tab${outcomeFilter === 'completed' ? ' is-active' : ''}`}
              onClick={() => setOutcomeFilter('completed')}
            >
              Completed ({counts.completed})
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={outcomeFilter === 'aborted'}
              class={`tabby-activity-tab${outcomeFilter === 'aborted' ? ' is-active' : ''}`}
              onClick={() => setOutcomeFilter('aborted')}
            >
              Aborted ({counts.aborted})
            </button>
          </div>
        )}
      </div>

      {loading && cards.length === 0 ? (
        <div class="tabby-wf-empty">
          <p class="tabby-wf-empty-title">Loading archived cards...</p>
        </div>
      ) : visibleCards.length === 0 ? (
        <div class="tabby-wf-empty">
          <p class="tabby-wf-empty-title">
            {cards.length === 0
              ? 'No archived cards.'
              : `No ${outcomeFilter} cards in the archive.`}
          </p>
          <p class="tabby-wf-empty-detail">
            {cards.length === 0
              ? 'Use Archive on a Done column or inside a card to tidy up your board without deleting history.'
              : 'Switch the filter above to view all archived cards.'}
          </p>
        </div>
      ) : (
        <div class="tabby-archive-list">
          {visibleCards.map((card) => {
            const busy = restoringId === card.id;
            const outcome = resolveOutcome(card, marksDoneSet);
            return (
              <article key={card.id} class="tabby-archive-row">
                <div class="tabby-archive-row-main">
                  <div class="tabby-archive-row-meta">
                    <button
                      type="button"
                      class="tabby-link-btn tabby-card-id"
                      onClick={() => onSelectCard(card.id)}
                    >
                      {card.id}
                    </button>
                    <span
                      class={`tabby-outcome-pill is-${outcome}`}
                    >
                      {outcome === 'completed' ? 'Completed' : 'Aborted'}
                    </span>
                    <span class="tabby-archive-col-pill">{colLabel(card.column)}</span>
                    {card.archived_at && (
                      <span class="tabby-archive-time">
                        Archived {formatTimestamp(card.archived_at)}
                      </span>
                    )}
                  </div>

                  <button
                    type="button"
                    class="tabby-archive-title-btn"
                    onClick={() => onSelectCard(card.id)}
                  >
                    {card.title}
                  </button>

                  {(card.environment?.path || (card.tags && card.tags.length > 0)) && (
                    <div class="tabby-card-tags">
                      <WorkspaceBadge
                        workspace={card.environment?.path}
                        mode={card.environment?.mode}
                        active={Boolean(card.environment?.path) && selectedWorkspace === card.environment?.path}
                        onClick={onWorkspaceClick}
                      />
                      {card.tags?.map((tag) =>
                        renderTagPill({
                          name: tag,
                          tagMap,
                          active: selectedTag === tag,
                          onClick: () => onTagClick(tag),
                        }),
                      )}
                    </div>
                  )}
                </div>

                <div class="tabby-archive-row-actions">
                  <button
                    type="button"
                    class="kit-btn tabby-sm-btn"
                    onClick={() => onSelectCard(card.id)}
                  >
                    Open
                  </button>
                  <button
                    type="button"
                    class="kit-btn kit-btn-primary tabby-sm-btn"
                    disabled={busy}
                    onClick={() => {
                      setRestoringId(card.id);
                      void onRestoreCard(card.id).finally(() => setRestoringId(null));
                    }}
                  >
                    {busy ? <IconArchive size={13} /> : <IconRestore size={13} />}
                    <span>{busy ? 'Restoring...' : 'Restore'}</span>
                  </button>
                </div>
              </article>
            );
          })}
        </div>
      )}
    </section>
  );
}
