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
import { IconArrowRight, IconClose, IconRefresh, IconRestore, IconStop } from '../../icons';
import { renderTagPill } from '../../tags';
import {
  workspaceBasename,
  type AttentionItem,
  type CardSummary,
  type Column,
  type LiveRun,
  type TagDef,
} from '../../types';
import { WorkspaceBadge, workspaceHue } from '../SharedControls';

interface StageStatusInfo {
  label: string;
  tone: 'running' | 'approval' | 'escalated' | 'bounced' | 'waiting';
}

function resolveInFlightStatus(
  card: CardSummary,
  run: LiveRun | undefined,
  attn: AttentionItem | undefined,
): StageStatusInfo {
  if (run || card.active_run) {
    return { label: 'Running', tone: 'running' };
  }
  if (attn?.kind === 'approval') {
    return { label: 'Needs approval', tone: 'approval' };
  }
  if (attn?.kind === 'escalated' || card.escalated) {
    return { label: 'Escalated', tone: 'escalated' };
  }
  if (card.blocked_by && card.blocked_by.length > 0) {
    return {
      label:
        card.blocked_by.length === 1
          ? `Blocked by ${card.blocked_by[0]}`
          : `Blocked (${card.blocked_by.length})`,
      tone: 'bounced',
    };
  }
  if ((card.bounces ?? 0) > 0) {
    return { label: `Bounced x${card.bounces}`, tone: 'bounced' };
  }
  return { label: 'Waiting', tone: 'waiting' };
}

interface InFlightListProps {
  columns: Column[];
  inFlightCards: CardSummary[];
  filteredStageLabel: string | null;
  colById: Map<string, { col: Column; idx: number }>;
  liveRunByCard: Map<string, LiveRun>;
  attentionByCard: Map<string, AttentionItem>;
  tagMap: Map<string, TagDef>;
  selectedWorkspace: string;
  selectedTag: string;
  busyKey: string | null;
  onAction: (key: string, fn: () => Promise<void>) => Promise<void>;
  onResetStage: () => void;
  onSelectCard: (cardId: string) => void;
  onMoveCard: (cardId: string, targetColumn: Column) => Promise<void>;
  onRetryCard: (cardId: string, targetColumnId?: string) => Promise<void>;
  onCancelRun: (cardId: string) => Promise<void>;
  onWorkspaceClick: (workspace: string) => void;
  onTagClick: (tag: string) => void;
}

export function InFlightList({
  columns,
  inFlightCards,
  filteredStageLabel,
  colById,
  liveRunByCard,
  attentionByCard,
  tagMap,
  selectedWorkspace,
  selectedTag,
  busyKey,
  onAction,
  onResetStage,
  onSelectCard,
  onMoveCard,
  onRetryCard,
  onCancelRun,
  onWorkspaceClick,
  onTagClick,
}: InFlightListProps): JSX.Element {
  return (
    <section class="tabby-ops-panel" aria-label="In-flight cards">
      <div class="tabby-section-head">
        <div class="tabby-ops-head-start">
          <h2 class="tabby-section-title">
            {filteredStageLabel ? `${filteredStageLabel} Cards` : 'In-Flight Cards'}
          </h2>
          <span class="tabby-col-count">{inFlightCards.length}</span>
        </div>

        {filteredStageLabel ? (
          <button
            type="button"
            class="tabby-reset-stage-pill"
            onClick={onResetStage}
          >
            <IconClose size={11} />
            <span>Show all active</span>
          </button>
        ) : (
          <span class="tabby-section-subtitle">Active middle stages</span>
        )}
      </div>

      {inFlightCards.length === 0 ? (
        <div class="tabby-ops-empty">
          <p class="tabby-ops-empty-title">
            {filteredStageLabel
              ? `No cards in ${filteredStageLabel}.`
              : 'No cards currently in flight.'}
          </p>
          <p class="tabby-ops-empty-detail">
            {filteredStageLabel
              ? 'Select another stage above or return to all active stages.'
              : 'Cards moved out of Backlog and before Done appear here.'}
          </p>
        </div>
      ) : (
        <div class="tabby-inflight-list">
          {inFlightCards.map((card) => {
            const run = liveRunByCard.get(card.id);
            const isRunning = Boolean(run || card.active_run);
            const attn = attentionByCard.get(card.id);
            const status = resolveInFlightStatus(card, run, attn);
            const stageInfo = colById.get(card.column);
            const stageIdx = stageInfo?.idx ?? -1;
            const stageLabel = stageInfo?.col.label ?? card.column;
            const stageHue = stageInfo ? stageInfo.idx % 6 : 0;
            const nextCol = stageIdx >= 0 ? columns[stageIdx + 1] : undefined;
            const envPath = card.environment?.path;
            const wsBase = workspaceBasename(envPath);
            const moveKey = `move:${card.id}`;
            const retryKey = `retry:${card.id}`;
            const cancelKey = `cancel:${card.id}`;
            const cardBusy =
              busyKey === moveKey || busyKey === retryKey || busyKey === cancelKey;

            return (
              <article
                key={card.id}
                data-card-accent={workspaceHue(envPath)}
                class="tabby-inflight-card"
                tabIndex={0}
                onClick={(e) => {
                  if (
                    (e.target as HTMLElement)?.closest('button, select, option') ||
                    (e.target as HTMLElement)?.closest('.tabby-chip-tag') ||
                    (e.target as HTMLElement)?.closest('.tabby-chip-workspace')
                  ) {
                    return;
                  }
                  onSelectCard(card.id);
                }}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    const tagName = (e.target as HTMLElement)?.tagName;
                    if (tagName === 'BUTTON' || tagName === 'SELECT') return;
                    e.preventDefault();
                    onSelectCard(card.id);
                  }
                }}
              >
                <div class="tabby-inflight-top">
                  <div class="tabby-inflight-ids">
                    <span class="tabby-card-id">{card.id}</span>
                    <span class="tabby-stage-pill" data-col-hue={stageHue}>
                      {stageLabel}
                    </span>
                  </div>
                  <div class="tabby-inflight-end">
                    <span class={`tabby-status-pill is-${status.tone}`}>
                      {status.tone === 'running' && (
                        <span class="tabby-flow-live-dot" aria-hidden="true" />
                      )}
                      <span>{status.label}</span>
                    </span>

                    {isRunning ? (
                      <button
                        type="button"
                        class="tabby-inflight-icon-btn is-danger"
                        aria-label={`Cancel run on ${card.id}`}
                        data-kit-tooltip="Cancel active run"
                        disabled={cardBusy}
                        onClick={(e) => {
                          e.stopPropagation();
                          void onAction(cancelKey, () => onCancelRun(card.id));
                        }}
                      >
                        <IconStop size={11} />
                      </button>
                    ) : attn?.kind === 'escalated' || card.escalated ? (
                      <button
                        type="button"
                        class="tabby-inflight-icon-btn"
                        aria-label={
                          attn?.retry_to_column_id
                            ? `Send ${card.id} back to ${attn.retry_to_column_label || attn.retry_to_column_id}`
                            : `Retry ${card.id}`
                        }
                        data-kit-tooltip={
                          attn?.retry_to_column_id
                            ? `Send back to ${attn.retry_to_column_label || attn.retry_to_column_id}`
                            : 'Retry stage'
                        }
                        disabled={cardBusy}
                        onClick={(e) => {
                          e.stopPropagation();
                          void onAction(retryKey, () => onRetryCard(card.id));
                        }}
                      >
                        {attn?.retry_to_column_id ? <IconRestore size={12} /> : <IconRefresh size={12} />}
                      </button>
                    ) : nextCol ? (
                      <button
                        type="button"
                        class="tabby-inflight-icon-btn"
                        aria-label={`Move ${card.id} to ${nextCol.label}`}
                        data-kit-tooltip={`Move to ${nextCol.label}`}
                        disabled={cardBusy}
                        onClick={(e) => {
                          e.stopPropagation();
                          void onAction(moveKey, () => onMoveCard(card.id, nextCol));
                        }}
                      >
                        <IconArrowRight size={13} />
                      </button>
                    ) : null}
                  </div>
                </div>

                <h3 class="tabby-inflight-title">{card.title}</h3>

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
                      <span key={`if-t-${t}`}>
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
              </article>
            );
          })}
        </div>
      )}
    </section>
  );
}
